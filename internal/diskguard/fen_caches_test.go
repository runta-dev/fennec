package diskguard

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const validCacheTag = "Signature: 8a477f597d28d172789f06886806bc55\n# This file is a cache directory tag.\n"

type fenCacheFixture struct {
	t    *testing.T
	home string
	old  time.Time
}

func newFenCacheFixture(t *testing.T) *fenCacheFixture {
	home := t.TempDir()
	f := &fenCacheFixture{t: t, home: home, old: time.Now().Add(-3 * time.Hour)}
	f.write(".fen/board/projects/fennec-c98514/project.json", `{"key":"FEN"}`)
	return f
}

func (f *fenCacheFixture) write(rel, content string) string {
	f.t.Helper()
	path := filepath.Join(f.home, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
	return path
}

func (f *fenCacheFixture) request(number int, status string, sessions ...string) {
	f.t.Helper()
	runs := []map[string]string{}
	for _, s := range sessions {
		runs = append(runs, map[string]string{"id": s, "session": s})
	}
	raw, _ := json.Marshal(map[string]any{"number": number, "status": status, "runs": runs})
	f.write(fmt.Sprintf(".fen/board/projects/fennec-c98514/requests/%d.json", number), string(raw))
}

// cache makes a directory with a CACHEDIR.TAG (or the given tag text) and a
// 1 KiB file, aged past finishedThreadCacheAge.
func (f *fenCacheFixture) cache(rel, tag string) string {
	f.t.Helper()
	dir := filepath.Join(f.home, rel)
	f.write(filepath.Join(rel, "CACHEDIR.TAG"), tag)
	f.write(filepath.Join(rel, "blob"), strings.Repeat("x", 1024))
	f.age(dir)
	return dir
}

func (f *fenCacheFixture) age(dir string) {
	f.t.Helper()
	_ = filepath.Walk(dir, func(p string, _ os.FileInfo, err error) error {
		if err == nil {
			_ = os.Chtimes(p, f.old, f.old)
		}
		return nil
	})
}

func (f *fenCacheFixture) run(active []string, dirty map[string]bool) StepResult {
	f.t.Helper()
	cfg := Config{
		Home: f.home,
		RunCmd: func(_ context.Context, name string, args ...string) (string, error) {
			if name == "git" && len(args) > 1 && dirty[args[1]] {
				return " M main.go\n", nil
			}
			return "", nil
		},
	}
	return TrimFinishedThreadCaches(context.Background(), cfg, LoadRequestStatuses(f.home), active)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// FEN-1251: a done thread's tagged caches go; everything else in ~/.fen stays.
func TestFinishedThreadCachesOnlyTaggedCachesOfDoneThreads(t *testing.T) {
	f := newFenCacheFixture(t)
	f.request(1248, "resolved")
	f.request(1250, "working")
	f.request(1251, "review")
	f.request(1252, "you")
	ws := ".fen/workspaces/fennec-c98514/"
	models := f.cache(ws+"demo-fen1248/models", validCacheTag)
	nested := f.cache(ws+"demo-fen1248/tools/.venv", validCacheTag)
	untagged := f.write(ws+"demo-fen1248/venv/lib/site.py", "x")
	source := f.write(ws+"demo-fen1248/edit.py", "x")
	badTag := f.cache(ws+"demo-fen1248/fake", "not a cache tag\n")
	working := f.cache(ws+"fen-1250/models", validCacheTag)
	review := f.cache(ws+"fen-1251/models", validCacheTag)
	you := f.cache(ws+"fen-1252/models", validCacheTag)
	unknown := f.cache(ws+"scratch/models", validCacheTag)

	res := f.run(nil, nil)
	for _, gone := range []string{models, nested} {
		if exists(gone) {
			t.Errorf("done thread's tagged cache kept: %s", gone)
		}
	}
	for _, kept := range []string{untagged, source, badTag, working, review, you, unknown} {
		if !exists(kept) {
			t.Errorf("removed %s", kept)
		}
	}
	if res.Removed != 2 || res.FreedBytes < 2048 {
		t.Fatalf("removed=%d freed=%d details=%v", res.Removed, res.FreedBytes, res.Details)
	}
}

func TestFinishedThreadCachesKeepRecentInUseAndDirtyCheckouts(t *testing.T) {
	f := newFenCacheFixture(t)
	f.request(1248, "resolved")
	ws := ".fen/workspaces/fennec-c98514/"
	recent := f.cache(ws+"fen-1248-a/models", validCacheTag)
	f.write(ws+"fen-1248-a/models/new.bin", "fresh")
	open := f.cache(ws+"fen-1248-b/models", validCacheTag)
	dirtyRepo := filepath.Join(f.home, ws+"fen-1248-c")
	f.write(ws+"fen-1248-c/.git/HEAD", "ref: refs/heads/main\n")
	dirty := f.cache(ws+"fen-1248-c/.venv", validCacheTag)
	f.write(ws+"fen-1248-d/.git/HEAD", "ref: refs/heads/main\n")
	clean := f.cache(ws+"fen-1248-d/.venv", validCacheTag)

	f.run([]string{filepath.Join(open, "blob")}, map[string]bool{dirtyRepo: true})
	for _, kept := range []string{recent, open, dirty} {
		if !exists(kept) {
			t.Errorf("removed %s", kept)
		}
	}
	if exists(clean) {
		t.Errorf("clean checkout's cache kept: %s", clean)
	}
}

// Session folders count only when every request that ran in them is done.
func TestFinishedThreadCachesInSessionFolders(t *testing.T) {
	f := newFenCacheFixture(t)
	f.request(748, "resolved", "a8cf64a37b2e9c122114edf72e5cbec2")
	f.request(749, "resolved", "shared0000000000000000000000000a")
	f.request(750, "working", "shared0000000000000000000000000a")
	done := f.cache(".fen/a8cf64a37b2e9c122114edf72e5cbec2/venv", validCacheTag)
	shared := f.cache(".fen/shared0000000000000000000000000a/venv", validCacheTag)
	orphan := f.cache(".fen/fierce-focal/venv", validCacheTag)
	board := f.cache(".fen/board/cache", validCacheTag)

	f.run(nil, nil)
	if exists(done) {
		t.Errorf("done session's cache kept: %s", done)
	}
	for _, kept := range []string{shared, orphan, board} {
		if !exists(kept) {
			t.Errorf("removed %s", kept)
		}
	}
}

func TestFinishedThreadCachesDoNotFollowSymlinks(t *testing.T) {
	f := newFenCacheFixture(t)
	f.request(1248, "resolved")
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "CACHEDIR.TAG"), []byte(validCacheTag), 0o644); err != nil {
		t.Fatal(err)
	}
	f.write(".fen/workspaces/fennec-c98514/fen-1248/keep.txt", "x")
	if err := os.Symlink(outside, filepath.Join(f.home, ".fen/workspaces/fennec-c98514/fen-1248/link")); err != nil {
		t.Fatal(err)
	}
	f.age(outside)
	f.run(nil, nil)
	if !exists(filepath.Join(outside, "CACHEDIR.TAG")) {
		t.Fatal("followed a symlink out of the thread folder")
	}
}

func TestRunIncludesFinishedThreadCaches(t *testing.T) {
	f := newFenCacheFixture(t)
	f.request(1248, "resolved")
	models := f.cache(".fen/workspaces/fennec-c98514/fen-1248/models", validCacheTag)
	rep, err := Run(context.Background(), Config{
		Home:   f.home,
		TmpDir: t.TempDir(),
		DryRun: false,
		DiskUsage: func(string) (DiskStats, error) {
			return DiskStats{TotalMB: 100, UsedMB: 50, AvailMB: 50, UsePct: 50}, nil
		},
		ActivePaths: func() []string { return nil },
		ProcRunning: func(...string) bool { return true },
		RunCmd:      func(context.Context, string, ...string) (string, error) { return "", nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, step := range rep.Steps {
		found = found || step.Name == "finished_thread_caches"
	}
	if !found || exists(models) {
		t.Fatalf("step missing or cache kept: found=%v steps=%+v", found, rep.Steps)
	}
}
