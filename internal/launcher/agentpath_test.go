package launcher

import (
	"encoding/json"
	"errors"
	"fennec/internal/agentpath"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Tests never depend on the real login shell: by default the probe has no
// shell and no machine-wide install dir. Tests that need a shell inject a
// fake script.
func init() {
	agentpath.LoginShell = func() string { return "" }
	agentpath.SystemKnownDirs = nil
}

const minimalPath = "/usr/bin:/bin"

func useShell(t *testing.T, shell string) {
	t.Helper()
	oldShell, oldTimeout := agentpath.LoginShell, agentpath.ProbeTimeout
	agentpath.LoginShell = func() string { return shell }
	agentpath.ProbeTimeout = 3 * time.Second
	t.Cleanup(func() { agentpath.LoginShell, agentpath.ProbeTimeout = oldShell, oldTimeout })
}

func script(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// countingShell prints PATH=printed between the probe markers and counts runs.
func countingShell(t *testing.T, printed string) (shell string, runs func() int) {
	t.Helper()
	dir := t.TempDir()
	shell = script(t, filepath.Join(dir, "shell"), "echo x >> "+dir+"/runs\nprintf '%s' '<<FENNEC_PATH:"+printed+":FENNEC_PATH>>'\n")
	return shell, func() int {
		data, _ := os.ReadFile(filepath.Join(dir, "runs"))
		return strings.Count(string(data), "x")
	}
}

func dir(t *testing.T, path string, mode os.FileMode) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// fakeHome is a fake HOME with a minimal process PATH.
func fakeHome(t *testing.T) (home, shims, self string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", minimalPath)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return home, filepath.Join(home, ".local", "share", "fennec", "shims"), self
}

type logLine struct {
	Time       string `json:"time"`
	Caller     string `json:"caller"`
	Agent      string `json:"agent"`
	Resolved   string `json:"resolved"`
	PathSource string `json:"path_source"`
	NotFound   bool   `json:"not_found"`
}

func logLines(t *testing.T, home string) []logLine {
	t.Helper()
	data, err := os.ReadFile(agentpath.LogPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var lines []logLine
	for _, raw := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var line logLine
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		lines = append(lines, line)
	}
	return lines
}

func pathOf(env []string) (string, int) {
	path, n := "", 0
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			path, n = strings.TrimPrefix(kv, "PATH="), n+1
		}
	}
	return path, n
}

func TestPrepareLocalFallsBackToTheAugmentedPath(t *testing.T) {
	home, shims, self := fakeHome(t)
	shell, runs := countingShell(t, "/usr/bin:/bin")
	useShell(t, shell)
	claude := script(t, filepath.Join(home, ".local", "bin", "claude"), "exit 0\n")
	t.Setenv("FENNEC_TEST_KEEP", "1")

	original, env, err := PrepareLocal("claude", home, shims, self)
	if err != nil || original != claude {
		t.Fatalf("original %q, err %v", original, err)
	}
	path, n := pathOf(env)
	if want := minimalPath + ":" + filepath.Dir(claude); n != 1 || path != want {
		t.Fatalf("child PATH %q (%d entries), want %q", path, n, want)
	}
	keep, dispatched := false, false
	for _, kv := range env {
		keep = keep || kv == "FENNEC_TEST_KEEP=1"
		dispatched = dispatched || kv == DispatchedEnv+"=1"
	}
	if !keep || !dispatched {
		t.Fatalf("the rest of the environment must be the local one: %q", env)
	}
	if runs() != 1 {
		t.Fatalf("login shell ran %d times", runs())
	}
	lines := logLines(t, home)
	if len(lines) != 1 || lines[0].Caller != "exec-local" || lines[0].Agent != "claude" || lines[0].Resolved != claude ||
		lines[0].PathSource != agentpath.SourceLoginShell || lines[0].NotFound || lines[0].Time == "" {
		t.Fatalf("log %+v", lines)
	}
	data, _ := os.ReadFile(agentpath.LogPath(home))
	t.Logf("agent-path.log line: %s", strings.TrimSpace(string(data)))
	if info, _ := os.Stat(agentpath.LogPath(home)); info.Mode().Perm() != 0o600 {
		t.Fatalf("log mode %v", info.Mode())
	}
	if info, _ := os.Stat(filepath.Dir(agentpath.LogPath(home))); info.Mode().Perm() != 0o700 {
		t.Fatalf("log dir mode %v", info.Mode())
	}
}

