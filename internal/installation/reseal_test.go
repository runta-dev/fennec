package installation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func fakeResealSleep(t *testing.T) *[]time.Duration {
	t.Helper()
	var slept []time.Duration
	prev := resealSleep
	resealSleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	t.Cleanup(func() { resealSleep = prev })
	return &slept
}

// macTouch stands in for macOS rewriting metadata on a staged file: a new
// mtime and a same-mode chmod, which only bumps ctime.
func macTouch(t *testing.T, path string) {
	t.Helper()
	prewarmTouch(t, path)
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, info.Mode().Perm()); err != nil {
		t.Fatal(err)
	}
}

type stagedRun struct {
	err                 error
	verifies            int
	installed, reopened string
}

// runStage replaces an old bundle, calling touch on the private candidate at
// stage (warm, services, apply or stop) and verify for every Verify of it.
func runStage(t *testing.T, stage string, touch func(t *testing.T, incoming string), verify func(incoming string, call int) error) stagedRun {
	t.Helper()
	root := t.TempDir()
	source, dest := filepath.Join(root, "source.app"), filepath.Join(root, "installed.app")
	bundle(t, source, "com.runta.fennec", "new")
	bundle(t, dest, "com.runta.fennec", "old")
	var run stagedRun
	hook := func(name, incoming string) {
		if name == stage && touch != nil {
			touch(t, incoming)
		}
	}
	ops := operations()
	ops.Verify = func(_ context.Context, path string) error {
		if filepath.Base(path) != "incoming.app" {
			return nil // the rolled-back original, verified before reopening
		}
		run.verifies++
		if verify != nil {
			return verify(path, run.verifies)
		}
		return nil
	}
	ops.Warm = func(_ context.Context, path string) error { hook("warm", path); return nil }
	ops.PrepareServices = func(_ context.Context, path string) error { hook("services", path); return nil }
	ops.StopUI = func(_ context.Context, incoming, _ string) (bool, error) { hook("stop", incoming); return true, nil }
	ops.OpenUI = func(_ context.Context, path string) error { run.reopened = contents(t, path); return nil }
	p, err := Prepare(context.Background(), source, dest, true, ops)
	if err == nil {
		hook("apply", p.incoming)
		_, err = p.Apply(context.Background())
		p.Close()
	}
	run.err = err
	run.installed = contents(t, dest)
	return run
}

var stages = []string{"warm", "services", "apply", "stop"}

func TestMetadataTouchAtEveryStageIsResealed(t *testing.T) {
	for _, stage := range stages {
		t.Run(stage, func(t *testing.T) {
			slept := fakeResealSleep(t)
			run := runStage(t, stage, func(t *testing.T, incoming string) {
				macTouch(t, filepath.Join(incoming, "Contents/MacOS/fen"))
			}, nil)
			if run.err != nil || run.installed != "new" || run.verifies != 2 || len(*slept) != 0 {
				t.Fatalf("run=%+v slept=%v", run, *slept)
			}
		})
	}
}

func TestTouchDuringVerifyRetriesWithBackoff(t *testing.T) {
	for _, stage := range append([]string{"copy"}, stages...) {
		t.Run(stage, func(t *testing.T) {
			slept := fakeResealSleep(t)
			first := 2 // the stage's own reverification
			var touch func(*testing.T, string)
			if stage == "copy" {
				first = 1
			} else {
				touch = func(t *testing.T, incoming string) { macTouch(t, filepath.Join(incoming, "Contents/MacOS/fen")) }
			}
			run := runStage(t, stage, touch, func(incoming string, call int) error {
				if call == first || call == first+1 {
					// macOS writes metadata concurrently with codesign.
					var wg sync.WaitGroup
					wg.Add(1)
					go func() { defer wg.Done(); macTouch(t, filepath.Join(incoming, "Contents/Info.plist")) }()
					wg.Wait()
				}
				return nil
			})
			want := []time.Duration{250 * time.Millisecond, 500 * time.Millisecond}
			if run.err != nil || run.installed != "new" || run.verifies != first+2 || !reflect.DeepEqual(*slept, want) {
				t.Fatalf("run=%+v slept=%v", run, *slept)
			}
		})
	}
}

