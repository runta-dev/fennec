package installation

import (
	"context"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// However macOS touches staged metadata at the recheck points and during
// codesign, the update installs unless the candidate's content, mode or file
// set changed, and any such change is rejected as material.
func TestPropertyStagedUpdateInstallsUnlessMaterialChange(t *testing.T) {
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		fakeResealSleep(t)
		root := t.TempDir()
		source, dest := filepath.Join(root, "source.app"), filepath.Join(root, "installed.app")
		bundle(t, source, "com.runta.fennec", "new")
		bundle(t, dest, "com.runta.fennec", "old")
		files := []string{"Contents/MacOS/fen", "Contents/Info.plist"}
		plan := map[string]string{}
		material := false
		for _, stage := range []string{"warm", "services", "apply", "stop"} {
			action := proptest.Pick(r, "none", "touch", "touch", "touch", "content", "mode", "added")
			plan[stage] = action
			if action != "none" && action != "touch" && !material {
				material = true
				break
			}
		}
		act := func(stage, incoming string) {
			target := filepath.Join(incoming, proptest.Pick(r, files...))
			switch plan[stage] {
			case "touch":
				macTouch(t, target)
			case "content":
				info, _ := os.Stat(target)
				if err := os.WriteFile(target, []byte("changed"), 0o700); err != nil {
					t.Fatal(err)
				}
				os.Chtimes(target, info.ModTime(), info.ModTime())
			case "mode":
				info, _ := os.Stat(target)
				if err := os.Chmod(target, info.Mode().Perm()^0o001); err != nil {
					t.Fatal(err)
				}
			case "added":
				if err := os.WriteFile(filepath.Join(incoming, "Contents/added"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		touched := false
		ops := operations()
		ops.Verify = func(_ context.Context, path string) error {
			if filepath.Base(path) != "incoming.app" {
				return nil
			}
			touched = !touched && r.Intn(3) == 0
			if touched {
				macTouch(t, filepath.Join(path, proptest.Pick(r, files...)))
			}
			return nil
		}
		var incoming string
		ops.Warm = func(_ context.Context, path string) error { incoming = path; act("warm", path); return nil }
		ops.PrepareServices = func(_ context.Context, path string) error { act("services", path); return nil }
		ops.StopUI = func(_ context.Context, incoming, _ string) (bool, error) {
			act("stop", incoming)
			return true, nil
		}
		ops.OpenUI = func(context.Context, string) error { return nil }
		p, err := Prepare(context.Background(), source, dest, true, ops)
		if err == nil {
			act("apply", incoming)
			_, err = p.Apply(context.Background())
			p.Close()
		}
		installed := contents(t, dest)
		if material {
			if !errors.Is(err, ErrMaterialChange) || installed != "old" {
				t.Fatalf("plan %v: err=%v installed=%q", plan, err, installed)
			}
		} else if err != nil || installed != "new" {
			t.Fatalf("plan %v: err=%v installed=%q", plan, err, installed)
		}
	})
}
