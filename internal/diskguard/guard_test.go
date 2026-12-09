package diskguard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestIsProtectedBlocksUserDataAndBrowserProfile(t *testing.T) {
	home := "/root"
	mustProtect := []string{
		"/",
		"/root",
		"/root/repos",
		"/var/lib/fennec-browser",
		"/var/lib/fennec-browser/.fennec-computer",
		"/var/lib/fennec-browser/.fennec-computer/profile",
		"/var/lib/fennec-browser/.fennec-computer/profile/Default/Cookies",
		"/root/.fen",
		"/root/.fen/board/projects/fennec-c98514",
		"/root/.fen/67691062de27acec667302751684d041",
		"/root/.local/fennec/previews",
		"/root/.local/fennec/previews/pv_123",
		"/root/.claude/projects",
		"/root/.codex/sessions",
		"/root/.gemini/antigravity-cli",
		"/root/.ssh/id_ed25519",
		"/root/.config/gh",
	}
	for _, p := range mustProtect {
		if !IsProtected(p, home) {
			t.Errorf("expected path %q to be protected", p)
		}
		if err := safeRemoveAll(p, home, false); err == nil {
			t.Errorf("safeRemoveAll(%q) succeeded, want error", p)
		}
	}

	allowed := []string{
		"/root/repos/runta-dev/fennec-fen643",
		"/root/.cache/go-build/ab",
		"/root/.cache/cargo-target/debug/incremental/foo",
		"/tmp/go-build12345",
		"/tmp/puppeteer_dev_chrome_profile-abc",
	}
	for _, p := range allowed {
		if IsProtected(p, home) {
			t.Errorf("expected path %q to be reclaimable, not protected", p)
		}
	}
}

