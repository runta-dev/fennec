package diskguard

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCleanBrowserTestProfilesRespectsSafetyBoundaries(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(t.TempDir(), ".fennec-computer")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 11, 4, 0, 0, 0, time.UTC)
	oldTime := now.Add(-3 * time.Hour)
	freshTime := now.Add(-10 * time.Minute)
	veryOldTime := now.Add(-30 * time.Hour)

	makeDir := func(name string, mod time.Time) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(dir, "Preferences")
		if err := os.WriteFile(f, make([]byte, 4096), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(f, mod, mod)
		_ = os.Chtimes(dir, mod, mod)
		return dir
	}

	shared := makeDir("profile", veryOldTime)
	backup := makeDir("backup-screen-1", veryOldTime)
	transfers := makeDir("transfers", veryOldTime)
	perfGuard := makeDir("perf-guard-profile", veryOldTime)
	runtimeDir := makeDir("runtime-1234", veryOldTime)
	resolvedOld := makeDir("fen1293-idle", oldTime)
	resolvedActive := makeDir("fen1295-active", oldTime)
	resolvedFresh := makeDir("fen1295-fresh", freshTime)
	workingOld := makeDir("fen1300-work", oldTime)
	unknownOld := makeDir("fen9999-unknown", oldTime)
	latencyOld := makeDir("latency-profile", veryOldTime)

	statuses := map[RequestKey]string{
		{Prefix: "fen", Number: 1293}: "resolved",
		{Prefix: "fen", Number: 1295}: "done",
		{Prefix: "fen", Number: 1300}: "working",
	}
	cfg := Config{
		Home:               home,
		BrowserComputerDir: root,
		Now:                func() time.Time { return now },
	}
	active := []string{filepath.Join(resolvedActive, "SingletonLock")}

	res := CleanBrowserTestProfiles(cfg, statuses, active, false)
	if res.Removed != 2 {
		t.Fatalf("removed=%d, want 2 (details=%v)", res.Removed, res.Details)
	}
	for _, gone := range []string{resolvedOld, latencyOld} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("expected %s to be removed", gone)
		}
	}
	for _, kept := range []string{shared, backup, transfers, perfGuard, runtimeDir, resolvedActive, resolvedFresh, workingOld, unknownOld} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("expected %s to be kept: %v", kept, err)
		}
	}
}

func TestCleanMacRelayReportsKeepsNewestAndNonSamples(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".local", "state", "fennec", "mac-relay-reports")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 11, 4, 0, 0, 0, time.UTC)

	makeEntry := func(name string, age time.Duration) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(dir, "cloud.log")
		if err := os.WriteFile(f, make([]byte, 2048), 0o600); err != nil {
			t.Fatal(err)
		}
		ts := now.Add(-age)
		_ = os.Chtimes(f, ts, ts)
		_ = os.Chtimes(dir, ts, ts)
		return dir
	}

	newest1 := makeEntry("sample-newest1", 80*time.Hour)
	newest2 := makeEntry("sample-newest2", 90*time.Hour)
	expired := makeEntry("sample-expired", 100*time.Hour)
	inUse := makeEntry("sample-inuse", 120*time.Hour)
	investigation := makeEntry("fen1048-day2", 200*time.Hour)

	cfg := Config{
		Home: home,
		Now:  func() time.Time { return now },
	}
	res := CleanMacRelayReports(cfg, []string{filepath.Join(inUse, "cloud.log")}, false)
	if res.Removed != 1 {
		t.Fatalf("removed=%d, want 1 (details=%v)", res.Removed, res.Details)
	}
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Errorf("expected %s to be removed", expired)
	}
	for _, kept := range []string{newest1, newest2, inUse, investigation} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("expected %s to be kept: %v", kept, err)
		}
	}
}

func TestTrimUvCachePrunesWhenOverCap(t *testing.T) {
	home := t.TempDir()
	uvBin := filepath.Join(home, ".local", "bin", "uv")
	if err := os.MkdirAll(filepath.Dir(uvBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(uvBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(home, ".cache", "uv")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	blob := filepath.Join(cacheDir, "wheel.whl")
	if err := os.WriteFile(blob, make([]byte, 2*1024*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 11, 4, 0, 0, 0, time.UTC)
	old := now.Add(-2 * time.Hour)
	_ = os.Chtimes(blob, old, old)
	_ = os.Chtimes(cacheDir, old, old)

	var calls [][]string
	cfg := Config{
		Home:         home,
		UvCacheCapMB: 1,
		Now:          func() time.Time { return now },
		ProcRunning:  func(...string) bool { return false },
		RunCmd: func(_ context.Context, name string, args ...string) (string, error) {
			calls = append(calls, append([]string{name}, args...))
			_ = os.Remove(blob)
			return "Removed 1 file", nil
		},
	}

	res := TrimUvCache(context.Background(), cfg, nil, false)
	if len(calls) != 1 {
		t.Fatalf("calls=%v, want 1", calls)
	}
	if calls[0][0] != uvBin || strings.Join(calls[0][1:], " ") != "cache prune --cache-dir "+cacheDir {
		t.Fatalf("unexpected uv command: %v", calls[0])
	}
	if res.Removed != 1 || res.FreedBytes < 2*1024*1024 {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestRotateLogsTrimsRelayLogKeepingRecentWindow(t *testing.T) {
	home := t.TempDir()
	relayDir := filepath.Join(home, ".local", "fennec", "relay-abc123")
	if err := os.MkdirAll(relayDir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 11, 4, 0, 0, 0, time.UTC)
	logPath := filepath.Join(relayDir, "log")
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString("2026-12-07T00:00:00Z old storm line " + strings.Repeat("x", 100) + "\n")
	}
	b.WriteString("2026-12-10T10:00:00Z recent line within 48h\n")
	b.WriteString("2026-12-11T03:59:00Z latest line\n")
	if err := os.WriteFile(logPath, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	rotPath := logPath + ".1"
	if err := os.WriteFile(rotPath, []byte("2026-12-05T00:00:00Z stale backup\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	staleTime := now.Add(-96 * time.Hour)
	_ = os.Chtimes(rotPath, staleTime, staleTime)

	cfg := Config{
		Home:             home,
		RelayLogMaxBytes: 1024,
		Now:              func() time.Time { return now },
		RunCmd:           func(_ context.Context, _ string, _ ...string) (string, error) { return "", nil },
	}
	res := RotateLogs(context.Background(), cfg)
	if res.Removed != 2 || res.FreedBytes <= 0 {
		t.Fatalf("unexpected RotateLogs result: %+v", res)
	}
	got, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "old storm line") {
		t.Errorf("expected old storm lines to be trimmed, got: %s", got)
	}
	if !strings.Contains(string(got), "recent line within 48h") || !strings.Contains(string(got), "latest line") {
		t.Errorf("expected recent 48h lines to be preserved, got: %s", got)
	}
	if _, err := os.Stat(rotPath); !os.IsNotExist(err) {
		t.Errorf("expected stale log.1 to be removed")
	}
}
