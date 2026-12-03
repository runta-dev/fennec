package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"fennec/internal/launcher"
)

// Tests never depend on the real login shell: by default the probe has no
// shell. Tests that need one inject a fake script.
func init() {
	wrappedLoginShell = func() string { return "" }
	wrappedSystemKnownDirs = nil
}

// augmented is the merged PATH and its source tag from a fresh resolver.
func augmented(home, processPath string) (string, string) {
	return newWrappedPathResolver(home, envOf(processPath)).path()
}

// isolateWrappedPath injects the login shell and the system dirs for one test.
func isolateWrappedPath(t *testing.T, shell string, systemDirs ...string) {
	t.Helper()
	oldShell, oldSystem, oldTimeout := wrappedLoginShell, wrappedSystemKnownDirs, wrappedProbeTimeout
	wrappedLoginShell = func() string { return shell }
	wrappedSystemKnownDirs = systemDirs
	wrappedProbeTimeout = 3 * time.Second
	t.Cleanup(func() {
		wrappedLoginShell, wrappedSystemKnownDirs, wrappedProbeTimeout = oldShell, oldSystem, oldTimeout
	})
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

// fakeAgent installs an executable that does nothing.
func fakeAgent(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	writeScript(t, path, "exit 0\n")
	return path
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

func TestMinimalPathFindsAgentsInKnownDirs(t *testing.T) {
	home := t.TempDir()
	brew := filepath.Join(t.TempDir(), "opt", "homebrew", "bin") // stands in for /opt/homebrew/bin
	isolateWrappedPath(t, "", brew)
	claude := fakeAgent(t, filepath.Join(home, ".local", "bin"), "claude")
	cursor := fakeAgent(t, brew, "cursor-agent")
	fakeAgent(t, filepath.Join(home, ".bun", "bin"), "pi")

	get := envOf("/usr/bin:/bin")
	for _, agent := range []string{"claude", "cursor", "pi"} {
		if !localAgentAvailable(agent, home, get) {
			t.Errorf("%s not found with a minimal PATH", agent)
		}
	}
	if localAgentAvailable("codex", home, get) {
		t.Error("codex is not installed anywhere")
	}
	// Without the augmentation the same lookup misses them.
	self, _ := os.Executable()
	if _, err := launcher.ResolveOriginal("claude", "/usr/bin:/bin", filepath.Join(home, ".local", "share", "fennec", "shims"), self); err == nil {
		t.Fatal("a minimal PATH alone must not find claude")
	}
	res := newWrappedPathResolver(home, get).resolveAll()
	if res.Found["claude"] != claude || res.Found["cursor-agent"] != cursor {
		t.Fatalf("resolved %v", res.Found)
	}
	if !reflect.DeepEqual(res.NotFound, []string{"codex"}) {
		t.Fatalf("not found %v", res.NotFound)
	}
}

func TestOnlyTheFourFixedAgentsAreLookedUp(t *testing.T) {
	home := t.TempDir()
	isolateWrappedPath(t, "")
	fakeAgent(t, filepath.Join(home, ".local", "bin"), "opencode")
	fakeAgent(t, filepath.Join(home, ".local", "bin"), "kimi")
	for _, agent := range []string{"opencode", "kimi", "grok", "../claude", ""} {
		if localAgentAvailable(agent, home, envOf("/usr/bin")) {
			t.Errorf("%q must not be looked up", agent)
		}
	}
}

func TestAskCommandEnvCarriesAugmentedPath(t *testing.T) {
	home := t.TempDir()
	isolateWrappedPath(t, "")
	fakeAgent(t, filepath.Join(home, ".local", "bin"), "claude")
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("FENNEC_WRAPPED_TEST_KEEP", "1")

	env := newWrappedPathResolver(home, os.Getenv).askEnv()
	var paths []string
	keep := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			paths = append(paths, strings.TrimPrefix(kv, "PATH="))
		}
		keep = keep || kv == "FENNEC_WRAPPED_TEST_KEEP=1"
	}
	want := "/usr/bin:/bin:" + filepath.Join(home, ".local", "bin")
	if len(paths) != 1 || paths[0] != want {
		t.Fatalf("PATH entries %q, want %q", paths, want)
	}
	if !keep {
		t.Fatal("the rest of the environment must be inherited")
	}
	if got := wrappedAskEnv([]string{"A=1", "PATH=/x", "B=2"}, "/y"); !reflect.DeepEqual(got, []string{"A=1", "B=2", "PATH=/y"}) {
		t.Fatalf("wrappedAskEnv %q", got)
	}
}

