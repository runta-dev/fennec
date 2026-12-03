package agentpath

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Tests never depend on the real login shell: by default the probe has no
// shell. Tests that need one inject a fake script.
func init() {
	LoginShell = func() string { return "" }
	SystemKnownDirs = nil
}

func isolate(t *testing.T, shell string, systemDirs ...string) {
	t.Helper()
	oldShell, oldSystem, oldTimeout := LoginShell, SystemKnownDirs, ProbeTimeout
	LoginShell = func() string { return shell }
	SystemKnownDirs = systemDirs
	ProbeTimeout = 3 * time.Second
	t.Cleanup(func() { LoginShell, SystemKnownDirs, ProbeTimeout = oldShell, oldSystem, oldTimeout })
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func mkdirMode(t *testing.T, dir string, mode os.FileMode) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	return dir
}

func envOf(path string) func(string) string {
	return func(k string) string {
		if k == "PATH" {
			return path
		}
		return ""
	}
}

func augmented(home, processPath string) (string, string) {
	return New(home, envOf(processPath)).Path()
}

func processAlive(pid int) bool {
	if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		s := string(data)
		return !strings.HasPrefix(strings.TrimSpace(s[strings.LastIndex(s, ")")+1:]), "Z")
	}
	if _, err := os.Stat("/proc/self"); err == nil {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

func readPid(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	return pid
}

func TestProbeErrorAndNoShellTags(t *testing.T) {
	home := t.TempDir()
	bad := filepath.Join(t.TempDir(), "bad-shell")
	writeScript(t, bad, "echo oops\nexit 3\n")
	for name, tc := range map[string]struct{ shell, want string }{
		"nonzero exit": {bad, SourceLoginShellError},
		"missing":      {filepath.Join(t.TempDir(), "nope"), SourceLoginShellError},
		"no shell":     {"", SourceProcess},
	} {
		isolate(t, tc.shell)
		if _, source := augmented(home, "/bin"); source != tc.want {
			t.Errorf("%s: source %q, want %q", name, source, tc.want)
		}
	}
}

func TestMergeOrderAndDedupe(t *testing.T) {
	home := t.TempDir()
	a := mkdirMode(t, filepath.Join(t.TempDir(), "a"), 0o755)
	b := mkdirMode(t, filepath.Join(t.TempDir(), "b"), 0o755)
	brew := mkdirMode(t, filepath.Join(t.TempDir(), "brew"), 0o755)
	local := mkdirMode(t, filepath.Join(home, ".local", "bin"), 0o755)
	volta := mkdirMode(t, filepath.Join(home, ".volta", "bin"), 0o755)
	shell := filepath.Join(t.TempDir(), "shell")
	writeScript(t, shell, "printf '%s' '<<FENNEC_PATH:"+b+":"+a+"/:"+local+":FENNEC_PATH>>'\n")
	isolate(t, shell, brew, filepath.Join(t.TempDir(), "missing"))

	path, source := augmented(home, a+":"+a)
	want := strings.Join([]string{a, b, local, brew, volta}, ":")
	if source != SourceLoginShell || path != want {
		t.Fatalf("path %q source %q, want %q", path, source, want)
	}
}

func TestNvmDefaultBin(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".nvm", "versions", "node")
	for _, v := range []string{"v18.20.0", "v20.9.0", "v20.11.0"} {
		mkdirMode(t, filepath.Join(root, v, "bin"), 0o755)
	}
	check := func(alias, want string) {
		t.Helper()
		if alias != "" {
			if err := os.MkdirAll(filepath.Join(home, ".nvm", "alias"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, ".nvm", "alias", "default"), []byte(alias+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if got := NvmDefaultBin(home); got != filepath.Join(root, want, "bin") {
			t.Errorf("alias %q: %s, want %s", alias, got, want)
		}
	}
	check("", "v20.11.0")         // no alias file: newest
	check("18", "v18.20.0")       // major
	check("v20.9.0", "v20.9.0")   // exact
	check("20", "v20.11.0")       // major picks the newest of its line
	check("lts/iron", "v20.11.0") // unresolvable alias: newest
	check("22", "v20.11.0")       // not installed: newest
}

func TestProbeTimeoutFallsBackToKnownDirsAndKillsTheGroup(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	shell := filepath.Join(dir, "slow-shell")
	writeScript(t, shell, "echo $$ > "+dir+"/shell.pid\nsleep 30 &\necho $! > "+dir+"/sleep.pid\nwait\n")
	isolate(t, shell)
	local := mkdirMode(t, filepath.Join(home, ".local", "bin"), 0o755)

	start := time.Now()
	path, source := augmented(home, "/usr/bin:/bin")
	if elapsed := time.Since(start); elapsed > 4500*time.Millisecond {
		t.Fatalf("lookup took %s", elapsed)
	}
	if source != SourceLoginShellTimeout {
		t.Fatalf("source %q", source)
	}
	if want := "/usr/bin:/bin:" + local; path != want {
		t.Fatalf("path %q, want %q", path, want)
	}
	for _, f := range []string{"shell.pid", "sleep.pid"} {
		pid := readPid(t, filepath.Join(dir, f))
		deadline := time.Now().Add(2 * time.Second)
		for processAlive(pid) && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		if processAlive(pid) {
			t.Fatalf("%s process %d is still running", f, pid)
		}
	}
}

func TestLoginShellReadsOnlyPath(t *testing.T) {
	home := t.TempDir()
	agents := filepath.Join(t.TempDir(), "login-bin")
	mkdirMode(t, agents, 0o755)
	dir := t.TempDir()
	shell := filepath.Join(dir, "shell")
	writeScript(t, shell, "echo \"$@\" > "+dir+"/args\n"+
		"echo 'Welcome back'\nSECRET=hunter2\nexport SECRET\n"+
		"printf '%s' '<<FENNEC_PATH:/usr/bin::rel/bin:"+agents+":/bin:FENNEC_PATH>>'\n")
	isolate(t, shell)
	path, source := augmented(home, "/usr/bin:/bin")
	if source != SourceLoginShell || path != "/usr/bin:/bin:"+agents {
		t.Fatalf("path %q source %q", path, source)
	}
	if strings.Contains(path, "hunter2") || strings.Contains(path, "Welcome") {
		t.Fatalf("only PATH is read from the shell: %q", path)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	if !strings.HasPrefix(string(args), "-lic ") || !strings.Contains(string(args), "$") {
		t.Fatalf("shell args %q", args)
	}
}

func TestLoginShellPlainPathOutputIsAccepted(t *testing.T) {
	agents := mkdirMode(t, filepath.Join(t.TempDir(), "login-bin"), 0o755)
	shell := filepath.Join(t.TempDir(), "shell")
	writeScript(t, shell, "printf '%s' '/usr/bin:"+agents+"'\n")
	isolate(t, shell)
	if path, source := augmented(t.TempDir(), ""); source != SourceLoginShell || path != "/usr/bin:"+agents {
		t.Fatalf("path %q source %q", path, source)
	}
}

func TestProbeOutputIsCapped(t *testing.T) {
	shell := filepath.Join(t.TempDir(), "shell")
	writeScript(t, shell, "head -c 300000 /dev/zero | tr '\\0' 'x'\n")
	if got, _ := ProbeLoginShellPath(shell, 3*time.Second); len(got) > probeMaxOutput {
		t.Fatalf("read %d bytes", len(got))
	}
	buf := &limitedBuffer{max: probeMaxOutput}
	if n, err := buf.Write(make([]byte, 3*probeMaxOutput)); n != 3*probeMaxOutput || err != nil || buf.buf.Len() != probeMaxOutput {
		t.Fatalf("wrote %d, kept %d, %v", n, buf.buf.Len(), err)
	}
}

func TestUnusableDirsAreSkipped(t *testing.T) {
	home := t.TempDir()
	open := mkdirMode(t, filepath.Join(t.TempDir(), "open"), 0o777)
	sticky := mkdirMode(t, filepath.Join(t.TempDir(), "sticky"), 0o777|os.ModeSticky)
	system := mkdirMode(t, filepath.Join(t.TempDir(), "system"), 0o777)
	mkdirMode(t, filepath.Join(home, ".local", "bin"), 0o777)
	probed := mkdirMode(t, filepath.Join(t.TempDir(), "probed"), 0o777)
	shell := filepath.Join(t.TempDir(), "shell")
	writeScript(t, shell, "printf '%s' '<<FENNEC_PATH:"+probed+":bin::.:../x:/usr/bin:FENNEC_PATH>>'\n")
	isolate(t, shell, system)

	path, _ := augmented(home, open+":"+sticky+":bin::.:./bin:/bin")
	if path != "/bin:/usr/bin" {
		t.Fatalf("path %q", path)
	}
	for _, bad := range []string{open, sticky, system, probed, filepath.Join(home, ".local", "bin")} {
		if strings.Contains(path, bad) {
			t.Errorf("path %q contains %q", path, bad)
		}
	}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			t.Errorf("non-absolute entry %q", dir)
		}
	}
}

func TestDownloadsIsSkipped(t *testing.T) {
	home := t.TempDir()
	downloads := mkdirMode(t, filepath.Join(home, "Downloads", "bin"), 0o755)
	isolate(t, "")
	if path, _ := augmented(home, downloads+":/bin"); path != "/bin" {
		t.Fatalf("path %q", path)
	}
}

func TestProbeRunsOncePerResolver(t *testing.T) {
	dir := t.TempDir()
	shell := filepath.Join(dir, "shell")
	writeScript(t, shell, "echo x >> "+dir+"/runs\nprintf '%s' '<<FENNEC_PATH:/usr/bin:FENNEC_PATH>>'\n")
	isolate(t, shell)
	runs := func() int {
		data, _ := os.ReadFile(filepath.Join(dir, "runs"))
		return strings.Count(string(data), "x")
	}
	r := New(t.TempDir(), envOf("/bin"))
	for i := 0; i < 3; i++ {
		r.Path()
		r.LoginShellPath()
	}
	if runs() != 1 {
		t.Fatalf("one resolver probed %d times", runs())
	}
	New(t.TempDir(), envOf("/bin")).Path()
	if runs() != 2 {
		t.Fatalf("a second resolver must probe again, runs=%d", runs())
	}
}

func TestReplacePathChangesOnlyPath(t *testing.T) {
	got := ReplacePath([]string{"A=1", "PATH=/x", "B=2"}, "/y")
	if strings.Join(got, ",") != "A=1,B=2,PATH=/y" {
		t.Fatalf("%q", got)
	}
}

func TestAppendLog(t *testing.T) {
	home := t.TempDir()
	AppendLog(home, Record{Caller: "exec-local", Agent: "claude", Resolved: "/fake/home/.local/bin/claude", PathSource: SourceLoginShell})
	AppendLog(home, Record{Caller: "run-agent", Agent: "codex", PathSource: SourceProcess, NotFound: true})
	path := LogPath(home)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"resolved":"/fake/home/.local/bin/claude"`) || !strings.Contains(lines[1], `"not_found":true`) || strings.Contains(lines[1], `"resolved"`) {
		t.Fatalf("log %q", data)
	}
	t.Logf("log line: %s", lines[0])
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v", info.Mode())
	}
	if info, _ := os.Stat(filepath.Dir(path)); info.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", info.Mode())
	}
	// A log over the cap is left alone.
	big := make([]byte, maxLogBytes+1)
	if err := os.WriteFile(path, big, 0o600); err != nil {
		t.Fatal(err)
	}
	AppendLog(home, Record{Caller: "exec-local", Agent: "claude", PathSource: SourceProcess})
	if info, _ := os.Stat(path); info.Size() != int64(len(big)) {
		t.Fatalf("a full log grew to %d", info.Size())
	}
}

func TestAppendLogFailureIsSilent(t *testing.T) {
	home := t.TempDir()
	// logs is a file where the directory should be.
	if err := os.MkdirAll(filepath.Join(home, ".config", "fennec"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "fennec", "logs"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	AppendLog(home, Record{Caller: "exec-local", Agent: "claude", PathSource: SourceProcess})
	AppendLog("relative/home", Record{})
}
