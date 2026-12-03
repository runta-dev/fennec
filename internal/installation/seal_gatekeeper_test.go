package installation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGatekeeperXattrsAfterPrepareAllowApply(t *testing.T) {
	xattrs := installMemoryXattrs(t)
	root := t.TempDir()
	source, dest := filepath.Join(root, "source.app"), filepath.Join(root, "installed.app")
	bundle(t, source, "com.runta.fennec", "new")
	bundle(t, dest, "com.runta.fennec", "old")
	ops := operations()
	ops.StopUI = func(context.Context, string, string) (bool, error) { return true, nil }
	ops.OpenUI = func(context.Context, string) error { return nil }
	p, err := Prepare(context.Background(), source, dest, true, ops)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	target := filepath.Join(p.incoming, "Contents/MacOS/fen")
	for _, name := range []string{"com.apple.macl", "com.apple.provenance", "com.apple.quarantine"} {
		xattrs.set(target, name, []byte("gatekeeper-"+name))
	}
	// Gatekeeper names are excluded from the digest; bump mtime so the full
	// seal mismatches the way ctime drift does on macOS after xattr writes.
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	later := info.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(target, later, later); err != nil {
		t.Fatal(err)
	}
	if p.seal.matches(p.incoming) {
		t.Fatal("expected seal mismatch after metadata drift")
	}
	result, err := p.Apply(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if contents(t, dest) != "new" || contents(t, result.Application) != "new" {
		t.Fatalf("destination not updated: %+v", result)
	}
}

func TestCodeSigningXattrChangeRejectsApply(t *testing.T) {
	xattrs := installMemoryXattrs(t)
	root := t.TempDir()
	source, dest := filepath.Join(root, "source.app"), filepath.Join(root, "installed.app")
	bundle(t, source, "com.runta.fennec", "new")
	bundle(t, dest, "com.runta.fennec", "old")
	ops := operations()
	ops.StopUI = func(context.Context, string, string) (bool, error) {
		t.Error("cs xattr change stopped UI")
		return false, nil
	}
	ops.OpenUI = func(context.Context, string) error { return nil }
	p, err := Prepare(context.Background(), source, dest, true, ops)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	target := filepath.Join(p.incoming, "Contents/MacOS/fen")
	xattrs.set(target, "com.apple.cs.CodeDirectory", []byte("changed"))
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	later := info.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(target, later, later); err != nil {
		t.Fatal(err)
	}
	_, err = p.Apply(context.Background())
	if !errors.Is(err, ErrUnverifiedApplication) {
		t.Fatalf("cs xattr accepted: %v", err)
	}
	if errors.Is(err, ErrSealOnlyChange) {
		t.Fatal("cs xattr classified as seal-only")
	}
	if contents(t, dest) != "old" {
		t.Fatal("original application changed")
	}
}

func TestAttributeDigestExcludesGatekeeperKeepsCodeSigning(t *testing.T) {
	xattrs := installMemoryXattrs(t)
	root := t.TempDir()
	path := filepath.Join(root, "file")
	if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	baseAttrs, baseCS, err := attributeDigest(path)
	if err != nil {
		t.Fatal(err)
	}
	xattrs.set(path, "com.apple.macl", []byte("a"))
	xattrs.set(path, "com.apple.provenance", []byte("b"))
	xattrs.set(path, "com.apple.quarantine", []byte("c"))
	afterGate, afterGateCS, err := attributeDigest(path)
	if err != nil {
		t.Fatal(err)
	}
	if afterGate != baseAttrs || afterGateCS != baseCS {
		t.Fatal("Gatekeeper xattrs affected seal digests")
	}
	xattrs.set(path, "com.apple.cs.CodeDirectory", []byte("sig"))
	withCS, withCSSig, err := attributeDigest(path)
	if err != nil {
		t.Fatal(err)
	}
	if withCS == baseAttrs || withCSSig == baseCS {
		t.Fatal("com.apple.cs.* must remain in digests")
	}
}

func TestVerifyTreeErrorClassification(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "app.app")
	bundle(t, source, "com.runta.fennec", "v")

	_, err := verifyTree(context.Background(), source, func(context.Context, string) error {
		return errors.New("downloaded signature verification failed: CSSMERR")
	})
	if !errors.Is(err, ErrUnverifiedApplication) || !errors.Is(err, ErrCodesignFailed) || errors.Is(err, ErrSignerMismatch) || errors.Is(err, ErrSealOnlyChange) {
		t.Fatalf("codesign class: %v", err)
	}

	_, err = verifyTree(context.Background(), source, func(context.Context, string) error {
		return errors.New(`downloaded bundle signer "A" does not match installed signer "B"`)
	})
	if !errors.Is(err, ErrUnverifiedApplication) || !errors.Is(err, ErrSignerMismatch) || errors.Is(err, ErrCodesignFailed) {
		t.Fatalf("signer class: %v", err)
	}

	_, err = verifyTree(context.Background(), source, func(_ context.Context, path string) error {
		return os.WriteFile(filepath.Join(path, "Contents/MacOS/fen"), []byte("mutated"), 0700)
	})
	if !errors.Is(err, ErrUnverifiedApplication) || errors.Is(err, ErrSealOnlyChange) {
		t.Fatalf("content mutation during verify should not be seal-only: %v", err)
	}

	target := filepath.Join(source, "Contents/MacOS/fen")
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	// Seal-only: mtime drift after the pre-verify seal, with Verify returning nil.
	_, err = verifyTree(context.Background(), source, func(context.Context, string) error {
		later := info.ModTime().Add(3 * time.Second)
		return os.Chtimes(target, later, later)
	})
	if !errors.Is(err, ErrUnverifiedApplication) || !errors.Is(err, ErrSealOnlyChange) {
		t.Fatalf("mtime drift during verify: %v", err)
	}
}