func TestPrepareLocalWithTheProcessPathNeverProbes(t *testing.T) {
	home, shims, self := fakeHome(t)
	shell, runs := countingShell(t, "/usr/bin")
	useShell(t, shell)
	bin := dir(t, filepath.Join(t.TempDir(), "bin"), 0o755)
	claude := script(t, filepath.Join(bin, "claude"), "exit 0\n")
	t.Setenv("PATH", bin+":"+minimalPath)

	original, env, err := PrepareLocal("claude", home, shims, self)
	if err != nil || original != claude {
		t.Fatalf("original %q, err %v", original, err)
	}
	want, _ := LocalAgentEnvironment("claude")
	if strings.Join(env, "\x00") != strings.Join(want, "\x00") {
		t.Fatal("the child environment must stay untouched when the process PATH was enough")
	}
	if runs() != 0 {
		t.Fatalf("the login shell started %d times", runs())
	}
	if lines := logLines(t, home); len(lines) != 0 {
		t.Fatalf("a normal launch wrote %+v", lines)
	}
	if _, err := os.Stat(agentpath.LogPath(home)); err == nil {
		t.Fatal("a normal launch created the log")
	}
}

func TestPrepareLocalNotFoundKeepsTheErrorAndLogsIt(t *testing.T) {
	home, shims, self := fakeHome(t)
	useShell(t, "")
	_, _, err := PrepareLocal("codex", home, shims, self)
	if !errors.Is(err, ErrNotInstalled) || !strings.Contains(err.Error(), "Codex CLI is not installed on this Mac") {
		t.Fatalf("got %v", err)
	}
	_, _, err = PrepareLocal("shell", home, shims, self)
	if err == nil || !strings.Contains(err.Error(), `unsupported agent "shell"`) {
		t.Fatalf("got %v", err)
	}
	lines := logLines(t, home)
	if len(lines) != 1 || !lines[0].NotFound || lines[0].Resolved != "" || lines[0].Agent != "codex" || lines[0].PathSource != agentpath.SourceProcess {
		t.Fatalf("log %+v", lines)
	}
	// Names that are not agents are never looked up, so they never probe.
	if _, err := ResolveOriginalFallback(CallerRunAgent, "../claude", home, shims, self); err == nil {
		t.Fatal("resolved an unsupported name")
	}
	if len(logLines(t, home)) != 1 {
		t.Fatal("an unsupported name must not reach the fallback")
	}
}

func TestPrepareLocalProbeTimeoutFallsBackToKnownDirs(t *testing.T) {
	home, shims, self := fakeHome(t)
	work := t.TempDir()
	shell := script(t, filepath.Join(work, "slow-shell"), "echo $$ > "+work+"/shell.pid\nsleep 30 &\necho $! > "+work+"/sleep.pid\nwait\n")
	useShell(t, shell)
	claude := script(t, filepath.Join(home, ".local", "bin", "claude"), "exit 0\n")

	start := time.Now()
	original, _, err := PrepareLocal("claude", home, shims, self)
	if elapsed := time.Since(start); elapsed > 4500*time.Millisecond {
		t.Fatalf("resolution took %s", elapsed)
	}
	if err != nil || original != claude {
		t.Fatalf("original %q, err %v", original, err)
	}
	if lines := logLines(t, home); len(lines) != 1 || lines[0].PathSource != agentpath.SourceLoginShellTimeout {
		t.Fatalf("log %+v", lines)
	}
	for _, name := range []string{"shell.pid", "sleep.pid"} {
		data, err := os.ReadFile(filepath.Join(work, name))
		if err != nil {
			t.Fatal(err)
		}
		pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
		deadline := time.Now().Add(2 * time.Second)
		for alive(pid) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if alive(pid) {
			t.Fatalf("%s process %d is still running", name, pid)
		}
	}
}

func alive(pid int) bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(data)
	return !strings.HasPrefix(strings.TrimSpace(s[strings.LastIndex(s, ")")+1:]), "Z")
}

