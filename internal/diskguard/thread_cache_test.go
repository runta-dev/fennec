package diskguard

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRequestSuffixes(t *testing.T) {
	statuses := map[RequestKey]string{{Prefix: "fen", Number: 787}: "resolved"}
	for _, name := range []string{"fennec-fen787f", "fennec-fen787-retry", "fennec-FEN-787", "fen787.log", "fen787f.tar.gz"} {
		key, status, found := MatchRequestStatus(name, statuses)
		if !found || key.Number != 787 || status != "resolved" {
			t.Errorf("%s: %v %q %v", name, key, status, found)
		}
	}
	for _, name := range []string{"fennec-fen7870f", "fennec-fen787f9", "notfen787", "fen0", "fen999999999999999999999999999"} {
		if _, _, found := MatchRequestStatus(name, statuses); found {
			t.Errorf("unexpected match: %s", name)
		}
	}
}

func TestTmpRequestStatusPrecedesEveryAgeRule(t *testing.T) {
	for _, pressure := range []bool{false, true} {
		for _, status := range []string{"working", "review", "queued", "failed", "", "done", "resolved", "closed"} {
			for _, name := range []string{"fen767-repro.go", "fen767f.tar.gz", "claude-0/fen767-repro.log", "go-build-fen767-output"} {
				t.Run(status+"/"+name, func(t *testing.T) {
					home, tmp := t.TempDir(), t.TempDir()
					path := filepath.Join(tmp, name)
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
						t.Fatal(err)
					}
					old := time.Now().Add(-96 * time.Hour)
					if err := os.Chtimes(path, old, old); err != nil {
						t.Fatal(err)
					}
					if filepath.Dir(path) != tmp {
						if err := os.Chtimes(filepath.Dir(path), old, old); err != nil {
							t.Fatal(err)
						}
					}
					statuses := map[RequestKey]string{}
					if status != "" {
						statuses[RequestKey{Prefix: "fen", Number: 767}] = status
					}
					CleanTmp(Config{Home: home, TmpDir: tmp}, statuses, nil, pressure)
					_, err := os.Stat(path)
					if os.IsNotExist(err) != isFinishedStatus(status) {
						t.Fatalf("status=%q pressure=%v stat=%v", status, pressure, err)
					}
				})
			}
		}
	}
}

func TestThreadCachesShareCapsAndProtectLiveData(t *testing.T) {
	for _, kind := range []string{"go", "cargo"} {
		for _, pressure := range []bool{false, true} {
			t.Run(kind, func(t *testing.T) {
				home := t.TempDir()
				now := time.Now()
				makeCache := func(name string, age time.Duration) string {
					root := filepath.Join(home, ".cache", name)
					if err := os.MkdirAll(root, 0o755); err != nil {
						t.Fatal(err)
					}
					marker, contents := "README", "This directory holds cached build artifacts from the Go build system."
					if kind == "cargo" {
						marker, contents = ".rustc_info.json", "{}"
					}
					for file, data := range map[string][]byte{marker: []byte(contents), "artifact": make([]byte, 2*1024*1024)} {
						path := filepath.Join(root, file)
						if err := os.WriteFile(path, data, 0o600); err != nil {
							t.Fatal(err)
						}
						if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
							t.Fatal(err)
						}
					}
					if err := os.Chtimes(root, now.Add(-age), now.Add(-age)); err != nil {
						t.Fatal(err)
					}
					return root
				}
				stale := makeCache("fen809/experiment", time.Hour)
				recent := makeCache("fen810-cache", time.Minute)
				opened := makeCache("fen811-cache", time.Hour)
				cfg := Config{Home: home, Now: func() time.Time { return now }, GoCacheCapMB: 1, GoCachePressureCapMB: 1, CargoTargetCapMB: 1, CargoTargetPressureCapMB: 1, ProcRunning: func(...string) bool { return false }}
				trim := TrimGoCache
				if kind == "cargo" {
					trim = TrimCargoTargets
				}
				active := []string{filepath.Join(opened, "artifact")}
				cfg.DryRun = true
				res := trim(context.Background(), cfg, active, pressure)
				if res.Removed == 0 {
					t.Fatalf("dry run did not find stale cache: %+v", res)
				}
				if _, err := os.Stat(filepath.Join(stale, "artifact")); err != nil {
					t.Fatal(err)
				}
				cfg.DryRun = false
				cfg.ProcRunning = func(...string) bool { return true }
				if res := trim(context.Background(), cfg, active, pressure); res.Removed != 0 {
					t.Fatal("removed busy cache")
				}
				cfg.ProcRunning = func(...string) bool { return false }
				res = trim(context.Background(), cfg, active, pressure)
				if res.Removed == 0 || len(res.Details) == 0 {
					t.Fatalf("expected cleanup and over-cap protection: %+v", res)
				}
				if _, err := os.Stat(filepath.Join(stale, "artifact")); !os.IsNotExist(err) {
					t.Fatalf("stale cache remains: %v", err)
				}
				for _, root := range []string{recent, opened} {
					if _, err := os.Stat(filepath.Join(root, "artifact")); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	}
}

func TestCustomAndSharedCachesUseOneBudget(t *testing.T) {
	for _, kind := range []string{"go", "cargo"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			now := time.Now()
			custom := filepath.Join(home, ".cache", "fen809-cache")
			shared := filepath.Join(home, ".cache", "go-build")
			marker, contents := "README", "This directory holds cached build artifacts from the Go build system."
			trim := TrimGoCache
			if kind == "cargo" {
				shared = filepath.Join(home, ".cache", "cargo-target", "debug", "build", "pkg", "hash")
				marker, contents = ".rustc_info.json", "{}"
				trim = TrimCargoTargets
			}
			for _, root := range []string{custom, shared} {
				if err := os.MkdirAll(root, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "artifact"), make([]byte, 2*1024*1024), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(custom, marker), []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{shared, filepath.Join(shared, "artifact")} {
				if err := os.Chtimes(path, now.Add(-time.Hour), now.Add(-time.Hour)); err != nil {
					t.Fatal(err)
				}
			}
			cfg := Config{Home: home, Now: func() time.Time { return now }, GoCacheCapMB: 3, CargoTargetCapMB: 3, ProcRunning: func(...string) bool { return false }}
			trim(context.Background(), cfg, nil, false)
			if _, err := os.Stat(filepath.Join(shared, "artifact")); !os.IsNotExist(err) {
				t.Fatalf("combined cap did not trim shared cache: %v", err)
			}
			if _, err := os.Stat(filepath.Join(custom, "artifact")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