func TestReclaimWorktreesRespectsStatusActiveAndUnpushed(t *testing.T) {
	home := t.TempDir()
	// Create board request statuses:
	// FEN-100: resolved (clean, pushed -> should remove whole worktree + target)
	// FEN-101: resolved (dirty/unpushed -> keep checkout, remove desktop/target + node_modules)
	// FEN-102: working (clean -> MUST KEEP everything)
	// FEN-103: resolved (active process cwd inside -> MUST KEEP everything)
	projDir := filepath.Join(home, ".fen", "board", "projects", "fennec-c98514")
	reqDir := filepath.Join(projDir, "requests")
	if err := os.MkdirAll(reqDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(projDir, "project.json"), []byte(`{"key":"FEN"}`), 0o644)
	for _, r := range []struct {
		name string
		body string
	}{
		{"100.json", `{"number":100,"status":"resolved"}`},
		{"101.json", `{"number":101,"status":"done"}`},
		{"102.json", `{"number":102,"status":"working"}`},
		{"103.json", `{"number":103,"status":"resolved"}`},
		{"104.json", `{"number":104,"status":"resolved"}`},
	} {
		if err := os.WriteFile(filepath.Join(reqDir, r.name), []byte(r.body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	ownerDir := filepath.Join(home, "repos", "runta-dev")
	mkRepo := func(name string, withTarget bool, withNodeModules bool) string {
		dir := filepath.Join(ownerDir, name)
		if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if withTarget {
			p := filepath.Join(dir, "desktop", "target", "debug")
			_ = os.MkdirAll(p, 0o755)
			_ = os.WriteFile(filepath.Join(p, "bin"), make([]byte, 1024), 0o644)
		}
		if withNodeModules {
			p := filepath.Join(dir, "website", "node_modules", "pkg")
			_ = os.MkdirAll(p, 0o755)
			_ = os.WriteFile(filepath.Join(p, "index.js"), make([]byte, 512), 0o644)
		}
		return dir
	}

	wt100 := mkRepo("fennec-fen100f", true, true)
	wt101 := mkRepo("fennec-fen101-retry", true, true)
	wt102 := mkRepo("fennec-fen102a", true, false)
	wt103 := mkRepo("fennec-fen103-check", true, false)
	wt104 := mkRepo("fennec-fen104f", false, false)
	mainRepo := mkRepo("fennec", true, false)

	cfg := Config{
		Home:        home,
		ProcRunning: func(names ...string) bool { return false },
		RunCmd: func(ctx context.Context, name string, args ...string) (string, error) {
			// args: ["-C", dir, "status", "--porcelain"] or ["-C", dir, "log", ...]
			if name == "git" && len(args) >= 3 {
				dir := args[1]
				sub := args[2]
				if sub == "status" {
					if dir == wt104 {
						return " M source.go\n", nil
					}
					if dir == wt100 {
						// Vendor symlinks should be ignored when checking cleanliness.
						return " T desktop/vendor/ghostty\n T desktop/vendor/herdr-core\n", nil
					}
					return "", nil
				}
				if sub == "log" {
					if dir == wt101 {
						return "abc1234 unpushed local commit\n", nil
					}
					return "", nil
				}
			}
			return "", nil
		},
	}

	statuses := LoadRequestStatuses(home)
	active := []string{filepath.Join(wt103, "internal")}
	res := ReclaimWorktrees(context.Background(), cfg, statuses, active)
	if res.Removed == 0 {
		t.Fatalf("expected worktree reclamations, got 0")
	}

	// wt100: clean & pushed resolved -> completely removed.
	if _, err := os.Stat(wt100); !os.IsNotExist(err) {
		t.Errorf("expected resolved clean worktree %s to be removed", wt100)
	}
	// wt101: unpushed resolved -> source kept, desktop/target & website/node_modules removed.
	if _, err := os.Stat(wt101); err != nil {
		t.Errorf("expected unpushed worktree %s to be preserved", wt101)
	}
	if _, err := os.Stat(wt104); err != nil {
		t.Errorf("expected dirty suffixed worktree %s to be preserved", wt104)
	}
	if _, err := os.Stat(filepath.Join(wt101, "desktop", "target")); !os.IsNotExist(err) {
		t.Errorf("expected desktop/target in resolved unpushed worktree to be removed")
	}
	if _, err := os.Stat(filepath.Join(wt101, "website", "node_modules")); !os.IsNotExist(err) {
		t.Errorf("expected website/node_modules in resolved unpushed worktree to be removed")
	}
	// wt102: working -> untouched.
	if _, err := os.Stat(filepath.Join(wt102, "desktop", "target", "debug", "bin")); err != nil {
		t.Errorf("expected working worktree %s and its target to stay untouched", wt102)
	}
	// wt103: active cwd -> untouched.
	if _, err := os.Stat(filepath.Join(wt103, "desktop", "target", "debug", "bin")); err != nil {
		t.Errorf("expected active-cwd worktree %s to stay untouched", wt103)
	}
	// mainRepo: protected -> untouched.
	if _, err := os.Stat(filepath.Join(mainRepo, "desktop", "target", "debug", "bin")); err != nil {
		t.Errorf("expected main checkout %s to stay untouched", mainRepo)
	}
}

func TestTrimGoCacheEnforcesCapOldestFirst(t *testing.T) {
	home := t.TempDir()
	cacheDir := filepath.Join(home, ".cache", "go-build", "00")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 4, 0, 0, 0, time.UTC)

	mkFile := func(name string, size int, age time.Duration) string {
		p := filepath.Join(cacheDir, name)
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(-age)
		_ = os.Chtimes(p, mt, mt)
		return p
	}

	readme := mkFile("README", 100, 72*time.Hour)
	oldest := mkFile("oldest", 800*1024, 5*time.Hour)
	mid := mkFile("mid", 800*1024, 2*time.Hour)
	recent := mkFile("recent", 800*1024, 2*time.Minute)

	cfg := Config{
		Home:         home,
		GoCacheCapMB: 1, // 1 MiB cap; total is 2.4 MiB
		Now:          func() time.Time { return now },
		ProcRunning:  func(names ...string) bool { return false },
	}
	res := TrimGoCache(context.Background(), cfg, nil, false)
	if res.Removed != 2 {
		t.Fatalf("expected 2 old cache files removed, got %d", res.Removed)
	}
	if _, err := os.Stat(oldest); !os.IsNotExist(err) {
		t.Errorf("oldest file should be removed")
	}
	if _, err := os.Stat(mid); !os.IsNotExist(err) {
		t.Errorf("mid file should be removed to fit under cap")
	}
	if _, err := os.Stat(recent); err != nil {
		t.Errorf("recent (<10m) file must be preserved")
	}
	if _, err := os.Stat(readme); err != nil {
		t.Errorf("README must be preserved")
	}
}

func TestTrimGoCacheBudgetsSharedCICache(t *testing.T) {
	home := t.TempDir()
	ciHome := t.TempDir()
	now := time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)
	mkCache := func(root string) string {
		if err := os.MkdirAll(filepath.Join(root, "00"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "README"), []byte(goCacheReadmePrefix+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return root
	}
	mkFile := func(root, name string, size int, age time.Duration) string {
		p := filepath.Join(root, "00", name)
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(-age)
		_ = os.Chtimes(p, mt, mt)
		return p
	}
	own := mkCache(filepath.Join(home, ".cache", "go-build"))
	ci := mkCache(filepath.Join(ciHome, ".cache", "go-build"))
	notGo := filepath.Join(ciHome, "not-go")
	if err := os.MkdirAll(filepath.Join(notGo, "00"), 0o755); err != nil {
		t.Fatal(err)
	}

	ownMid := mkFile(own, "own-mid", 400*1024, 2*time.Hour)
	ciOld := mkFile(ci, "ci-old", 800*1024, 5*time.Hour)
	ciRecent := mkFile(ci, "ci-recent", 800*1024, 5*time.Minute)
	foreign := mkFile(notGo, "keep", 800*1024, 48*time.Hour)

	cfg := Config{
		Home:           home,
		GoCacheCapMB:   1, // total under the budget is 2.0 MiB
		SharedGoCaches: []string{ci, notGo},
		Now:            func() time.Time { return now },
		ProcRunning:    func(names ...string) bool { return false },
	}
	res := TrimGoCache(context.Background(), cfg, nil, false)
	if res.Removed != 2 {
		t.Fatalf("removed %d files, want the old CI entry and the own entry: %+v", res.Removed, res)
	}
	for _, gone := range []string{ciOld, ownMid} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s should be trimmed to fit the shared budget", gone)
		}
	}
	for _, kept := range []string{ciRecent, foreign, filepath.Join(ci, "README")} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s must be preserved: %v", kept, err)
		}
	}
	if _, err := os.Stat(ci); err != nil {
		t.Errorf("shared cache directory must never be removed wholesale: %v", err)
	}
}

