package installation

import (
	"context"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fennec/internal/proptest"
)

type stagedDrift struct {
	material bool
	changes  []string
}

func stagedBundles(t *testing.T, r *rand.Rand) (source, dest string, files []string, ops Operations) {
	root := t.TempDir()
	source, dest = filepath.Join(root, "source.app"), filepath.Join(root, "installed.app")
	bundle(t, source, "com.runta.fennec", "new")
	bundle(t, dest, "com.runta.fennec", "old")
	files = []string{"Contents/MacOS/fen", "Contents/Info.plist"}
	if err := os.MkdirAll(filepath.Join(source, "Contents/Resources"), 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range r.Intn(4) {
		name := filepath.Join("Contents/Resources", proptest.Word(r, 8)+string(rune('a'+i))+".txt")
		if err := os.WriteFile(filepath.Join(source, name), []byte(proptest.Text(r, 30)), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, name)
	}
	ops = operations()
	ops.StopUI = func(context.Context, string, string) (bool, error) { return true, nil }
	ops.OpenUI = func(context.Context, string) error { return nil }
	return source, dest, files, ops
}

// apply makes one to four random changes to the staged bundle at path:
// Gatekeeper attributes and timestamps, or content, mode and code-signing
// attribute changes that make it material.
func (d *stagedDrift) apply(r *rand.Rand, xattrs *memoryXattrs, path string, files []string) error {
	for range 1 + r.Intn(4) {
		target := filepath.Join(path, proptest.Pick(r, files...))
		change := proptest.Pick(r, "gatekeeper", "gatekeeper", "touch", "touch", "content", "mode", "codesign")
		d.changes = append(d.changes, change+" "+target)
		switch change {
		case "gatekeeper":
			xattrs.set(target, proptest.Pick(r, "com.apple.macl", "com.apple.provenance", "com.apple.quarantine"), []byte(proptest.Word(r, 12)))
		case "content":
			d.material = true
			data, err := os.ReadFile(target)
			if err != nil {
				return err
			}
			if err := os.WriteFile(target, append(data, 'x'), 0o600); err != nil {
				return err
			}
		case "mode":
			d.material = true
			if err := os.Chmod(target, 0o604); err != nil {
				return err
			}
		case "codesign":
			d.material = true
			xattrs.set(target, proptest.Pick(r, "com.apple.cs.CodeDirectory", "com.apple.cs.CodeSignature"), []byte(proptest.Word(r, 12)))
		}
		later := time.Now().Add(time.Duration(1+r.Intn(5)) * time.Second)
		if err := os.Chtimes(target, later, later); err != nil {
			return err
		}
	}
	return nil
}

// Service preparation that only leaves Gatekeeper metadata or timestamps on
// the staged bundle is adopted and installs, while any content, mode or
// code-signing attribute change is rejected as unverified.
func TestPropertyServicePreparationAdoptsOnlyMetadataDrift(t *testing.T) {
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		xattrs := installMemoryXattrs(t)
		source, dest, files, ops := stagedBundles(t, r)
		var drift stagedDrift
		ops.PrepareServices = func(_ context.Context, path string) error { return drift.apply(r, xattrs, path, files) }
		p, err := Prepare(context.Background(), source, dest, true, ops)
		if drift.material {
			if err == nil {
				p.Close()
				t.Fatalf("accepted material changes %v", drift.changes)
			}
			if !errors.Is(err, ErrUnverifiedApplication) {
				t.Fatalf("changes %v failed with %v", drift.changes, err)
			}
			return
		}
		if err != nil {
			t.Fatalf("rejected metadata-only changes %v: %v", drift.changes, err)
		}
		defer p.Close()
		result, err := p.Apply(context.Background())
		if err != nil || contents(t, dest) != "new" || contents(t, result.Application) != "new" {
			t.Fatalf("apply after %v: %+v %v", drift.changes, result, err)
		}
	})
}

// Drift that lands on a prepared stage before Apply installs it when only
// Gatekeeper metadata or timestamps changed, and otherwise fails as
// unverified with the old application left in place.
func TestPropertyApplyAdoptsOnlyMetadataDriftAfterPrepare(t *testing.T) {
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		xattrs := installMemoryXattrs(t)
		source, dest, files, ops := stagedBundles(t, r)
		p, err := Prepare(context.Background(), source, dest, true, ops)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		var drift stagedDrift
		if err := drift.apply(r, xattrs, p.incoming, files); err != nil {
			t.Fatal(err)
		}
		result, err := p.Apply(context.Background())
		if drift.material {
			if !errors.Is(err, ErrUnverifiedApplication) || contents(t, dest) != "old" {
				t.Fatalf("material changes %v: %v, installed %q", drift.changes, err, contents(t, dest))
			}
			return
		}
		if err != nil || contents(t, dest) != "new" || contents(t, result.Application) != "new" {
			t.Fatalf("metadata-only changes %v: %+v %v", drift.changes, result, err)
		}
	})
}

// Launch metadata that stopping the old UI leaves on the staged bundle is
// adopted when the bundle still verifies, while content, mode or code-signing
// changes, or a failed re-verification, keep and reopen the old application.
func TestPropertyUIShutdownAdoptsOnlyVerifiedMetadataDrift(t *testing.T) {
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		xattrs := installMemoryXattrs(t)
		source, dest, files, ops := stagedBundles(t, r)
		var drift stagedDrift
		stopped, stillSigned := false, r.Intn(3) > 0
		verify := ops.Verify
		ops.Verify = func(ctx context.Context, path string) error {
			if stopped && !stillSigned && filepath.Base(path) == "incoming.app" {
				return errors.New("signature no longer valid")
			}
			return verify(ctx, path)
		}
		ops.StopUI = func(_ context.Context, incoming, _ string) (bool, error) {
			stopped = true
			return true, drift.apply(r, xattrs, incoming, files)
		}
		var reopened string
		ops.OpenUI = func(_ context.Context, path string) error {
			reopened = contents(t, path)
			return nil
		}
		p, err := Prepare(context.Background(), source, dest, true, ops)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		_, err = p.Apply(context.Background())
		if drift.material || !stillSigned {
			if !errors.Is(err, ErrUnverifiedApplication) || contents(t, dest) != "old" || reopened != "old" {
				t.Fatalf("changes %v, still signed %v: %v, installed %q, reopened %q", drift.changes, stillSigned, err, contents(t, dest), reopened)
			}
			return
		}
		if err != nil || contents(t, dest) != "new" || reopened != "new" {
			t.Fatalf("metadata-only changes %v: %v, installed %q, reopened %q", drift.changes, err, contents(t, dest), reopened)
		}
	})
}