func TestAskRunSubprocessGetsAugmentedPath(t *testing.T) {
	home := t.TempDir()
	isolateWrappedPath(t, "")
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	fakeAgent(t, filepath.Join(home, ".local", "bin"), "claude")
	exe := filepath.Join(t.TempDir(), "fake-fen")
	writeScript(t, exe, "printf '%s' \"$PATH\"\n")

	out, err := runLocalAgentAskWithExe(context.Background(), exe, "claude", "hi")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, filepath.Join(home, ".local", "bin")) || !strings.HasPrefix(out, "/usr/bin:/bin") {
		t.Fatalf("ask subprocess PATH = %q", out)
	}
}

func processAlive(pid int) bool {
	if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		s := string(data)
		return !strings.HasPrefix(strings.TrimSpace(s[strings.LastIndex(s, ")")+1:]), "Z")
	}
	if _, err := os.Stat("/proc/self"); err == nil {
		return false // Linux and no entry: gone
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

func TestProbeTimeoutFallsBackAndKillsTheGroup(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	shell := filepath.Join(dir, "slow-shell")
	writeScript(t, shell, "echo $$ > "+dir+"/shell.pid\nsleep 30 &\necho $! > "+dir+"/sleep.pid\nwait\n")
	isolateWrappedPath(t, shell)
	claude := fakeAgent(t, filepath.Join(home, ".local", "bin"), "claude")

	start := time.Now()
	path, source := augmented(home, "/usr/bin:/bin")
	if elapsed := time.Since(start); elapsed > 4500*time.Millisecond {
		t.Fatalf("lookup took %s", elapsed)
	}
	if source != wrappedPathLoginShellTimeout {
		t.Fatalf("source %q", source)
	}
	if want := "/usr/bin:/bin:" + filepath.Dir(claude); path != want {
		t.Fatalf("path %q, want %q", path, want)
	}
	if !localAgentAvailable("claude", home, envOf("/usr/bin:/bin")) {
		t.Fatal("the known dirs must still be searched after a timeout")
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

// countingShell is a fake login shell that appends a line to a counter file
// on every run and prints the given PATH.
func countingShell(t *testing.T, printed string) (shell string, runs func() int) {
	t.Helper()
	dir := t.TempDir()
	shell = filepath.Join(dir, "shell")
	writeScript(t, shell, "echo x >> "+dir+"/runs\nprintf '%s' '<<FENNEC_PATH:"+printed+":FENNEC_PATH>>'\n")
	return shell, func() int {
		data, _ := os.ReadFile(filepath.Join(dir, "runs"))
		return strings.Count(string(data), "x")
	}
}

func TestProbeRunsOncePerRunAndAgainForTheNextRun(t *testing.T) {
	home := t.TempDir()
	shell, runs := countingShell(t, "/usr/bin")
	isolateWrappedPath(t, shell)

	run := newWrappedPathResolver(home, envOf("/bin"))
	for i := 0; i < 3; i++ {
		run.path()
	}
	for _, agent := range wrappedAskAgents {
		run.available(agent)
	}
	run.resolveAll()
	run.askEnv()
	if n := runs(); n != 1 {
		t.Fatalf("one run probed the login shell %d times", n)
	}
	// A second run starts from nothing and probes again.
	next := newWrappedPathResolver(home, envOf("/bin"))
	next.resolveAll()
	next.available("claude")
	if n := runs(); n != 2 {
		t.Fatalf("after a second run the shell ran %d times, want 2", n)
	}
}

func TestSecondRunSeesAnAgentInstalledAfterTheFirst(t *testing.T) {
	home := t.TempDir()
	isolateWrappedPath(t, "")
	get := envOf("/usr/bin:/bin")

	first := newWrappedPathResolver(home, get)
	if first.available("claude") || len(first.resolveAll().Found) != 0 {
		t.Fatal("nothing is installed yet")
	}
	claude := fakeAgent(t, filepath.Join(home, ".local", "bin"), "claude")
	second := newWrappedPathResolver(home, get)
	if !second.available("claude") {
		t.Fatal("the next run must find the agent that was just installed")
	}
	if res := second.resolveAll(); res.Found["claude"] != claude {
		t.Fatalf("resolved %v", res.Found)
	}
	// The standalone check is a fresh run every call too.
	if !localAgentAvailable("claude", home, get) {
		t.Fatal("standalone check missed the new agent")
	}
	if err := os.Remove(claude); err != nil {
		t.Fatal(err)
	}
	if localAgentAvailable("claude", home, get) {
		t.Fatal("standalone check still sees a removed agent")
	}
}

func TestEachAskableCheckProbesTheLoginShell(t *testing.T) {
	home := t.TempDir()
	agents := filepath.Join(t.TempDir(), "login-bin")
	shell, runs := countingShell(t, agents)
	isolateWrappedPath(t, shell)
	get := envOf("/usr/bin")

	// What askable_agents in the settings view does, once per view.
	askable := func() bool { return anyAskableCLI(newWrappedPathResolver(home, get).available) }
	if askable() {
		t.Fatal("no agent yet")
	}
	if n := runs(); n != 1 {
		t.Fatalf("first askable check ran the shell %d times, want 1", n)
	}
	fakeAgent(t, agents, "codex")
	if !askable() {
		t.Fatal("the second check must see the agent installed in between")
	}
	if n := runs(); n != 2 {
		t.Fatalf("two askable checks ran the shell %d times, want 2", n)
	}
	// Standalone callers probe on each call.
	before := runs()
	localAgentAvailable("codex", home, get)
	localAgentAvailable("codex", home, get)
	if n := runs() - before; n != 2 {
		t.Fatalf("two standalone calls ran the shell %d times, want 2", n)
	}
}

func TestOpenRunsEachStartFreshAndAskReusesItsRun(t *testing.T) {
	f := newAskFake(t, "", false)
	home := f.io.home
	shell, runs := countingShell(t, "/usr/bin")
	isolateWrappedPath(t, shell)
	logPath := filepath.Join(home, ".config", "fennec", "logs", "wrapped-launch.log")
	r := &wrappedRunner{io: f.io, logPath: logPath, now: time.Now}
	r.newRun = func() *wrappedPathResolver { return newWrappedPathResolver(home, envOf("/usr/bin:/bin")) }
	open := func() {
		t.Helper()
		if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true,"ask_agents":false}`)); err != nil {
			t.Fatal(err)
		}
		if view := waitWrappedJob(r, 3*time.Second); view.State != "done" {
			t.Fatalf("run: %+v", view)
		}
	}
	lastRecord := func() map[string]any {
		t.Helper()
		data, _ := os.ReadFile(logPath)
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		var rec map[string]any
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &rec); err != nil {
			t.Fatalf("%s: %v", data, err)
		}
		return rec
	}

	open()
	if n := runs(); n != 1 {
		t.Fatalf("first run probed %d times", n)
	}
	if _, found := lastRecord()["resolved_agents"]; found {
		t.Fatal("nothing is installed yet")
	}
	// wrapped.ask works on the report of that run: same resolver, so no new
	// probe (files are still looked at live).
	var asked []string
	r.runIO.askAgent = func(_ context.Context, agent, _ string) (string, error) {
		asked = append(asked, agent)
		return "Working with you feels easy and kind.\n", nil
	}
	fakeAgent(t, filepath.Join(home, ".local", "bin"), "claude")
	if _, err := r.ask(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if n := runs(); n != 1 {
		t.Fatalf("wrapped.ask probed again: %d runs", n)
	}
	if !reflect.DeepEqual(asked, []string{"claude"}) {
		t.Fatalf("ask used the run's lookup, asked %v", asked)
	}
	// Regenerate: a fully fresh run probes again and sees the new agent.
	open()
	if n := runs(); n != 2 {
		t.Fatalf("second run: shell ran %d times, want 2", n)
	}
	resolved, _ := lastRecord()["resolved_agents"].(map[string]any)
	if resolved["claude"] != filepath.Join(home, ".local", "bin", "claude") {
		t.Fatalf("second run record: %v", lastRecord())
	}
}

func TestLoginShellPathIsUsed(t *testing.T) {
	home := t.TempDir()
	agents := filepath.Join(t.TempDir(), "login-bin")
	fakeAgent(t, agents, "codex")
	dir := t.TempDir()
	shell := filepath.Join(dir, "shell")
	// Rc noise around the PATH, an extra variable and a relative entry.
	writeScript(t, shell, "echo \"$@\" > "+dir+"/args\n"+
		"echo 'Welcome back'\nSECRET=hunter2\nexport SECRET\n"+
		"printf '%s' '<<FENNEC_PATH:/usr/bin::rel/bin:"+agents+":/bin:FENNEC_PATH>>'\n")
	isolateWrappedPath(t, shell)

	if !localAgentAvailable("codex", home, envOf("/usr/bin:/bin")) {
		t.Fatal("codex in the login-shell PATH was not found")
	}
	path, source := augmented(home, "/usr/bin:/bin")
	if source != wrappedPathLoginShell {
		t.Fatalf("source %q", source)
	}
	if path != "/usr/bin:/bin:"+agents {
		t.Fatalf("path %q", path)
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
	home := t.TempDir()
	agents := filepath.Join(t.TempDir(), "login-bin")
	fakeAgent(t, agents, "pi")
	shell := filepath.Join(t.TempDir(), "shell")
	writeScript(t, shell, "printf '%s' '/usr/bin:"+agents+"'\n")
	isolateWrappedPath(t, shell)
	if !localAgentAvailable("pi", home, envOf("/usr/bin")) {
		t.Fatal("plain PATH output was not used")
	}
	if _, source := augmented(home, ""); source != wrappedPathLoginShell {
		t.Fatalf("source %q", source)
	}
}

func TestProbeErrorAndNoShellTags(t *testing.T) {
	home := t.TempDir()
	bad := filepath.Join(t.TempDir(), "bad-shell")
	writeScript(t, bad, "echo oops\nexit 3\n")
	for name, tc := range map[string]struct{ shell, want string }{
		"nonzero exit": {bad, wrappedPathLoginShellError},
		"missing":      {filepath.Join(t.TempDir(), "nope"), wrappedPathLoginShellError},
		"no shell":     {"", wrappedPathProcess},
	} {
		isolateWrappedPath(t, tc.shell)
		if _, source := augmented(home, "/bin"); source != tc.want {
			t.Errorf("%s: source %q, want %q", name, source, tc.want)
		}
	}
}

func TestShimDirIsNeverResolved(t *testing.T) {
	home := t.TempDir()
	shims := filepath.Join(home, ".local", "share", "fennec", "shims")
	fakeAgent(t, shims, "claude")
	shell := filepath.Join(t.TempDir(), "shell")
	writeScript(t, shell, "printf '%s' '<<FENNEC_PATH:"+shims+":/usr/bin:FENNEC_PATH>>'\n")
	isolateWrappedPath(t, shell)
	if localAgentAvailable("claude", home, envOf(shims+":/usr/bin")) {
		t.Fatal("an agent only in the Fennec shims dir must not be found")
	}
	if res := newWrappedPathResolver(home, envOf(shims)).resolveAll(); len(res.Found) != 0 {
		t.Fatalf("resolved %v", res.Found)
	}
}

func TestWorldWritableDirsAreSkipped(t *testing.T) {
	home := t.TempDir()
	open := mkdirMode(t, filepath.Join(t.TempDir(), "open"), 0o777)
	sticky := mkdirMode(t, filepath.Join(t.TempDir(), "sticky"), 0o777|os.ModeSticky)
	system := mkdirMode(t, filepath.Join(t.TempDir(), "system"), 0o777)
	fakeAgent(t, open, "claude")
	fakeAgent(t, sticky, "codex")
	fakeAgent(t, system, "pi")
	fakeAgent(t, mkdirMode(t, filepath.Join(home, ".local", "bin"), 0o777), "cursor-agent")

	probed := filepath.Join(t.TempDir(), "probed")
	mkdirMode(t, probed, 0o777)
	shell := filepath.Join(t.TempDir(), "shell")
	writeScript(t, shell, "printf '%s' '<<FENNEC_PATH:"+probed+":FENNEC_PATH>>'\n")
	fakeAgent(t, probed, "claude")
	isolateWrappedPath(t, shell, system)

	get := envOf(open + ":" + sticky)
	for _, agent := range []string{"claude", "codex", "pi", "cursor"} {
		if localAgentAvailable(agent, home, get) {
			t.Errorf("%s found in a world-writable dir", agent)
		}
	}
	path, _ := augmented(home, open+":"+sticky)
	for _, bad := range []string{open, sticky, system, probed, filepath.Join(home, ".local", "bin")} {
		if strings.Contains(path, bad) {
			t.Errorf("path %q contains %q", path, bad)
		}
	}
	// The same dirs are fine once they are not world-writable.
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if !localAgentAvailable("claude", home, get) {
		t.Fatal("claude should be found once the dir is private")
	}
}

func TestRelativeAndEmptyEntriesAreSkipped(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	fakeAgent(t, filepath.Join(work, "bin"), "claude")
	fakeAgent(t, work, "codex")
	old, _ := os.Getwd()
	if err := os.Chdir(work); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(old) })
	shell := filepath.Join(t.TempDir(), "shell")
	writeScript(t, shell, "printf '%s' '<<FENNEC_PATH:bin::.:../x:/usr/bin:FENNEC_PATH>>'\n")
	isolateWrappedPath(t, shell)

	process := "bin::.:./bin:/bin"
	for _, agent := range []string{"claude", "codex"} {
		if localAgentAvailable(agent, home, envOf(process)) {
			t.Errorf("%s found through a relative or empty entry", agent)
		}
	}
	path, _ := augmented(home, process)
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			t.Errorf("non-absolute entry %q in %q", dir, path)
		}
	}
}

func TestDetectionNeverRunsTheBinary(t *testing.T) {
	home := t.TempDir()
	marker := filepath.Join(t.TempDir(), "ran")
	bin := filepath.Join(home, ".local", "bin")
	for _, name := range []string{"claude", "codex", "cursor-agent", "pi"} {
		writeScript(t, filepath.Join(bin, name), "echo ran >> "+marker+"\n")
	}
	isolateWrappedPath(t, "")
	get := envOf("/usr/bin:/bin")
	for _, agent := range wrappedAskAgents {
		if !localAgentAvailable(agent, home, get) {
			t.Fatalf("%s not found", agent)
		}
	}
	if res := newWrappedPathResolver(home, get).resolveAll(); len(res.Found) != 4 {
		t.Fatalf("resolved %v", res.Found)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("detection executed an agent binary")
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
	isolateWrappedPath(t, shell, brew, filepath.Join(t.TempDir(), "missing"))

	path, source := augmented(home, a+":"+a)
	want := strings.Join([]string{a, b, local, brew, volta}, ":")
	if source != wrappedPathLoginShell || path != want {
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
		if got := nvmDefaultBin(home); got != filepath.Join(root, want, "bin") {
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

func TestNvmBinIsOnTheAugmentedPath(t *testing.T) {
	home := t.TempDir()
	isolateWrappedPath(t, "")
	bin := filepath.Join(home, ".nvm", "versions", "node", "v20.11.0", "bin")
	fakeAgent(t, bin, "codex")
	if !localAgentAvailable("codex", home, envOf("/usr/bin:/bin")) {
		t.Fatal("codex under nvm was not found")
	}
}

func TestLaunchLogRecordsResolvedAgentsAndPathSource(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "logs", "wrapped-launch.log")
	r := &wrappedRunner{logPath: logPath, now: time.Now}
	job := &wrappedJob{State: "done", Stage: "open", paths: &wrappedAgentResolution{
		Source:   wrappedPathLoginShell,
		Found:    map[string]string{"claude": "/fake/opt/homebrew/bin/claude", "cursor-agent": "/fake/home/.local/bin/cursor-agent"},
		NotFound: []string{"codex", "pi"},
	}}
	r.appendLaunchLog(job, true, "", "")
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		PathSource string            `json:"path_source"`
		Resolved   map[string]string `json:"resolved_agents"`
		NotFound   []string          `json:"not_found"`
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	if rec.PathSource != "login-shell" || rec.Resolved["claude"] != "/fake/opt/homebrew/bin/claude" ||
		rec.Resolved["cursor-agent"] != "/fake/home/.local/bin/cursor-agent" || !reflect.DeepEqual(rec.NotFound, []string{"codex", "pi"}) {
		t.Fatalf("record %s", data)
	}
	t.Logf("launch log line: %s", strings.TrimSpace(string(data)))

	// A job without a resolution keeps the old shape.
	plain := filepath.Join(t.TempDir(), "plain.log")
	(&wrappedRunner{logPath: plain, now: time.Now}).appendLaunchLog(&wrappedJob{State: "done"}, false, "", "")
	data, _ = os.ReadFile(plain)
	for _, key := range []string{"path_source", "resolved_agents", "not_found"} {
		if strings.Contains(string(data), key) {
			t.Fatalf("%s should be omitted: %s", key, data)
		}
	}
}

func TestOpenRunWritesAgentPathsToTheLaunchLog(t *testing.T) {
	f := newAskFake(t, "", false)
	home := f.io.home
	isolateWrappedPath(t, "")
	claude := fakeAgent(t, filepath.Join(home, ".local", "bin"), "claude")
	logPath := filepath.Join(home, ".config", "fennec", "logs", "wrapped-launch.log")
	r := &wrappedRunner{io: f.io, logPath: logPath, now: time.Now}
	r.newRun = func() *wrappedPathResolver { return newWrappedPathResolver(home, envOf("/usr/bin:/bin")) }
	if _, err := r.open(context.Background(), json.RawMessage(`{"read_consent":true}`)); err != nil {
		t.Fatal(err)
	}
	if view := waitWrappedJob(r, 3*time.Second); view.State != "done" {
		t.Fatalf("run: %+v", view)
	}
	data, _ := os.ReadFile(logPath)
	var rec struct {
		PathSource string            `json:"path_source"`
		Resolved   map[string]string `json:"resolved_agents"`
		NotFound   []string          `json:"not_found"`
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	if rec.PathSource != wrappedPathProcess || rec.Resolved["claude"] != claude ||
		!reflect.DeepEqual(rec.NotFound, []string{"codex", "cursor-agent", "pi"}) {
		t.Fatalf("record %s", data)
	}
}