func TestTrimCargoTargetsSkipsWhenCargoRunning(t *testing.T) {
	home := t.TempDir()
	inc := filepath.Join(home, ".cache", "cargo-target", "debug", "incremental", "old-session")
	_ = os.MkdirAll(inc, 0o755)
	f := filepath.Join(inc, "data")
	_ = os.WriteFile(f, make([]byte, 4096), 0o644)
	now := time.Date(2026, 12, 3, 4, 0, 0, 0, time.UTC)
	old := now.Add(-48 * time.Hour)
	_ = os.Chtimes(f, old, old)
	_ = os.Chtimes(inc, old, old)

	busyCfg := Config{
		Home:        home,
		Now:         func() time.Time { return now },
		ProcRunning: func(names ...string) bool { return true },
	}
	res := TrimCargoTargets(context.Background(), busyCfg, nil, true)
	if res.Skipped == "" {
		t.Fatalf("expected skip when cargo is running")
	}
	if _, err := os.Stat(inc); err != nil {
		t.Fatalf("incremental dir should remain when cargo is running")
	}

	idleCfg := busyCfg
	idleCfg.ProcRunning = func(names ...string) bool { return false }
	res = TrimCargoTargets(context.Background(), idleCfg, nil, true)
	if res.Removed != 1 {
		t.Fatalf("expected 1 stale incremental dir removed when idle, got %d", res.Removed)
	}
	if _, err := os.Stat(inc); !os.IsNotExist(err) {
		t.Fatalf("stale incremental dir should be removed when idle")
	}
}

