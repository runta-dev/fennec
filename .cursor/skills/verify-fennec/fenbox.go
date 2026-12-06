// Command fenbox runs the fen CLI in throwaway sandboxes, one HOME per run,
// and records every call as evidence. Run it through ./fenbox; see SKILL.md.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const usage = `usage: fenbox build
       fenbox launch|doctor|prefix|cleanup <run>
       fenbox fen <run> [--step <id>] -- <fen arguments>
       fenbox snapshot <run> <label>`

var name = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

type sandbox struct {
	run, bin, buildInfo, dir, home, evidence string
}

func open(run string) (sandbox, error) {
	root := os.Getenv("FENBOX_ROOT")
	if root == "" {
		root = "/tmp/verify-fennec"
	}
	evidence := os.Getenv("FENBOX_EVIDENCE")
	if evidence == "" {
		evidence = filepath.Join(root, "evidence")
	}
	s := sandbox{run: run, bin: filepath.Join(root, "bin", "fen"), buildInfo: filepath.Join(root, "bin", "fen.json")}
	if run == "" {
		return s, nil
	}
	if !name.MatchString(run) {
		return s, fmt.Errorf("run name %q: use 1-32 lowercase letters, digits and dashes", run)
	}
	s.dir = filepath.Join(root, "runs", run)
	s.home = filepath.Join(s.dir, "home")
	s.evidence = filepath.Join(evidence, run)
	return s, nil
}

// env is the whole environment of every fen process in the sandbox; the
// daemon inherits it from `fen daemon start`.
func (s sandbox) env() []string {
	return []string{
		"HOME=" + s.home,
		"PATH=" + os.Getenv("PATH"),
		"LANG=C.UTF-8",
		"TERM=xterm-256color",
		"FENNEC_TEST_MODE=1",
		"FENNEC_TELEMETRY=off",
		"DO_NOT_TRACK=1",
		"FENNEC_RUNTA_ENV=integration",
	}
}

type build struct {
	SHA256   string `json:"sha256"`
	Commit   string `json:"commit"`
	Dirty    bool   `json:"dirty"`
	BuiltUTC string `json:"built_utc"`
	Go       string `json:"go"`
}

type manifest struct {
	Run         string   `json:"run"`
	Home        string   `json:"home"`
	Binary      build    `json:"binary"`
	Host        string   `json:"host"`
	Kernel      string   `json:"kernel"`
	Environment []string `json:"environment"`
	LaunchedUTC string   `json:"launched_utc"`
	CleanedUTC  string   `json:"cleaned_utc,omitempty"`
}

// daemon is what `fen daemon status` reports; build_id is the sha256 of the
// daemon's executable.
type daemon struct {
	PID        int    `json:"pid"`
	BuildID    string `json:"build_id"`
	Executable string `json:"executable"`
}

func main() {
	code, err := dispatch(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "fenbox:", err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}

func dispatch(args []string) (int, error) {
	if len(args) == 0 {
		return 2, errors.New(usage)
	}
	command, args := args[0], args[1:]
	if command == "build" && len(args) == 0 {
		return 0, buildFen()
	}
	if len(args) == 0 {
		return 2, errors.New(usage)
	}
	s, err := open(args[0])
	if err != nil {
		return 2, err
	}
	switch {
	case command == "launch" && len(args) == 1:
		return 0, s.launch()
	case command == "doctor" && len(args) == 1:
		return s.doctor()
	case command == "prefix" && len(args) == 1:
		fmt.Println("env -i " + shellJoin(s.env()) + " " + shellJoin([]string{s.bin}))
		return 0, nil
	case command == "cleanup" && len(args) == 1:
		return 0, s.cleanup()
	case command == "snapshot" && len(args) == 2:
		return 0, s.snapshot(args[1])
	case command == "fen":
		return s.fen(args[1:])
	}
	return 2, errors.New(usage)
}

func buildFen() error {
	s, _ := open("")
	repo := os.Getenv("FENBOX_REPO")
	if repo == "" {
		return errors.New("FENBOX_REPO is unset; run the ./fenbox wrapper")
	}
	cmd := exec.Command("go", "build", "-trimpath", "-o", s.bin, "./cmd/fen")
	cmd.Dir, cmd.Stdout, cmd.Stderr = repo, os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go build ./cmd/fen: %w", err)
	}
	sum, err := fileSHA256(s.bin)
	if err != nil {
		return err
	}
	commit, _ := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	status, _ := exec.Command("git", "-C", repo, "status", "--porcelain", "--untracked-files=no").Output()
	goVersion, _ := exec.Command("go", "env", "GOVERSION").Output()
	b := build{SHA256: sum, Commit: strings.TrimSpace(string(commit)), Dirty: len(bytes.TrimSpace(status)) > 0,
		BuiltUTC: time.Now().UTC().Format(time.RFC3339), Go: strings.TrimSpace(string(goVersion))}
	if err := writeJSON(s.buildInfo, b); err != nil {
		return err
	}
	fmt.Printf("BUILT %s sha256=%s commit=%.12s dirty=%t\n", s.bin, sum, b.Commit, b.Dirty)
	return nil
}

// launch converges on a running daemon of the current build in this run's
// HOME. A cleaned run's name is not reused, so its evidence stays its own.
func (s sandbox) launch() error {
	var b build
	if err := readJSON(s.buildInfo, &b); err != nil {
		return fmt.Errorf("no build recorded; run fenbox build first")
	}
	if sum, _ := fileSHA256(s.bin); sum != b.SHA256 {
		return fmt.Errorf("%s changed since fenbox build; run fenbox build again", s.bin)
	}
	var m manifest
	if readJSON(filepath.Join(s.evidence, "manifest.json"), &m) == nil && m.CleanedUTC != "" {
		return fmt.Errorf("run %s was cleaned up at %s and its evidence is in %s; launch a new run name", s.run, m.CleanedUTC, s.evidence)
	}
	if err := os.MkdirAll(s.home, 0o700); err != nil {
		return err
	}
	if m.Run == "" {
		host, _ := os.Hostname()
		kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
		m = manifest{Run: s.run, Home: s.home, Binary: b, Host: host, Kernel: runtime.GOOS + "/" + runtime.GOARCH + " " + strings.TrimSpace(string(kernel)),
			Environment: s.env(), LaunchedUTC: time.Now().UTC().Format(time.RFC3339)}
		if err := writeJSON(filepath.Join(s.evidence, "manifest.json"), m); err != nil {
			return err
		}
	}
	d, err := s.daemon()
	if err != nil {
		if code, err := s.record("launch", nil, "daemon", "start"); err != nil || code != 0 {
			return fmt.Errorf("fen daemon start exited %d; see %s/transcript.log", code, s.evidence)
		}
		if code, err := s.record("launch", nil, "status"); err != nil || code != 0 {
			return fmt.Errorf("fen status exited %d after the daemon started", code)
		}
		if d, err = s.daemon(); err != nil {
			return err
		}
	}
	if d.BuildID != b.SHA256 || d.Executable != s.bin {
		return fmt.Errorf("the daemon in %s runs %s build %.12s, not the current build %.12s; run fenbox cleanup %s and launch a new run", s.home, d.Executable, d.BuildID, b.SHA256, s.run)
	}
	fmt.Printf("READY run=%s pid=%d build=%.12s home=%s evidence=%s\n", s.run, d.PID, d.BuildID, s.home, s.evidence)
	return nil
}

func (s sandbox) daemon() (daemon, error) {
	var d daemon
	out, _, code := s.exec(nil, "daemon", "status")
	if code != 0 || json.Unmarshal(out, &d) != nil || d.PID <= 0 {
		return d, fmt.Errorf("no daemon answers in %s", s.home)
	}
	return d, nil
}

func (s sandbox) exec(stdin []byte, args ...string) (stdout, stderr []byte, code int) {
	cmd := exec.Command(s.bin, args...)
	cmd.Env, cmd.Dir = s.env(), s.home
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		code = exit.ExitCode()
	case err != nil:
		code = -1
		errOut.WriteString(err.Error())
	}
	return out.Bytes(), errOut.Bytes(), code
}

// record runs fen, echoes its output and appends the call to transcript.log.
func (s sandbox) record(step string, stdin []byte, args ...string) (int, error) {
	started := time.Now()
	out, errOut, code := s.exec(stdin, args...)
	os.Stdout.Write(out)
	os.Stderr.Write(errOut)
	var entry strings.Builder
	fmt.Fprintf(&entry, "=== step %s  %s\n$ fen %s\n", step, started.UTC().Format(time.RFC3339Nano), shellJoin(args))
	if stdin != nil {
		fmt.Fprintf(&entry, "--- stdin\n%s", withNewline(stdin))
	}
	fmt.Fprintf(&entry, "--- stdout\n%s--- stderr\n%s--- exit %d (%d ms)\n\n", withNewline(out), withNewline(errOut), code, time.Since(started).Milliseconds())
	f, err := os.OpenFile(filepath.Join(s.evidence, "transcript.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return code, err
	}
	defer f.Close()
	_, err = f.WriteString(entry.String())
	return code, err
}

func (s sandbox) fen(args []string) (int, error) {
	step := "-"
	if len(args) > 1 && args[0] == "--step" {
		step, args = args[1], args[2:]
	}
	if len(args) == 0 || args[0] != "--" {
		return 2, errors.New(usage)
	}
	if _, err := os.Stat(s.home); err != nil {
		return 1, fmt.Errorf("run %s is not launched", s.run)
	}
	var stdin []byte
	if info, err := os.Stdin.Stat(); err == nil && info.Mode()&os.ModeCharDevice == 0 {
		if stdin, err = io.ReadAll(os.Stdin); err != nil {
			return 1, err
		}
	}
	return s.record(step, stdin, args[1:]...)
}

type finding struct {
	Check  string `json:"check"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// doctor never starts a daemon: it only calls `fen status` once one answers.
