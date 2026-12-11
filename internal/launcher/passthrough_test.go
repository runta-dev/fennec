package launcher

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestShouldPassthroughMatrix(t *testing.T) {
	interactive := passthroughContext{
		passthroughEnv: false,
		stdinTTY:       true,
		stdoutTTY:      true,
		parentShell:    true,
	}
	if shouldPassthrough("codex", nil, interactive) {
		t.Fatal("interactive terminal codex should be taken over")
	}
	if shouldPassthrough("claude", []string{"fix the bug"}, interactive) {
		t.Fatal("interactive terminal claude with prompt should be taken over")
	}

	cases := []struct {
		name  string
		agent string
		args  []string
		ctx   passthroughContext
	}{
		{
			name:  "env override",
			agent: "codex",
			ctx:   passthroughContext{passthroughEnv: true, stdinTTY: true, stdoutTTY: true, parentShell: true},
		},
		{
			name:  "non-tty stdin",
			agent: "codex",
			ctx:   passthroughContext{stdinTTY: false, stdoutTTY: true, parentShell: true},
		},
		{
			name:  "non-tty stdout",
			agent: "codex",
			ctx:   passthroughContext{stdinTTY: true, stdoutTTY: false, parentShell: true},
		},
		{
			name:  "non-interactive parent",
			agent: "codex",
			ctx:   passthroughContext{stdinTTY: true, stdoutTTY: true, parentShell: false},
		},
		{
			name:  "codex app-server",
			agent: "codex",
			args:  []string{"app-server"},
			ctx:   interactive,
		},
		{
			name:  "codex app-server after global option",
			agent: "codex",
			args:  []string{"-c", "model=o3", "app-server", "--listen", "stdio://"},
			ctx:   interactive,
		},
		{
			name:  "claude print mode",
			agent: "claude",
			args:  []string{"-p", "summarize"},
			ctx:   interactive,
		},
	}
	for _, tc := range cases {
		if !shouldPassthrough(tc.agent, tc.args, tc.ctx) {
			t.Fatalf("%s: expected passthrough", tc.name)
		}
	}
}

func TestPassthroughEnvValue(t *testing.T) {
	for _, truthy := range []string{"1", "true", "TRUE", "yes", " 1 "} {
		if !passthroughEnvValue(truthy) {
			t.Fatalf("expected %q to enable passthrough", truthy)
		}
	}
	for _, falsy := range []string{"", "0", "false", "FALSE", " 0 "} {
		if passthroughEnvValue(falsy) {
			t.Fatalf("expected %q to disable passthrough", falsy)
		}
	}
}