func TestTrimCargoTargetsPreservesRecentAndActiveBuilds(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, ".cache", "cargo-target")
	now := time.Date(2026, 12, 3, 4, 0, 0, 0, time.UTC)
	mkBuild := func(name string, age time.Duration) string {
		dir := filepath.Join(target, "debug", "build", "crate", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "output")
		if err := os.WriteFile(path, make([]byte, 2*1024*1024), 0o644); err != nil {
			t.Fatal(err)
		}
		mtime := now.Add(-age)
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		return path
	}
	recent := mkBuild("recent", 5*time.Minute)
	older := mkBuild("older", 45*time.Minute)
	cfg := Config{
		Home:                     home,
		CargoTargetPressureCapMB: 1,
		Now:                      func() time.Time { return now },
		ProcRunning:              func(names ...string) bool { return false },
	}

	res := TrimCargoTargets(context.Background(), cfg, nil, true)
	if res.Removed != 1 {
		t.Fatalf("expected only the older build to be removed, got %d", res.Removed)
	}
	if _, err := os.Stat(recent); err != nil {
		t.Errorf("recent build must survive pressure cap: %v", err)
	}
	if _, err := os.Stat(older); !os.IsNotExist(err) {
		t.Errorf("older build should be removed to fit the cap")
	}

	active := mkBuild("active", 48*time.Hour)
	res = TrimCargoTargets(context.Background(), cfg, []string{filepath.Join(target, "debug")}, true)
	if res.Removed != 0 || len(res.Details) == 0 {
		t.Fatalf("expected active target to be skipped, got %+v", res)
	}
	if _, err := os.Stat(active); err != nil {
		t.Errorf("active target must remain untouched: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res = TrimCargoTargets(ctx, cfg, nil, true)
	if res.Skipped == "" {
		t.Fatal("expected canceled Cargo scan to be reported")
	}
	if _, err := os.Stat(active); err != nil {
		t.Errorf("canceled Cargo scan must not remove build output: %v", err)
	}
}

func TestCacheTrimsSkipActiveGoBuildAndHonorCancellation(t *testing.T) {
	home := t.TempDir()
	cacheFile := filepath.Join(home, ".cache", "go-build", "00", "entry")
	if err := os.MkdirAll(filepath.Dir(cacheFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cacheFile, make([]byte, 2*1024*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(cacheFile, old, old); err != nil {
		t.Fatal(err)
	}
	cfg := Config{
		Home:         home,
		GoCacheCapMB: 1,
		ProcRunning:  func(names ...string) bool { return true },
	}
	res := TrimGoCache(context.Background(), cfg, nil, true)
	if res.Skipped == "" {
		t.Fatal("expected active Go build to skip cache trimming")
	}
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("active Go cache must remain untouched: %v", err)
	}

	cfg.ProcRunning = func(names ...string) bool { return false }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res = TrimGoCache(ctx, cfg, nil, true)
	if res.Skipped == "" {
		t.Fatal("expected canceled walk to be reported")
	}
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("canceled walk must not remove cache entries: %v", err)
	}
}

func TestCleanTmpRespectsActiveAndSystemPaths(t *testing.T) {
	home := t.TempDir()
	tmpDir := t.TempDir()
	now := time.Date(2026, 12, 3, 4, 0, 0, 0, time.UTC)

	mkDir := func(rel string, age time.Duration) string {
		p := filepath.Join(tmpDir, rel)
		_ = os.MkdirAll(p, 0o755)
		f := filepath.Join(p, "f")
		_ = os.WriteFile(f, []byte("x"), 0o644)
		mt := now.Add(-age)
		_ = os.Chtimes(f, mt, mt)
		_ = os.Chtimes(p, mt, mt)
		return p
	}

	staleGoBuild := mkDir("go-build999", 3*time.Hour)
	stalePerf := mkDir("perf-guard.abc", 3*time.Hour)
	activePerf := mkDir("perf-guard.live", 3*time.Hour)
	stalePuppeteer := mkDir("puppeteer_dev_chrome_profile-xyz", 3*time.Hour)
	resolvedFen := mkDir("fen547-artifacts", 2*time.Hour)
	workingFen := mkDir("fen668-artifacts", 2*time.Hour)
	sysDir := mkDir("systemd-private-123", 96*time.Hour)

	statuses := map[RequestKey]string{
		{Prefix: "fen", Number: 547}: "resolved",
		{Prefix: "fen", Number: 668}: "working",
	}
	cfg := Config{
		Home:   home,
		TmpDir: tmpDir,
		Now:    func() time.Time { return now },
	}

	res := CleanTmp(cfg, statuses, []string{filepath.Join(activePerf, "f")}, false)
	if res.Removed != 4 {
		t.Fatalf("expected 4 tmp dirs removed, got %d", res.Removed)
	}
	for _, gone := range []string{staleGoBuild, stalePerf, stalePuppeteer, resolvedFen} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("expected %s to be removed", gone)
		}
	}
	for _, kept := range []string{activePerf, workingFen, sysDir} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("expected %s to be preserved", kept)
		}
	}
}