func TestTouchDuringEveryVerifyGivesUpAsSealOnly(t *testing.T) {
	slept := fakeResealSleep(t)
	run := runStage(t, "apply", func(t *testing.T, incoming string) {
		macTouch(t, filepath.Join(incoming, "Contents/MacOS/fen"))
	}, func(incoming string, call int) error {
		if call > 1 {
			macTouch(t, filepath.Join(incoming, "Contents/Info.plist"))
		}
		return nil
	})
	if !errors.Is(run.err, ErrSealOnlyChange) || !errors.Is(run.err, ErrUnverifiedApplication) || errors.Is(run.err, ErrMaterialChange) {
		t.Fatalf("err=%v", run.err)
	}
	if run.verifies != 1+1+len(resealBackoff) || !reflect.DeepEqual(*slept, resealBackoff) || run.installed != "old" {
		t.Fatalf("run=%+v slept=%v", run, *slept)
	}
}

func TestMacOSXattrsRequirePassingReverification(t *testing.T) {
	for _, names := range [][]string{{"com.apple.macl", "com.apple.provenance", "com.apple.quarantine"}, {"com.apple.lastuseddate#PS"}} {
		for _, verifies := range []bool{true, false} {
			t.Run(names[0]+map[bool]string{true: "/verified", false: "/rejected"}[verifies], func(t *testing.T) {
				xattrs := installMemoryXattrs(t)
				slept := fakeResealSleep(t)
				run := runStage(t, "stop", func(t *testing.T, incoming string) {
					target := filepath.Join(incoming, "Contents/MacOS/fen")
					for _, name := range names {
						xattrs.set(target, name, []byte("macos"))
					}
					if names[0] == "com.apple.macl" {
						prewarmTouch(t, target) // ignored names change only ctime on macOS
					}
				}, func(_ string, call int) error {
					if call > 1 && !verifies {
						return errors.New("signature no longer valid")
					}
					return nil
				})
				if run.verifies != 2 || len(*slept) != 0 {
					t.Fatalf("run=%+v slept=%v", run, *slept)
				}
				if verifies {
					if run.err != nil || run.installed != "new" || run.reopened != "new" {
						t.Fatalf("run=%+v", run)
					}
				} else if !errors.Is(run.err, ErrCodesignFailed) || run.installed != "old" || run.reopened != "old" {
					t.Fatalf("run=%+v", run)
				}
			})
		}
	}
}