func TestNonInteractiveArgsAllAgents(t *testing.T) {
	shouldPass := []struct {
		agent string
		args  []string
	}{
		// codex
		{"codex", []string{"app-server"}},
		{"codex", []string{"-c", "model=o3", "app-server", "--listen", "stdio://"}},
		{"codex", []string{"--cd", "/tmp", "exec", "run tests"}},
		{"codex", []string{"e", "run tests"}},
		{"codex", []string{"exec-server"}},
		{"codex", []string{"mcp", "list"}},
		{"codex", []string{"mcp-server"}},
		{"codex", []string{"proto"}},
		{"codex", []string{"login"}},
		{"codex", []string{"logout"}},
		{"codex", []string{"completion", "zsh"}},
		{"codex", []string{"review"}},
		{"codex", []string{"doctor"}},
		{"codex", []string{"update"}},
		{"codex", []string{"sandbox", "macos", "ls"}},
		{"codex", []string{"apply"}},
		{"codex", []string{"a"}},
		{"codex", []string{"help"}},
		// claude
		{"claude", []string{"-p", "hello"}},
		{"claude", []string{"--print", "hello"}},
		{"claude", []string{"--output-format", "stream-json"}},
		{"claude", []string{"--output-format=json"}},
		{"claude", []string{"--input-format", "stream-json"}},
		{"claude", []string{"--input-format=stream-json"}},
		{"claude", []string{"--bg"}},
		{"claude", []string{"--background"}},
		{"claude", []string{"mcp", "serve"}},
		{"claude", []string{"--model", "opus", "mcp", "list"}},
		{"claude", []string{"auth", "status"}},
		{"claude", []string{"doctor"}},
		{"claude", []string{"update"}},
		{"claude", []string{"setup-token"}},
		// opencode
		{"opencode", []string{"acp"}},
		{"opencode", []string{"run", "hello"}},
		{"opencode", []string{"serve"}},
		{"opencode", []string{"mcp"}},
		{"opencode", []string{"--completions", "zsh"}},
		// pi
		{"pi", []string{"-p", "hello"}},
		{"pi", []string{"--print", "hello"}},
		{"pi", []string{"--mode", "rpc"}},
		{"pi", []string{"--mode=json"}},
		{"pi", []string{"mcp", "list"}},
		{"pi", []string{"auth"}},
		// kimi
		{"kimi", []string{"-p", "hello"}},
		{"kimi", []string{"--prompt=hello"}},
		{"kimi", []string{"--output-format", "stream-json"}},
		{"kimi", []string{"acp"}},
		{"kimi", []string{"login"}},
		// zcode
		{"zcode", []string{"app-server"}},
		{"zcode", []string{"-p", "hello"}},
		{"zcode", []string{"--prompt", "hello"}},
		{"zcode", []string{"--json"}},
		{"zcode", []string{"login"}},
		// cursor
		{"cursor", []string{"-p", "hello"}},
		{"cursor", []string{"--print"}},
		{"cursor", []string{"--output-format", "stream-json"}},
		{"cursor", []string{"--list-models"}},
		{"cursor", []string{"mcp"}},
		{"cursor", []string{"worker"}},
		{"cursor", []string{"login"}},
		// grok
		{"grok", []string{"-p", "hello"}},
		{"grok", []string{"--output-format=json"}},
		{"grok", []string{"agent", "hello"}},
		{"grok", []string{"mcp"}},
		{"grok", []string{"completions", "zsh"}},
		// agy
		{"agy", []string{"-p", "hello"}},
		{"agy", []string{"--print", "hello"}},
		{"agy", []string{"--output-format", "stream-json"}},
		{"agy", []string{"--input-format=stream-json"}},
		{"agy", []string{"acp"}},
		{"agy", []string{"mcp"}},
	}
	for _, tc := range shouldPass {
		if !NonInteractiveArgs(tc.agent, tc.args) {
			t.Fatalf("expected non-interactive passthrough for %s %v", tc.agent, tc.args)
		}
	}

	shouldTakeover := []struct {
		agent string
		args  []string
	}{
		{"codex", nil},
		{"codex", []string{"fix the app-server"}},
		{"codex", []string{"-m", "o3", "fix the bug"}},
		{"codex", []string{"--", "app-server"}},
		{"codex", []string{"--", "exec"}},
		{"codex", []string{"resume", "--last"}},
		{"codex", []string{"fork"}},
		{"claude", nil},
		{"claude", []string{"explain -p"}},
		{"claude", []string{"--model", "opus", "fix mcp"}},
		{"claude", []string{"--", "-p"}},
		{"claude", []string{"--", "mcp"}},
		{"opencode", nil},
		{"opencode", []string{"."}},
		{"pi", nil},
		{"pi", []string{"--mode", "text"}},
		{"kimi", nil},
		{"kimi", []string{"-m", "k2"}},
		{"zcode", nil},
		{"zcode", []string{"tui"}},
		{"cursor", nil},
		{"cursor", []string{"--model", "sonnet", "hello"}},
		{"grok", nil},
		{"grok", []string{"-m", "grok-4", "hello"}},
		{"agy", nil},
		{"agy", []string{"--prompt-interactive", "hello"}},
	}
	for _, tc := range shouldTakeover {
		if NonInteractiveArgs(tc.agent, tc.args) {
			t.Fatalf("interactive invocation mistaken for non-interactive: %s %v", tc.agent, tc.args)
		}
	}
}