func TestSelectObsoleteDockerImages(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	imgs := []DockerImage{
		{Repository: "public.ecr.aws/supabase/postgres", Tag: "17.12.0.002", ID: "sha256:newpg", CreatedAt: base},
		{Repository: "public.ecr.aws/supabase/postgres", Tag: "17.6.1.165", ID: "sha256:oldpg", CreatedAt: base.Add(-90 * 24 * time.Hour)},
		{Repository: "public.ecr.aws/supabase/storage-api", Tag: "v1.98.8", ID: "sha256:newst", CreatedAt: base},
		{Repository: "public.ecr.aws/supabase/storage-api", Tag: "v1.70.3", ID: "sha256:inuse", CreatedAt: base.Add(-90 * 24 * time.Hour)},
		{Repository: "fennec-cloud", Tag: "fen559", ID: "sha256:fen559", CreatedAt: base},
		{Repository: "fennec-cloud", Tag: "fen668", ID: "sha256:fen668", CreatedAt: base.Add(time.Hour)},
	}
	inUse := map[string]bool{"sha256:inuse": true}
	statuses := map[RequestKey]string{
		{Prefix: "fen", Number: 559}: "resolved",
		{Prefix: "fen", Number: 668}: "working",
	}

	got := SelectObsoleteDockerImages(imgs, inUse, statuses)
	want := []string{
		"fennec-cloud:fen559",
		"public.ecr.aws/supabase/postgres:17.6.1.165",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SelectObsoleteDockerImages() = %v, want %v", got, want)
	}
}

func TestRotateLogsTruncatesOversizedLog(t *testing.T) {
	home := t.TempDir()
	logPath := filepath.Join(home, ".local", "state", "cloud-disk-sweep.log")
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	content := strings.Repeat("line of sweep output\n", 1000)
	_ = os.WriteFile(logPath, []byte(content), 0o644)

	cfg := Config{
		Home:        home,
		LogMaxBytes: 4096,
		RunCmd:      func(ctx context.Context, name string, args ...string) (string, error) { return "", nil },
	}
	res := RotateLogs(context.Background(), cfg)
	if res.Removed != 1 {
		t.Fatalf("expected 1 log rotated, got %d", res.Removed)
	}
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 1024 {
		t.Fatalf("expected rotated log <= 1024 bytes, got %d", info.Size())
	}
}

func TestRun85PercentGuardAutoCleansBeforeAlerting(t *testing.T) {
	home := t.TempDir()
	tmpDir := t.TempDir()

	// Case 1: starts at 90%, auto-cleanup brings it to 72% -> StillOverThreshold = false.
	calls := 0
	cfg := Config{
		Home:         home,
		TmpDir:       tmpDir,
		ThresholdPct: 85,
		DiskUsage: func(path string) (DiskStats, error) {
			calls++
			if calls == 1 {
				return DiskStats{TotalMB: 100000, UsedMB: 90000, AvailMB: 10000, UsePct: 90}, nil
			}
			return DiskStats{TotalMB: 100000, UsedMB: 72000, AvailMB: 28000, UsePct: 72}, nil
		},
		ActivePaths: func() []string { return nil },
		ProcRunning: func(names ...string) bool { return false },
		RunCmd:      func(ctx context.Context, name string, args ...string) (string, error) { return "", nil },
	}
	rep, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Pressure {
		t.Errorf("expected Pressure=true when starting at 90%%")
	}
	if rep.StillOverThreshold {
		t.Errorf("expected StillOverThreshold=false after recovering to 72%%")
	}
	if rep.FreedMB != 18000 {
		t.Errorf("expected FreedMB=18000, got %d", rep.FreedMB)
	}

	// Case 2: starts at 91%, still 88% after cleanup -> StillOverThreshold = true with TopDirs.
	calls = 0
	cfg.DiskUsage = func(path string) (DiskStats, error) {
		calls++
		if calls == 1 {
			return DiskStats{TotalMB: 100000, UsedMB: 91000, AvailMB: 9000, UsePct: 91}, nil
		}
		return DiskStats{TotalMB: 100000, UsedMB: 88000, AvailMB: 12000, UsePct: 88}, nil
	}
	rep2, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !rep2.StillOverThreshold {
		t.Errorf("expected StillOverThreshold=true when still 88%% >= 85%%")
	}
}