func TestChangedCandidateRejectedAtEveryStageWithoutRetry(t *testing.T) {
	file := func(incoming string) string { return filepath.Join(incoming, "Contents/MacOS/fen") }
	mutations := map[string]struct {
		change   func(t *testing.T, x *memoryXattrs, incoming string)
		verify   func(string, int) error
		class    error
		verifies int
	}{
		"content": {change: func(t *testing.T, _ *memoryXattrs, incoming string) {
			info, _ := os.Stat(file(incoming))
			if err := os.WriteFile(file(incoming), []byte("bad"), 0700); err != nil {
				t.Fatal(err)
			}
			os.Chtimes(file(incoming), info.ModTime(), info.ModTime())
		}, class: ErrMaterialChange, verifies: 1},
		"rename": {change: func(t *testing.T, _ *memoryXattrs, incoming string) {
			if err := os.WriteFile(file(incoming)+".new", []byte("new"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(file(incoming)+".new", file(incoming)); err != nil {
				t.Fatal(err)
			}
		}, class: ErrMaterialChange, verifies: 1},
		"mode": {change: func(t *testing.T, _ *memoryXattrs, incoming string) {
			if err := os.Chmod(file(incoming), 0600); err != nil {
				t.Fatal(err)
			}
		}, class: ErrMaterialChange, verifies: 1},
		"added": {change: func(t *testing.T, _ *memoryXattrs, incoming string) {
			if err := os.WriteFile(filepath.Join(incoming, "Contents/added"), []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
		}, class: ErrMaterialChange, verifies: 1},
		"removed": {change: func(t *testing.T, _ *memoryXattrs, incoming string) {
			if err := os.Remove(filepath.Join(incoming, "Contents/Info.plist")); err != nil {
				t.Fatal(err)
			}
		}, class: ErrMaterialChange, verifies: 1},
		"code signing xattr": {change: func(t *testing.T, x *memoryXattrs, incoming string) {
			x.set(file(incoming), "com.apple.cs.CodeDirectory", []byte("changed"))
			prewarmTouch(t, file(incoming))
		}, class: ErrMaterialChange, verifies: 1},
		"codesign failure": {change: func(t *testing.T, _ *memoryXattrs, incoming string) { macTouch(t, file(incoming)) },
			verify: func(_ string, call int) error {
				if call > 1 {
					return errors.New("code object is not signed at all")
				}
				return nil
			}, class: ErrCodesignFailed, verifies: 2},
		"signer mismatch": {change: func(t *testing.T, _ *memoryXattrs, incoming string) { macTouch(t, file(incoming)) },
			verify: func(_ string, call int) error {
				if call > 1 {
					return errors.New(`downloaded bundle signer "X" does not match installed signer "Y"`)
				}
				return nil
			}, class: ErrSignerMismatch, verifies: 2},
	}
	for name, m := range mutations {
		for _, stage := range stages {
			t.Run(name+"/"+stage, func(t *testing.T) {
				xattrs := installMemoryXattrs(t)
				slept := fakeResealSleep(t)
				run := runStage(t, stage, func(t *testing.T, incoming string) { m.change(t, xattrs, incoming) }, m.verify)
				if !errors.Is(run.err, ErrUnverifiedApplication) || !errors.Is(run.err, m.class) || errors.Is(run.err, ErrSealOnlyChange) {
					t.Fatalf("err=%v", run.err)
				}
				if run.verifies != m.verifies || len(*slept) != 0 || run.installed != "old" {
					t.Fatalf("run=%+v slept=%v", run, *slept)
				}
				if wantReopen := map[bool]string{true: "old", false: ""}[stage == "stop"]; run.reopened != wantReopen {
					t.Fatalf("reopened %q, want %q", run.reopened, wantReopen)
				}
			})
		}
	}
}

func TestSuccessiveAdoptionsKeepFirstSealAsReference(t *testing.T) {
	root := t.TempDir()
	source, dest := filepath.Join(root, "source.app"), filepath.Join(root, "installed.app")
	bundle(t, source, "com.runta.fennec", "new")
	ops := operations()
	verifies := 0
	ops.Verify = func(context.Context, string) error { verifies++; return nil }
	ops.Warm = func(_ context.Context, path string) error {
		macTouch(t, filepath.Join(path, "Contents/MacOS/fen"))
		return nil
	}
	ops.PrepareServices = func(_ context.Context, path string) error {
		macTouch(t, filepath.Join(path, "Contents/Info.plist"))
		return nil
	}
	p, err := Prepare(context.Background(), source, dest, false, ops)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if verifies != 3 || reflect.DeepEqual(p.base, p.seal) || materialSealChange(p.base, p.seal) {
		t.Fatalf("adoptions not recorded: verifies=%d", verifies)
	}
	target := filepath.Join(p.incoming, "Contents/MacOS/fen")
	info, _ := os.Stat(target)
	if err := os.WriteFile(target, []byte("bad"), 0700); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(target, info.ModTime(), info.ModTime())
	if _, err := p.Apply(context.Background()); !errors.Is(err, ErrMaterialChange) || verifies != 3 {
		t.Fatalf("drifted candidate accepted: %v verifies=%d", err, verifies)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("changed candidate published")
	}
}