func (s sandbox) doctor() (int, error) {
	var b build
	if err := readJSON(s.buildInfo, &b); err != nil {
		return 1, fmt.Errorf("no build recorded; run fenbox build first")
	}
	var findings []finding
	check := func(name string, ok bool, format string, a ...any) {
		findings = append(findings, finding{name, ok, fmt.Sprintf(format, a...)})
	}
	sum, _ := fileSHA256(s.bin)
	check("build", sum == b.SHA256, "%s sha256 %.12s, recorded %.12s from commit %.12s", s.bin, sum, b.SHA256, b.Commit)
	d, err := s.daemon()
	check("daemon", err == nil && d.BuildID == b.SHA256 && d.Executable == s.bin, "pid %d runs %s build %.12s", d.PID, d.Executable, d.BuildID)
	environ := processEnv(d.PID)
	_, socketErr := os.Stat(filepath.Join(s.home, ".config/fennec/ipc/control.sock"))
	check("data-dir", err == nil && environ["HOME"] == s.home && socketErr == nil, "daemon HOME %q, control socket in it: %t", environ["HOME"], socketErr == nil)
	check("isolation", environ["FENNEC_TEST_MODE"] == "1" && environ["FENNEC_TELEMETRY"] == "off" && environ["FENNEC_RUNTA_ENV"] == "integration",
		"daemon FENNEC_TEST_MODE=%q FENNEC_TELEMETRY=%q FENNEC_RUNTA_ENV=%q", environ["FENNEC_TEST_MODE"], environ["FENNEC_TELEMETRY"], environ["FENNEC_RUNTA_ENV"])
	endpoint, _ := os.ReadFile(filepath.Join(s.home, ".config/fennec/ipc/computer.endpoint"))
	u, _ := url.Parse(strings.TrimSpace(string(endpoint)))
	port, _ := strconv.Atoi(u.Port())
	owned := err == nil && listenerOwnedBy(d.PID, port)
	check("ports", u.Hostname() == "127.0.0.1" && owned, "computer endpoint %s listens in daemon pid %d: %t", u.Host, d.PID, owned)
	var state struct {
		Account struct {
			Status string `json:"status"`
		} `json:"account"`
		Settings struct {
			Environment string `json:"environment"`
			Telemetry   bool   `json:"telemetry"`
		} `json:"settings"`
	}
	if err == nil {
		out, _, _ := s.exec(nil, "status")
		_ = json.Unmarshal(out, &state)
	}
	status := state.Account.Status
	check("auth", (status == "signed_out" || status == "signed_in") && state.Settings.Environment == "integration" && !state.Settings.Telemetry,
		"account %q, environment %q, telemetry %t", status, state.Settings.Environment, state.Settings.Telemetry)
	failed := 0
	for _, f := range findings {
		mark := "PASS"
		if !f.OK {
			mark, failed = "FAIL", failed+1
		}
		fmt.Printf("%s %-9s %s\n", mark, f.Check, f.Detail)
	}
	report := map[string]any{"run": s.run, "checked_utc": time.Now().UTC().Format(time.RFC3339), "findings": findings}
	if err := writeJSON(filepath.Join(s.evidence, "doctor.json"), report); err != nil {
		return 1, err
	}
	if failed > 0 {
		return 1, nil
	}
	return 0, nil
}

