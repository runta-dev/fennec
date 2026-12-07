package fenbase

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

const MaxFileBytes = 8 << 20
const MaxManifestFiles = 100000

type FileInfo struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Hash string `json:"hash"`
	Mode uint32 `json:"mode"`
}
type FileWrite struct {
	Path   string `json:"path"`
	Data   []byte `json:"data"`
	Base   string `json:"base"`
	Delete bool   `json:"delete,omitempty"`
	Mode   uint32 `json:"mode,omitempty"`
}

func safeRelative(name string) error {
	if name == "" || name == "." || path.IsAbs(name) || strings.Contains(name, "\\") || strings.ContainsRune(name, 0) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") {
		return errors.New("invalid workspace-relative path")
	}
	return nil
}

func manifest(directory string) ([]FileInfo, int64, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, 0, err
	}
	defer root.Close()
	files := []FileInfo{}
	var total int64
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported non-regular workspace entry: %s", name)
		}
		if len(files) >= MaxManifestFiles {
			return errors.New("workspace manifest limit exceeded")
		}
		file, err := root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		hash := sha256.New()
		size, err := io.Copy(hash, file)
		file.Close()
		if err != nil {
			return err
		}
		total += size
		files = append(files, FileInfo{name, size, hex.EncodeToString(hash.Sum(nil)), uint32(info.Mode().Perm())})
		return nil
	})
	sort.Slice(files, func(left, right int) bool { return files[left].Path < files[right].Path })
	return files, total, err
}

func readFile(directory, name string, offset int64, limit int) ([]byte, error) {
	if err := safeRelative(name); err != nil {
		return nil, err
	}
	if offset < 0 || limit < 1 || limit > MaxFileBytes {
		return nil, errors.New("invalid read bounds")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if _, err = file.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(file, int64(limit)))
}

func writeFile(directory string, quota int64, change FileWrite) error {
	if err := safeRelative(change.Path); err != nil {
		return err
	}
	if len(change.Data) > MaxFileBytes {
		return errors.New("file write limit exceeded")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	current, err := root.OpenFile(change.Path, os.O_RDONLY|unix.O_NOFOLLOW, 0)
	var before int64
	var existing string
	if err == nil {
		info, statErr := current.Stat()
		if statErr != nil {
			current.Close()
			return statErr
		}
		if !info.Mode().IsRegular() {
			current.Close()
			return errors.New("not a regular file")
		}
		hash := sha256.New()
		before, err = io.Copy(hash, current)
		current.Close()
		if err != nil {
			return err
		}
		existing = hex.EncodeToString(hash.Sum(nil))
	} else if !os.IsNotExist(err) {
		return err
	}
	if change.Base != existing {
		return errors.New("file conflict: base revision changed")
	}
	if change.Delete {
		if existing == "" {
			return nil
		}
		if err = root.Remove(change.Path); err != nil {
			return err
		}
		return syncDirectory(directory)
	}
	_, used, err := manifest(directory)
	if err != nil {
		return err
	}
	if used-before+int64(len(change.Data)) > quota {
		return errors.New("workspace nominal quota exceeded")
	}
	var disk unix.Statfs_t
	if err = unix.Statfs(directory, &disk); err != nil {
		return err
	}
	if uint64(disk.Bavail)*uint64(disk.Bsize) < uint64(len(change.Data))+(64<<20) {
		return errors.New("physical disk headroom exhausted")
	}
	parent := path.Dir(change.Path)
	if err = root.MkdirAll(parent, 0700); err != nil {
		return err
	}
	temporary := path.Join(parent, ".fenbase-"+randomToken())
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(temporary)
	_, err = file.Write(change.Data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if change.Mode != 0 {
		if err = root.Chmod(temporary, fs.FileMode(change.Mode&0777)); err != nil {
			return err
		}
	}
	if err = root.Rename(temporary, change.Path); err != nil {
		return err
	}
	return syncDirectory(filepath.Join(directory, filepath.FromSlash(parent)))
}

func syncDirectory(directory string) error {
	file, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