func TestTrimCargoTargetsDropsFreshIncrementalUnderPressure(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, ".cache", "cargo-target", "debug")
	now := time.Date(2026, 12, 3, 15, 10, 0, 0, time.UTC)
	mk := func(rel string, age time.Duration) string {
		dir := filepath.Join(target, rel)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "data")
		if err := os.WriteFile(path, make([]byte, 2*1024*1024), 0o644); err != nil {
			t.Fatal(err)
		}
		mtime := now.Add(-age)
		_ = os.Chtimes(path, mtime, mtime)
		_ = os.Chtimes(dir, mtime, mtime)
		return path
	}
	inc := mk("incremental/service-abc", 2*time.Minute)
	build := mk("build/crate/hash", 2*time.Minute)
	cfg := Config{
		Home:                     home,
		CargoTargetCapMB:         1,
		CargoTargetPressureCapMB: 1,
		Now:                      func() time.Time { return now },
		ProcRunning:              func(names ...string) bool { return false },
	}

	res := TrimCargoTargets(context.Background(), cfg, nil, false)
	if res.Removed != 0 {
		t.Fatalf("without pressure fresh data must stay, got %+v", res)
	}

	res = TrimCargoTargets(context.Background(), cfg, nil, true)
	if res.Removed != 1 {
		t.Fatalf("expected only the fresh incremental session removed, got %+v", res)
	}
	if _, err := os.Stat(inc); !os.IsNotExist(err) {
		t.Errorf("fresh incremental session should be removed under pressure")
	}
	if _, err := os.Stat(build); err != nil {
		t.Errorf("fresh build output must keep recent-build protection: %v", err)
	}
	if len(res.Details) == 0 || !strings.HasPrefix(res.Details[0], "held-recent:") {
		t.Errorf("expected held-recent detail, got %v", res.Details)
	}
	rep := Report{Steps: []StepResult{res, {Name: "go_cache", Skipped: "Go build running"}}}
	if got := rep.HeldSummary(); !strings.Contains(got, "cargo_targets(held-recent:") || !strings.Contains(got, "go_cache(skipped:Go build running)") {
		t.Errorf("unexpected held summary: %s", got)
	}
}

func TestSelectOrphanTestObjectsOnlyOldByocLeftovers(t *testing.T) {
	now := time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)
	objects := []DockerObject{
		{Name: "fennec-byoc-test-old", CreatedAt: now.Add(-10 * time.Hour)},
		{Name: "fennec-byoc-e2e-old", CreatedAt: now.Add(-3 * time.Hour)},
		{Name: "fennec-byoc-test-fresh", CreatedAt: now.Add(-20 * time.Minute)},
		{Name: "fennec-byoc-e2e-unknown"},
		{Name: "supabase_db_old", CreatedAt: now.Add(-48 * time.Hour)},
		{Name: "fennec-byoc-prod", CreatedAt: now.Add(-48 * time.Hour)},
	}
	got := SelectOrphanTestObjects(objects, now, false)
	want := []string{"fennec-byoc-e2e-old", "fennec-byoc-test-old"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selected %v, want %v", got, want)
	}
	if got := SelectOrphanTestObjects(objects, now, true); got != nil {
		t.Fatalf("selected %v while a byoc test runs, want nothing", got)
	}
}

func TestCleanDockerRemovesOrphanByocTestBeforeImagePrune(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("CleanDocker requires docker on PATH")
	}
	now := time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)
	var calls []string
	cfg := Config{
		Home:        t.TempDir(),
		Now:         func() time.Time { return now },
		ProcRunning: func(names ...string) bool { return false },
		RunCmd: func(ctx context.Context, name string, args ...string) (string, error) {
			call := strings.Join(args, " ")
			calls = append(calls, call)
			switch {
			case strings.HasPrefix(call, "ps -a --filter name=fennec-byoc-"):
				return "fennec-byoc-test-e69a\t2026-12-03 17:19:41 +0000 UTC\nfennec-byoc-test-live\t2026-12-04 02:50:00 +0000 UTC\n", nil
			case strings.HasPrefix(call, "volume ls"):
				return "fennec-byoc-e2e-7d5e\nfennec-byoc-e2e-live\nsome-user-volume\n", nil
			case strings.HasPrefix(call, "volume inspect"):
				if strings.Contains(call, "some-user-volume") {
					t.Errorf("inspected a non-test volume: %s", call)
				}
				return "fennec-byoc-e2e-7d5e\t2026-12-03T17:19:40Z\nfennec-byoc-e2e-live\t2026-12-04T02:49:59Z\n", nil
			}
			return "", nil
		},
	}
	res := CleanDocker(context.Background(), cfg, nil, true)
	joined := strings.Join(calls, "\n")
	for _, want := range []string{"rm -f fennec-byoc-test-e69a", "volume rm fennec-byoc-e2e-7d5e"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in calls:\n%s", want, joined)
		}
	}
	for _, keep := range []string{"rm -f fennec-byoc-test-live", "volume rm fennec-byoc-e2e-live", "volume rm some-user-volume"} {
		if strings.Contains(joined, keep) {
			t.Errorf("ran %q on an object that is too recent or not a test object:\n%s", keep, joined)
		}
	}
	if rm, prune := strings.Index(joined, "rm -f fennec-byoc-test-e69a"), strings.Index(joined, "image prune -f"); rm < 0 || prune < rm {
		t.Errorf("orphan containers must go before the image prune:\n%s", joined)
	}
	if res.Removed != 2 {
		t.Errorf("removed %d objects, want 2: %+v", res.Removed, res)
	}

	calls = nil
	cfg.ProcRunning = func(names ...string) bool { return len(names) == 1 && names[0] == "byoc.test" }
	CleanDocker(context.Background(), cfg, nil, true)
	if joined := strings.Join(calls, "\n"); strings.Contains(joined, "fennec-byoc-") {
		t.Errorf("touched BYOC test objects while a byoc test runs:\n%s", joined)
	}
}