// listenerOwnedBy reports whether pid holds the listening TCP socket on port.
func listenerOwnedBy(pid, port int) bool {
	inodes := map[string]bool{}
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, _ := os.ReadFile(table)
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 10 || fields[3] != "0A" {
				continue
			}
			_, hexPort, _ := strings.Cut(fields[1], ":")
			if n, err := strconv.ParseInt(hexPort, 16, 32); err == nil && int(n) == port {
				inodes["socket:["+fields[9]+"]"] = true
			}
		}
	}
	fds, _ := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid))
	for _, fd := range fds {
		if target, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", pid, fd.Name())); err == nil && inodes[target] {
			return true
		}
	}
	return false
}

func processEnv(pid int) map[string]string {
	env := map[string]string{}
	data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	for _, kv := range strings.Split(string(data), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return env
}

// sandboxProcesses lists the processes whose HOME is this sandbox, the only
// ones cleanup signals.
func (s sandbox) sandboxProcesses() []int {
	var pids []int
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil && processEnv(pid)["HOME"] == s.home {
			pids = append(pids, pid)
		}
	}
	return pids
}

func alive(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	_, state, _ := strings.Cut(string(data), ") ")
	return !strings.HasPrefix(state, "Z")
}

func waitGone(pid int, limit time.Duration) bool {
	for deadline := time.Now().Add(limit); alive(pid); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			return false
		}
	}
	return true
}