func TestIsInteractiveShellProcess(t *testing.T) {
	interactive := []struct {
		comm    string
		cmdline []string
	}{
		{"zsh", []string{"-zsh"}},
		{"zsh", []string{"/bin/zsh", "-l"}},
		{"bash", []string{"/bin/bash", "--login"}},
		{"fish", []string{"/opt/homebrew/bin/fish"}},
		{"zsh", []string{"/bin/zsh", "-i", "-c", "codex"}},
		{"bash", []string{"/bin/bash", "-ic", "codex"}},
		{"zsh", []string{"zsh", "-o", "err_exit"}},
		{"zsh", nil},
	}
	for _, tc := range interactive {
		if !isInteractiveShellProcess(tc.comm, tc.cmdline) {
			t.Fatalf("expected interactive shell for comm=%q cmdline=%v", tc.comm, tc.cmdline)
		}
	}

	nonInteractive := []struct {
		comm    string
		cmdline []string
	}{
		{"node", []string{"/usr/local/bin/node", "orca.js"}},
		{"Electron", []string{"/Applications/Orca.app/Contents/MacOS/Orca"}},
		{"Code Helper", []string{"/Applications/Visual Studio Code.app/Contents/Frameworks/Code Helper"}},
		{"python3", []string{"python3", "sdk.py"}},
		{"launchd", []string{"/sbin/launchd"}},
		{"", nil},
		{"zsh", []string{"/bin/zsh", "-c", "codex app-server"}},
		{"zsh", []string{"/bin/zsh", "-lc", "codex"}},
		{"sh", []string{"/bin/sh", "-c", "codex"}},
		{"bash", []string{"/bin/bash", "run-codex.sh"}},
		{"sh", []string{"/bin/sh", "--", "script.sh"}},
	}
	for _, tc := range nonInteractive {
		if isInteractiveShellProcess(tc.comm, tc.cmdline) {
			t.Fatalf("expected non-interactive caller for comm=%q cmdline=%v", tc.comm, tc.cmdline)
		}
	}
}

func TestParseProcArgs2(t *testing.T) {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint32(3))
	buf.WriteString("/bin/zsh")
	buf.Write([]byte{0, 0, 0})
	buf.WriteString("-zsh")
	buf.WriteByte(0)
	buf.WriteString("-i")
	buf.WriteByte(0)
	buf.WriteString("-l")
	buf.WriteByte(0)
	buf.WriteString("HOME=/tmp")
	buf.WriteByte(0)

	args, ok := parseProcArgs2(buf.Bytes())
	if !ok {
		t.Fatal("expected valid procargs2")
	}
	if len(args) != 3 || args[0] != "-zsh" || args[1] != "-i" || args[2] != "-l" {
		t.Fatalf("unexpected parsed args: %v", args)
	}
	if _, ok := parseProcArgs2([]byte{1, 2}); ok {
		t.Fatal("short buffer should fail")
	}
}

func TestPassthroughEnvFastPathInShimEntryAndShellFunction(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	realCodex := filepath.Join(bin, "real-codex")
	if err := os.WriteFile(realCodex, []byte("#!/bin/sh\nprintf 'REAL:%s\\n' \"$*\"\nexit 17\n"), 0755); err != nil {
		t.Fatal(err)
	}
	codexEntry := filepath.Join(bin, "codex")
	if err := os.Symlink(realCodex, codexEntry); err != nil {
		t.Fatal(err)
	}
	daemon := filepath.Join(root, "fen")
	if err := os.WriteFile(daemon, []byte("#!/bin/sh\necho SHOULD_NOT_CALL_FEN\nexit 99\n"), 0755); err != nil {
		t.Fatal(err)
	}

	// 1. PATH shim with FENNEC_PASSTHROUGH=1
	shims := filepath.Join(root, "shims")
	if err := InstallShims(shims, daemon, bin); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(shims, "codex"), "hello", "world")
	cmd.Env = append(os.Environ(), PassthroughEnv+"=1")
	out, err := cmd.CombinedOutput()
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 17 || string(out) != "REAL:hello world\n" {
		t.Fatalf("shim passthrough: out=%q err=%v", out, err)
	}

	// 2. Entry wrapper with FENNEC_PASSTHROUGH=1
	if err := InstallEntry(codexEntry, daemon, "codex"); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(codexEntry, "app-server", "--listen", "stdio://")
	cmd.Env = append(os.Environ(), PassthroughEnv+"=1")
	out, err = cmd.CombinedOutput()
	exitErr, ok = err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 17 || string(out) != "REAL:app-server --listen stdio://\n" {
		t.Fatalf("entry passthrough: out=%q err=%v", out, err)
	}

	// 3. Shell function with FENNEC_PASSTHROUGH=1
	if bash, err := exec.LookPath("bash"); err == nil {
		script, err := ShellIntegration("bash", shims, daemon)
		if err != nil {
			t.Fatal(err)
		}
		cmd = exec.Command(bash, "-c", script+"\ncodex from-fn")
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + root, PassthroughEnv + "=1"}
		out, err = cmd.CombinedOutput()
		exitErr, ok = err.(*exec.ExitError)
		if !ok || exitErr.ExitCode() != 17 || !strings.Contains(string(out), "REAL:from-fn") || strings.Contains(string(out), "SHOULD_NOT_CALL_FEN") {
			t.Fatalf("shell function passthrough: out=%q err=%v", out, err)
		}
	}
}