func TestCleanTmpRecursesClaudeSessionsAndRunnerPrivateTmp(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC)
	tmp := t.TempDir()
	home := t.TempDir()

	mkDir := func(rel string, age time.Duration) string {
		p := filepath.Join(tmp, rel)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(p, "data")
		if err := os.WriteFile(f, []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(-age)
		_ = os.Chtimes(f, mt, mt)
		_ = os.Chtimes(p, mt, mt)
		return p
	}

	oldSession := mkDir("claude-0/s/old-session", 3*time.Hour)
	freshSession := mkDir("claude-0/s/fresh-session", 10*time.Minute)
	oldRunnerGo := mkDir("systemd-private-abc-fennec-linux-runner.service-xyz/tmp/go-build123", 3*time.Hour)
	activeRunner := mkDir("systemd-private-abc-fennec-linux-runner.service-xyz/tmp/TestEndToEnd1", 5*time.Hour)

	cfg := Config{
		Home:        home,
		TmpDir:      tmp,
		Now:         func() time.Time { return now },
		ProcRunning: func(names ...string) bool { return false },
	}
	res := CleanTmp(cfg, nil, []string{filepath.Join(activeRunner, "bin", "fen")}, true)
	if res.Removed != 2 {
		t.Fatalf("expected 2 removals (oldSession + oldRunnerGo), got %+v", res)
	}
	if _, err := os.Stat(oldSession); !os.IsNotExist(err) {
		t.Errorf("old claude-0/s session should be removed")
	}
	if _, err := os.Stat(freshSession); err != nil {
		t.Errorf("fresh claude-0/s session should stay: %v", err)
	}
	if _, err := os.Stat(oldRunnerGo); !os.IsNotExist(err) {
		t.Errorf("old runner PrivateTmp go-build should be removed")
	}
	if _, err := os.Stat(activeRunner); err != nil {
		t.Errorf("active runner PrivateTmp dir should stay: %v", err)
	}
}