// snapshot replaces state/<label> with a copy of the sandbox's
// ~/.config/fennec (without ipc/) and ~/.fen.
func (s sandbox) snapshot(label string) error {
	if !name.MatchString(label) {
		return fmt.Errorf("snapshot label %q: use lowercase letters, digits and dashes", label)
	}
	dest := filepath.Join(s.evidence, "state", label)
	staging := dest + ".partial"
	if err := os.RemoveAll(staging); err != nil {
		return err
	}
	copied := 0
	for _, dir := range []string{".config/fennec", ".fen"} {
		err := filepath.WalkDir(filepath.Join(s.home, dir), func(path string, entry fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(s.home, path)
			if entry.IsDir() && rel == ".config/fennec/ipc" {
				return filepath.SkipDir
			}
			if !entry.Type().IsRegular() || filepath.Ext(path) == ".lock" {
				return nil
			}
			copied++
			return copyFile(path, filepath.Join(staging, rel))
		})
		if err != nil {
			return err
		}
	}
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	if err := os.Rename(staging, dest); err != nil {
		return err
	}
	fmt.Printf("SNAPSHOT %s (%d files)\n", dest, copied)
	return nil
}

// cleanup stops what the run started, keeps the evidence and removes the
// sandbox. It reads only current state, so it is safe to rerun.
func (s sandbox) cleanup() error {
	if _, err := os.Stat(filepath.Join(s.home, ".config/fennec/ipc/control.sock")); err == nil {
		_, _ = s.record("cleanup", nil, "daemon", "stop")
	}
	for _, pid := range s.sandboxProcesses() {
		fmt.Printf("STOP pid %d (HOME is this sandbox)\n", pid)
		_ = syscall.Kill(pid, syscall.SIGTERM)
		if !waitGone(pid, 3*time.Second) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			waitGone(pid, time.Second)
		}
	}
	if left := s.sandboxProcesses(); len(left) > 0 {
		return fmt.Errorf("processes %v still run with HOME=%s; sandbox kept", left, s.home)
	}
	sessions, _ := exec.Command("tmux", "list-sessions", "-F", "#{session_name}").Output()
	for _, session := range strings.Fields(string(sessions)) {
		if session == "vf-"+s.run || strings.HasPrefix(session, "vf-"+s.run+"-") {
			fmt.Printf("STOP tmux session %s\n", session)
			_ = exec.Command("tmux", "kill-session", "-t", "="+session).Run()
		}
	}
	logs, _ := filepath.Glob(filepath.Join(s.home, ".config/fennec/logs/*"))
	for _, log := range logs {
		if err := copyFile(log, filepath.Join(s.evidence, "logs", filepath.Base(log))); err != nil {
			return err
		}
	}
	var m manifest
	if readJSON(filepath.Join(s.evidence, "manifest.json"), &m) == nil && m.CleanedUTC == "" {
		m.CleanedUTC = time.Now().UTC().Format(time.RFC3339)
		if err := writeJSON(filepath.Join(s.evidence, "manifest.json"), m); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(s.dir); err != nil {
		return err
	}
	var kept []string
	_ = filepath.WalkDir(s.evidence, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			rel, _ := filepath.Rel(s.evidence, path)
			kept = append(kept, rel)
		}
		return nil
	})
	fmt.Printf("CLEANED %s\nEVIDENCE %s (%d files: %s)\n", s.dir, s.evidence, len(kept), strings.Join(kept, ", "))
	return nil
}

func withNewline(b []byte) string {
	if len(b) == 0 || b[len(b)-1] == '\n' {
		return string(b)
	}
	return string(b) + "\n"
}

func shellJoin(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		if a != "" && !strings.ContainsAny(a, " \t\n'\"\\$`*?[]{}()<>|&;#~") {
			quoted[i] = a
		} else {
			quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(quoted, " ")
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readJSON(path string, into any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

// writeJSON writes through a temporary file so an interrupted run never
// leaves a half-written manifest.
func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}