func TestFallbackSkipsUnsafeAndRelativeDirs(t *testing.T) {
	home, shims, self := fakeHome(t)
	open := dir(t, filepath.Join(t.TempDir(), "open"), 0o777)
	sticky := dir(t, filepath.Join(t.TempDir(), "sticky"), 0o777|os.ModeSticky)
	probed := dir(t, filepath.Join(t.TempDir(), "probed"), 0o777)
	dir(t, filepath.Join(home, ".local", "bin"), 0o777)
	for _, d := range []string{open, sticky, probed, filepath.Join(home, ".local", "bin")} {
		script(t, filepath.Join(d, "claude"), "exit 0\n")
	}
	work := t.TempDir()
	script(t, filepath.Join(work, "bin", "codex"), "exit 0\n")
	script(t, filepath.Join(work, "codex"), "exit 0\n")
	old, _ := os.Getwd()
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(old) })
	shell := script(t, filepath.Join(t.TempDir(), "shell"), "printf '%s' '<<FENNEC_PATH:"+open+":"+sticky+":"+probed+":bin::.:FENNEC_PATH>>'\n")
	useShell(t, shell)
	t.Setenv("PATH", strings.Join([]string{"bin", "", ".", "./bin", minimalPath}, ":"))

	for _, agent := range []string{"claude", "codex"} {
		if original, _, err := PrepareLocal(agent, home, shims, self); err == nil {
			t.Errorf("%s resolved to %s through an unsafe or relative dir", agent, original)
		}
	}
	// The process PATH itself is resolved exactly as before, so it is only
	// the augmented PATH that drops world-writable entries. Once the dir is
	// private the same agent resolves.
	if err := os.Chmod(filepath.Join(home, ".local", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if original, _, err := PrepareLocal("claude", home, shims, self); err != nil || original != filepath.Join(home, ".local", "bin", "claude") {
		t.Fatalf("original %q, err %v", original, err)
	}
}

func TestFallbackNeverResolvesAShim(t *testing.T) {
	home, shims, self := fakeHome(t)
	script(t, filepath.Join(shims, "claude"), "# Fennec managed launcher v1\nexit 0\n")
	shell := script(t, filepath.Join(t.TempDir(), "shell"), "printf '%s' '<<FENNEC_PATH:"+shims+":FENNEC_PATH>>'\n")
	useShell(t, shell)
	t.Setenv("PATH", shims+":"+minimalPath)
	if original, _, err := PrepareLocal("claude", home, shims, self); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("shim resolved to %q (%v)", original, err)
	}
	// A managed launcher in another dir is skipped by its header, too.
	managed := filepath.Join(home, ".local", "bin")
	script(t, filepath.Join(managed, "claude"), "# Fennec managed launcher v1\nexit 0\n")
	if original, _, err := PrepareLocal("claude", home, shims, self); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("managed launcher resolved to %q (%v)", original, err)
	}
}

func TestResolutionNeverRunsTheBinary(t *testing.T) {
	home, shims, self := fakeHome(t)
	marker := filepath.Join(t.TempDir(), "ran")
	bin := filepath.Join(home, ".local", "bin")
	for _, name := range []string{"claude", "cursor-agent", "agent"} {
		script(t, filepath.Join(bin, name), "echo ran >> "+marker+"\n")
	}
	if _, _, err := PrepareLocal("claude", home, shims, self); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveOriginalFallback(CallerRunAgent, "cursor", home, shims, self); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveCursorAliasFallback(home, shims, self); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("resolution executed an agent binary")
	}
}

func TestALogWriteFailureDoesNotFailTheLaunch(t *testing.T) {
	home, shims, self := fakeHome(t)
	useShell(t, "")
	claude := script(t, filepath.Join(home, ".local", "bin", "claude"), "exit 0\n")
	// logs is a file where the directory should be.
	dir(t, filepath.Join(home, ".config", "fennec"), 0o755)
	if err := os.WriteFile(filepath.Join(home, ".config", "fennec", "logs"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	original, _, err := PrepareLocal("claude", home, shims, self)
	if err != nil || original != claude {
		t.Fatalf("original %q, err %v", original, err)
	}
	if _, _, err := PrepareLocal("codex", home, shims, self); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("got %v", err)
	}
}

func TestCursorAliasAndRunAgentUseTheFallback(t *testing.T) {
	home, shims, self := fakeHome(t)
	useShell(t, "")
	versions := filepath.Join(home, ".local", "share", "cursor-agent", "versions", "1")
	script(t, filepath.Join(versions, "cursor-agent"), "exit 0\n")
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(versions, "cursor-agent"), filepath.Join(bin, "agent")); err != nil {
		t.Fatal(err)
	}
	resolved, err := ResolveCursorAliasFallback(home, shims, self)
	if err != nil || !resolved.Cursor || resolved.Original != filepath.Join(bin, "agent") || resolved.ChildPath != minimalPath+":"+bin {
		t.Fatalf("alias %+v, %v", resolved, err)
	}
	if env, _ := pathOf(resolved.Env([]string{"A=1", "PATH=/x"})); env != resolved.ChildPath {
		t.Fatalf("env PATH %q", env)
	}
	script(t, filepath.Join(bin, "codex"), "exit 0\n")
	run, err := ResolveOriginalFallback(CallerRunAgent, "codex", home, shims, self)
	if err != nil || run.Original != filepath.Join(bin, "codex") || run.ChildPath == "" {
		t.Fatalf("run-agent %+v, %v", run, err)
	}
	lines := logLines(t, home)
	if len(lines) != 2 || lines[0].Caller != "cursor-alias" || lines[0].Agent != "cursor" || lines[1].Caller != "run-agent" || lines[1].Agent != "codex" {
		t.Fatalf("log %+v", lines)
	}
	// The process PATH finds another vendor's `agent` first: an answer, not a miss.
	other := dir(t, filepath.Join(t.TempDir(), "other"), 0o755)
	script(t, filepath.Join(other, "agent"), "exit 0\n")
	t.Setenv("PATH", other+":"+minimalPath)
	resolved, err = ResolveCursorAliasFallback(home, shims, self)
	if err != nil || resolved.Cursor || resolved.ChildPath != "" || len(logLines(t, home)) != 2 {
		t.Fatalf("alias %+v, %v", resolved, err)
	}
}