func TestTrimPackageCachesDeliveryStageAndCriticalDownloads(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC)
	home := t.TempDir()
	staleStage := filepath.Join(home, ".cache", "fennec-delivery", "stage", "old-sha")
	freshStage := filepath.Join(home, ".cache", "fennec-delivery", "stage", "new-sha")
	goDl := filepath.Join(home, "go", "pkg", "mod", "cache", "download")
	cargoDl := filepath.Join(home, ".cargo", "registry", "cache")
	for _, d := range []string{staleStage, freshStage, goDl, cargoDl} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(d, "item")
		if err := os.WriteFile(f, []byte("payload"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := now.Add(-3 * time.Hour)
	_ = os.Chtimes(filepath.Join(staleStage, "item"), oldTime, oldTime)
	_ = os.Chtimes(staleStage, oldTime, oldTime)
	freshTime := now.Add(-15 * time.Minute)
	_ = os.Chtimes(filepath.Join(freshStage, "item"), freshTime, freshTime)
	_ = os.Chtimes(freshStage, freshTime, freshTime)

	cfg := Config{
		Home:             home,
		CriticalPressure: true,
		Now:              func() time.Time { return now },
		ProcRunning:      func(names ...string) bool { return false },
	}
	res := TrimPackageCaches(cfg, true)
	if res.Removed < 3 {
		t.Fatalf("expected stale stage + go/cargo download caches removed, got %+v", res)
	}
	if _, err := os.Stat(staleStage); !os.IsNotExist(err) {
		t.Errorf("stale delivery stage should be removed")
	}
	if _, err := os.Stat(freshStage); err != nil {
		t.Errorf("fresh delivery stage should stay: %v", err)
	}
	if _, err := os.Stat(goDl); !os.IsNotExist(err) {
		t.Errorf("go mod download cache should be removed under critical pressure")
	}
	if _, err := os.Stat(cargoDl); !os.IsNotExist(err) {
		t.Errorf("cargo crate cache should be removed under critical pressure")
	}
}

func TestTrimCargoTargetsCriticalReducesBuildGuard(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC)
	home := t.TempDir()
	target := filepath.Join(home, ".cache", "cargo-target", "debug")
	mk := func(rel string, age time.Duration) string {
		dir := filepath.Join(target, rel)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "data")
		if err := os.WriteFile(path, make([]byte, 2*1024*1024), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(-age)
		_ = os.Chtimes(path, mt, mt)
		_ = os.Chtimes(dir, mt, mt)
		return path
	}
	tenMin := mk("build/crate-old/hash", 10*time.Minute)
	twoMin := mk("build/crate-new/hash", 2*time.Minute)

	cfg := Config{
		Home:                     home,
		CargoTargetCapMB:         1,
		CargoTargetPressureCapMB: 1,
		CriticalPressure:         true,
		Now:                      func() time.Time { return now },
		ProcRunning:              func(names ...string) bool { return false },
	}
	res := TrimCargoTargets(context.Background(), cfg, nil, true)
	if res.Removed != 1 {
		t.Fatalf("expected 10m-old build removed under critical pressure, got %+v", res)
	}
	if _, err := os.Stat(tenMin); !os.IsNotExist(err) {
		t.Errorf("10m-old build output should be removed under critical pressure")
	}
	if _, err := os.Stat(twoMin); err != nil {
		t.Errorf("2m-old build output should stay under critical guard: %v", err)
	}
}

func TestCleanDockerCriticalPrunesUnusedImagesAndVolumes(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("CleanDocker requires docker on PATH")
	}
	var calls []string
	cfg := Config{
		Home:             t.TempDir(),
		CriticalPressure: true,
		ProcRunning:      func(names ...string) bool { return false },
		RunCmd: func(ctx context.Context, name string, args ...string) (string, error) {
			calls = append(calls, strings.Join(args, " "))
			return "", nil
		},
	}
	CleanDocker(context.Background(), cfg, nil, true)
	joined := strings.Join(calls, "\n")
	if !strings.Contains(joined, "image prune -af") || !strings.Contains(joined, "volume prune -f") {
		t.Errorf("expected critical docker prune commands, got:\n%s", joined)
	}
}

// FEN-1251: Nightly 48201262405 built fennec-cloud:verify, and a sweep run
// while the job compiled its test binary pruned the image before docker run.
func TestCleanDockerKeepsImagesWhileACIJobRuns(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("CleanDocker requires docker on PATH")
	}
	for _, tc := range []struct {
		name    string
		running string
		wantAll bool
	}{{"idle", "", true}, {"ci job", "Runner.Worker", false}, {"byoc test", "byoc.test", false}} {
		var calls []string
		cfg := Config{
			Home:             t.TempDir(),
			CriticalPressure: true,
			ProcRunning: func(names ...string) bool {
				for _, n := range names {
					if n == tc.running {
						return true
					}
				}
				return false
			},
			RunCmd: func(_ context.Context, _ string, args ...string) (string, error) {
				calls = append(calls, strings.Join(args, " "))
				return "", nil
			},
		}
		CleanDocker(context.Background(), cfg, nil, true)
		joined := strings.Join(calls, "\n")
		if got := strings.Contains(joined, "image prune -af"); got != tc.wantAll {
			t.Errorf("%s: image prune -af ran=%v, want %v:\n%s", tc.name, got, tc.wantAll, joined)
		}
		if got := strings.Contains(joined, "volume prune"); got != tc.wantAll {
			t.Errorf("%s: volume prune ran=%v, want %v", tc.name, got, tc.wantAll)
		}
	}
}
