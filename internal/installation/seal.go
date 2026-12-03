package installation

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fennec/internal/launchprofile"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Bind signature verification to the exact private tree, including contents,
// links, metadata and extended attributes (which can hold code signatures).
// Timestamps alone are insufficient: rapid writes can share a filesystem tick.
// The proof lives only in this process and never skips first verification.
type sealedEntry struct {
	Stat                               syscall.Stat_t
	Content, Attributes, CodeSignature [32]byte
	Link                               string
}
type treeSeal map[string]sealedEntry

// Injectable so tests can fake macOS Gatekeeper xattrs on Linux hosts.
var (
	listXattr = unix.Llistxattr
	getXattr  = unix.Lgetxattr
)

// Gatekeeper and quarantine metadata are rewritten by macOS after Warm or first
// launch; they must not break an otherwise verified seal. Code-signing
// attributes (com.apple.cs.*) stay in the digest.
func ignoredSealAttribute(name string) bool {
	switch name {
	case "com.apple.macl", "com.apple.provenance", "com.apple.quarantine":
		return true
	default:
		return false
	}
}

func sealTree(root string) (treeSeal, error) {
	seal := treeSeal{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if path == root && !info.IsDir() {
			return fmt.Errorf("private application directory required")
		}
		if !info.Mode().IsRegular() && !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("unsupported application entry")
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("kernel file identity unavailable")
		}
		value := *stat
		clearAccessTime(&value)
		item := sealedEntry{Stat: value}
		if info.Mode().IsRegular() {
			file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
			if err != nil {
				return err
			}
			opened, err := file.Stat()
			if err != nil || !os.SameFile(info, opened) {
				file.Close()
				return fmt.Errorf("application entry changed during verification")
			}
			hash := sha256.New()
			_, err = io.Copy(hash, file)
			after, statErr := file.Stat()
			closed := file.Close()
			if err != nil {
				return err
			}
			if closed != nil {
				return closed
			}
			if statErr != nil {
				return statErr
			}
			final := *after.Sys().(*syscall.Stat_t)
			clearAccessTime(&final)
			if !reflect.DeepEqual(value, final) {
				return fmt.Errorf("application entry changed during verification")
			}
			copy(item.Content[:], hash.Sum(nil))
		} else if info.Mode()&os.ModeSymlink != 0 {
			item.Link, err = os.Readlink(path)
			if err != nil {
				return err
			}
		}
		item.Attributes, item.CodeSignature, err = attributeDigest(path)
		if err != nil {
			return err
		}
		seal[path] = item
		return nil
	})
	return seal, err
}

func attributeDigest(path string) (attrs, codeSig [32]byte, err error) {
	size, err := listXattr(path, nil)
	if err != nil {
		return attrs, codeSig, err
	}
	data := make([]byte, size)
	n, err := listXattr(path, data)
	if err != nil {
		return attrs, codeSig, err
	}
	names := strings.Split(strings.TrimSuffix(string(data[:n]), "\x00"), "\x00")
	sort.Strings(names)
	attrHash := sha256.New()
	csHash := sha256.New()
	for _, name := range names {
		if name == "" || ignoredSealAttribute(name) {
			continue
		}
		size, err := getXattr(path, name, nil)
		if err != nil {
			return attrs, codeSig, err
		}
		value := make([]byte, size)
		n, err := getXattr(path, name, value)
		if err != nil {
			return attrs, codeSig, err
		}
		binary.Write(attrHash, binary.BigEndian, uint64(len(name)))
		attrHash.Write([]byte(name))
		binary.Write(attrHash, binary.BigEndian, uint64(n))
		attrHash.Write(value[:n])
		if strings.HasPrefix(name, "com.apple.cs.") {
			binary.Write(csHash, binary.BigEndian, uint64(len(name)))
			csHash.Write([]byte(name))
			binary.Write(csHash, binary.BigEndian, uint64(n))
			csHash.Write(value[:n])
		}
	}
	copy(attrs[:], attrHash.Sum(nil))
	copy(codeSig[:], csHash.Sum(nil))
	return attrs, codeSig, nil
}

func (seal treeSeal) matches(root string) bool {
	defer launchprofile.Begin("update.check_candidate")()
	current, err := sealTree(root)
	return err == nil && reflect.DeepEqual(seal, current)
}

// materialSealChange reports content, permission, path, or com.apple.cs.*
// differences that must reject a candidate even when codesign Verify returns nil.
func materialSealChange(old, current treeSeal) bool {
	if len(old) != len(current) {
		return true
	}
	for path, prev := range old {
		next, ok := current[path]
		if !ok {
			return true
		}
		if prev.Content != next.Content || prev.Link != next.Link || prev.CodeSignature != next.CodeSignature {
			return true
		}
		if prev.Stat.Mode&07777 != next.Stat.Mode&07777 {
			return true
		}
		// A same-bytes rename/replace still changes identity; Gatekeeper xattrs do not.
		if prev.Stat.Ino != next.Stat.Ino || prev.Stat.Dev != next.Stat.Dev {
			return true
		}
	}
	return false
}

// adoptSealChange returns old when root still matches it. Otherwise it accepts
// a metadata-only change (Gatekeeper xattrs, ctime) made by a step that ran
// against the staged tree, such as the terminal prewarm: content, mode, inode
// and com.apple.cs.* must be unchanged, and the tree is verified again before
// the new seal is adopted. Anything else is rejected as unverified.
func adoptSealChange(ctx context.Context, root string, old treeSeal, verify func(context.Context, string) error, step string) (treeSeal, error) {
	if old.matches(root) {
		return old, nil
	}
	current, err := sealTree(root)
	if err != nil {
		return nil, errors.Join(ErrUnverifiedApplication, err)
	}
	if materialSealChange(old, current) {
		log.Printf("update verify: content changed during %s on %s", step, root)
		return nil, fmt.Errorf("%w: candidate changed during verification", ErrUnverifiedApplication)
	}
	log.Printf("update verify: seal-only change during %s on %s, verifying again", step, root)
	seal, err := verifyTree(ctx, root, verify)
	if err != nil {
		return nil, err
	}
	if materialSealChange(old, seal) {
		log.Printf("update verify: content changed during %s verification on %s", step, root)
		return nil, fmt.Errorf("%w: candidate changed during verification", ErrUnverifiedApplication)
	}
	return seal, nil
}

func signerMismatch(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrSignerMismatch) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "signer") && strings.Contains(msg, "does not match")
}

func verifyTree(ctx context.Context, root string, verify func(context.Context, string) error) (treeSeal, error) {
	seal, err := sealTree(root)
	if err != nil {
		return nil, err
	}
	if err := verify(ctx, root); err != nil {
		if signerMismatch(err) {
			log.Printf("update verify: signer mismatch: %v", err)
			return nil, errors.Join(ErrUnverifiedApplication, ErrSignerMismatch, err)
		}
		log.Printf("update verify: codesign failed: %v", err)
		return nil, errors.Join(ErrUnverifiedApplication, ErrCodesignFailed, err)
	}
	if !seal.matches(root) {
		current, err := sealTree(root)
		if err != nil {
			return nil, errors.Join(ErrUnverifiedApplication, err)
		}
		if materialSealChange(seal, current) {
			log.Printf("update verify: content changed during codesign on %s", root)
			return nil, fmt.Errorf("%w: candidate changed during verification", ErrUnverifiedApplication)
		}
		log.Printf("update verify: seal-only change after codesign on %s", root)
		return nil, errors.Join(ErrUnverifiedApplication, ErrSealOnlyChange)
	}
	return seal, nil
}
