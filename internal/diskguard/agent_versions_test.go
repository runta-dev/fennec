package diskguard

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type agentFixture struct {
	t    *testing.T
	home string
	now  time.Time
}

func newAgentFixture(t *testing.T) *agentFixture {
	return &agentFixture{t: t, home: t.TempDir(), now: time.Now()}
}

// install makes an agent installation at rel, last touched hoursAgo.
func (f *agentFixture) install(rel string, hoursAgo int) string {
	f.t.Helper()
	path := filepath.Join(f.home, rel)
	file := path
	if !strings.Contains(rel, "claude/versions") {
		file = filepath.Join(path, "bin", "agent")
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Repeat("x", 1024)), 0o755); err != nil {
		f.t.Fatal(err)
	}
	when := f.now.Add(-time.Duration(hoursAgo) * time.Hour)
	_ = filepath.Walk(path, func(p string, _ os.FileInfo, err error) error {
		if err == nil {
			_ = os.Chtimes(p, when, when)
		}
		return nil
	})
	return path
}

// activate points the agent's command at the installation, as setup does.
func (f *agentFixture) activate(name, install string) {
	f.t.Helper()
	bin := filepath.Join(f.home, ".local", "fennec", "agents", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(install, "bin", "agent"), filepath.Join(bin, name)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *agentFixture) config(critical bool) Config {
	return Config{
		Home:             f.home,
		CriticalPressure: critical,
		Now:              func() time.Time { return f.now },
		ProcRunning:      func(...string) bool { return false },
	}
}

// FEN-1251: each agent keeps its active version and the one before it.
func TestOldAgentVersionsKeepActiveAndPrevious(t *testing.T) {
	f := newAgentFixture(t)
	root := ".local/fennec/agent-versions/"
	oldest := f.install(root+"codex-latest.aaaaaa", 30)
	previous := f.install(root+"codex-latest.bbbbbb", 20)
	active := f.install(root+"codex-latest.cccccc", 10)
	f.activate("codex", active)
	// Active but older than another install: the newer one is "previous".
	grokActive := f.install(root+"grok.dddddd", 50)
	grokNewer := f.install(root+"grok.eeeeee", 40)
	grokOld := f.install(root+"grok.ffffff", 60)
	f.activate("grok", grokActive)
	only := f.install(root+"pi-latest.gggggg", 90)
	f.activate("pi", only)
	native := ".local/share/claude/versions/"
	n1 := f.install(native+"2.1.335", 30)
	n2 := f.install(native+"2.1.336", 20)
	n3 := f.install(native+"2.1.337", 10)

	res := TrimOldAgentVersions(f.config(true), nil)

	for _, kept := range []string{previous, active, grokActive, grokNewer, only, n2, n3} {
		if !exists(kept) {
			t.Errorf("removed %s", kept)
		}
	}
	for _, gone := range []string{oldest, grokOld, n1} {
		if exists(gone) {
			t.Errorf("kept %s", gone)
		}
	}
	if res.Removed != 3 || res.FreedBytes != 3*1024 {
		t.Fatalf("result = %+v", res)
	}
}

func TestOldAgentVersionsKeepInUseRecentAndWithoutPressure(t *testing.T) {
	f := newAgentFixture(t)
	root := ".local/fennec/agent-versions/"
	inUse := f.install(root+"codex-latest.aaaaaa", 40)
	recent := f.install(root+"codex-latest.bbbbbb", 0)
	f.install(root+"codex-latest.cccccc", 20)
	active := f.install(root+"codex-latest.dddddd", 10)
	f.activate("codex", active)

	if res := TrimOldAgentVersions(f.config(false), nil); res.Removed != 0 || !exists(inUse) {
		t.Fatalf("removed without critical pressure: %+v", res)
	}
	// bbbbbb is the newest non-active install, so it is "previous"; cccccc
	// and aaaaaa are stale, and a process still runs aaaaaa.
	running := []string{filepath.Join(inUse, "bin", "agent")}
	res := TrimOldAgentVersions(f.config(true), running)
	if !exists(inUse) || !exists(recent) || !exists(active) {
		t.Fatalf("removed an install in use, the previous one or the active one: %+v", res)
	}
	if exists(filepath.Join(f.home, root+"codex-latest.cccccc")) || res.Removed != 1 {
		t.Fatalf("kept a stale install: %+v", res)
	}

	// An install touched within the hour stays even when it is stale.
	g := newAgentFixture(t)
	fresh := g.install(root+"kimi-latest.aaaaaa", 0)
	g.install(root+"kimi-latest.bbbbbb", 0)
	g.activate("kimi", g.install(root+"kimi-latest.cccccc", 0))
	_ = os.Chtimes(fresh, g.now.Add(-30*time.Minute), g.now.Add(-30*time.Minute))
	if res := TrimOldAgentVersions(g.config(true), nil); res.Removed != 0 {
		t.Fatalf("removed an install touched within the hour: %+v", res)
	}
}

func TestOldAgentVersionsWithoutActiveKeepNewestTwo(t *testing.T) {
	f := newAgentFixture(t)
	root := ".local/fennec/agent-versions/"
	a := f.install(root+"opencode-latest.aaaaaa", 30)
	b := f.install(root+"opencode-latest.bbbbbb", 20)
	c := f.install(root+"opencode-latest.cccccc", 10)
	res := TrimOldAgentVersions(f.config(true), nil)
	if exists(a) || !exists(b) || !exists(c) || res.Removed != 1 {
		t.Fatalf("result = %+v", res)
	}
}

// pnpmFixture makes a store version that dirSize sees as large (a sparse file).
func pnpmFixture(t *testing.T, version string) (home, storeRoot, blob string) {
	home = t.TempDir()
	storeRoot = filepath.Join(home, ".local", "share", "pnpm", "store")
	blob = filepath.Join(storeRoot, version, "files", "00", "unreferenced")
	if err := os.MkdirAll(filepath.Dir(blob), 0o755); err != nil {
		t.Fatal(err)
	}
	fh, err := os.Create(blob)
	if err != nil {
		t.Fatal(err)
	}
	if err := fh.Truncate(pnpmPruneMinBytes + 1); err != nil {
		t.Fatal(err)
	}
	fh.Close()
	corepack := filepath.Join(home, ".local", "fennec", "node", "bin", "corepack")
	if err := os.MkdirAll(filepath.Dir(corepack), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(corepack, []byte("#!/usr/bin/env node\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return home, storeRoot, blob
}

// FEN-1251: the store is only pruned with the pnpm major that owns it; it is
// never removed.
func TestPnpmStorePruneUnderCriticalPressure(t *testing.T) {
	home, storeRoot, blob := pnpmFixture(t, "v10")
	var calls [][]string
	cfg := Config{
		Home:             home,
		CriticalPressure: true,
		ProcRunning:      func(...string) bool { return false },
		RunCmd: func(_ context.Context, name string, args ...string) (string, error) {
			calls = append(calls, append([]string{name}, args...))
			_ = os.Remove(blob) // what prune does to an unreferenced package
			return "Removed 1 package\n", nil
		},
	}
	res := PrunePnpmStore(context.Background(), cfg, nil)
	if len(calls) != 1 {
		t.Fatalf("calls = %v", calls)
	}
	got := strings.Join(calls[0], " ")
	for _, want := range []string{"COREPACK_ENABLE_DOWNLOAD_PROMPT=0", "/.local/fennec/node/bin/node", "/.local/fennec/node/bin/corepack", "pnpm@10 store prune --store-dir " + storeRoot} {
		if !strings.Contains(got, want) {
			t.Errorf("command %q lacks %q", got, want)
		}
	}
	if !exists(filepath.Join(storeRoot, "v10")) {
		t.Fatal("the store itself was removed")
	}
	if res.Removed != 1 || res.FreedBytes != pnpmPruneMinBytes+1 {
		t.Fatalf("result = %+v", res)
	}
}

func TestPnpmStorePruneSkipsWithoutPressureWhileRunningAndInDryRun(t *testing.T) {
	home, storeRoot, blob := pnpmFixture(t, "v10")
	ran := 0
	run := func(context.Context, string, ...string) (string, error) { ran++; return "", nil }
	cases := []struct {
		name   string
		cfg    Config
		active []string
	}{
		{"no pressure", Config{Home: home, ProcRunning: func(...string) bool { return false }, RunCmd: run}, nil},
		{"pnpm running", Config{Home: home, CriticalPressure: true, ProcRunning: func(n ...string) bool { return strings.Join(n, ",") == "pnpm" }, RunCmd: run}, nil},
		{"store open", Config{Home: home, CriticalPressure: true, ProcRunning: func(...string) bool { return false }, RunCmd: run}, []string{filepath.Join(storeRoot, "v10", "files", "00")}},
		{"dry run", Config{Home: home, CriticalPressure: true, DryRun: true, ProcRunning: func(...string) bool { return false }, RunCmd: run}, nil},
	}
	for _, c := range cases {
		PrunePnpmStore(context.Background(), c.cfg, c.active)
		if ran != 0 || !exists(blob) {
			t.Fatalf("%s: pruned (ran=%d)", c.name, ran)
		}
	}
	// A small or empty store version is not worth starting pnpm for.
	small, _, smallBlob := pnpmFixture(t, "v11")
	_ = os.Truncate(smallBlob, 1024)
	PrunePnpmStore(context.Background(), Config{Home: small, CriticalPressure: true, ProcRunning: func(...string) bool { return false }, RunCmd: run}, nil)
	if ran != 0 {
		t.Fatal("pruned a small store")
	}
}

func TestRunIncludesAgentVersionsAndPnpmUnderCriticalPressure(t *testing.T) {
	f := newAgentFixture(t)
	root := ".local/fennec/agent-versions/"
	stale := f.install(root+"codex-latest.aaaaaa", 30)
	f.install(root+"codex-latest.bbbbbb", 20)
	f.activate("codex", f.install(root+"codex-latest.cccccc", 10))
	rep, err := Run(context.Background(), Config{
		Home:   f.home,
		TmpDir: t.TempDir(),
		DiskUsage: func(string) (DiskStats, error) {
			return DiskStats{TotalMB: 100, UsedMB: 91, AvailMB: 9, UsePct: 91}, nil
		},
		ActivePaths: func() []string { return nil },
		ProcRunning: func(...string) bool { return true },
		RunCmd:      func(context.Context, string, ...string) (string, error) { return "", nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, s := range rep.Steps {
		names[s.Name] = true
	}
	if !names["agent_versions"] || !names["pnpm_store"] || exists(stale) {
		t.Fatalf("steps = %+v, stale kept = %v", rep.Steps, exists(stale))
	}
}
