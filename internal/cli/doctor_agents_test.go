package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/agentcmd"
	"fennec/internal/launcher"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type doctorJSONOut struct {
	PathOrder       doctorCheck      `json:"path_order"`
	RCBlock         doctorCheck      `json:"rc_block"`
	ShellSupport    doctorCheck      `json:"shell_support"`
	AgentStatus     doctorCheck      `json:"agent_status"`
	LegacyEntries   doctorCheck      `json:"legacy_entries"`
	CodexDesktopEnv doctorCheck      `json:"codex_desktop_env"`
	Fix             *doctorFixReport `json:"fix"`
}

func writeTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func installTestLegacyEntry(t *testing.T, home, entry string) (target, daemon string) {
	t.Helper()
	target, daemon = filepath.Join(home, "orig-codex"), filepath.Join(home, "fen")
	writeTestFile(t, target, "#!/bin/sh\nexit 0\n", 0700)
	writeTestFile(t, daemon, "#!/bin/sh\nexit 0\n", 0700)
	if err := os.MkdirAll(filepath.Dir(entry), 0700); err != nil {
		t.Fatal(err)
	}
	// The state a 0.5.x Fennec left behind when it wrapped a symlinked entry.
	wrapper := "#!/bin/sh\n# Fennec managed entry v1\nexec '" + daemon + "' dispatch-entry 'codex' '" + target + "' \"$@\"\n"
	writeLegacyWrapperFixture(t, entry, agentcmd.EntryRecord{Link: target, Target: target, Wrapper: wrapper})
	return target, daemon
}

func runDoctorBoth(t *testing.T, deps doctorDeps, fix bool) (string, doctorJSONOut) {
	t.Helper()
	var textBuf, jsonBuf bytes.Buffer
	if err := runDoctorAgents(context.Background(), deps, fix, false, &textBuf); err != nil {
		t.Fatal(err)
	}
	if err := runDoctorAgents(context.Background(), deps, fix, true, &jsonBuf); err != nil {
		t.Fatal(err)
	}
	var out doctorJSONOut
	if err := json.Unmarshal(jsonBuf.Bytes(), &out); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, jsonBuf.String())
	}
	return textBuf.String(), out
}

func baseDoctorDeps(home string) doctorDeps {
	shims := filepath.Join(home, ".local/share/fennec/shims")
	return doctorDeps{
		home:      home,
		goos:      "linux",
		shell:     "/bin/zsh",
		shellPATH: func(context.Context, string) string { return shims + ":/usr/bin" },
		resolve: func(_ context.Context, _, name string) agentResolution {
			return agentResolution{Command: name, Coverage: "not_installed"}
		},
		launchctl:      func(context.Context, ...string) (string, error) { return "", nil },
		managedEntries: func(string) []string { return nil },
		reconcile:      func(context.Context, string, string) terminalIntegrationReport { return terminalIntegrationReport{} },
		rootOwned:      func(string) bool { return false },
	}
}

func TestDoctorCheckPathOrder(t *testing.T) {
	home := t.TempDir()
	shims, deps := filepath.Join(home, ".local/share/fennec/shims"), baseDoctorDeps(home)
	deps.shellPATH = func(context.Context, string) string { return "/usr/bin" }
	if txt, out := runDoctorBoth(t, deps, false); out.PathOrder.Status != "off" || out.PathOrder.Message != shellIntegrationOffMsg || !strings.Contains(txt, "PATH order: off - "+shellIntegrationOffMsg) {
		t.Fatalf("want off without consent, got %+v\n%s", out.PathOrder, txt)
	}
	writeTestFile(t, filepath.Join(shims, "fen"), "#!/bin/sh\n", 0700)
	if txt, out := runDoctorBoth(t, deps, false); out.PathOrder.Status != "mismatch" || !strings.Contains(txt, "is not in login shell PATH") {
		t.Fatalf("want missing-shims mismatch when consented, got %+v\n%s", out.PathOrder, txt)
	}
	deps.shellPATH = func(context.Context, string) string {
		return shims + ":" + filepath.Join(home, ".local/share/mise/shims")
	}
	if txt, out := runDoctorBoth(t, deps, false); out.PathOrder.Status != "ok" || !strings.Contains(txt, "PATH order: ok") {
		t.Fatalf("want ok, got %+v\n%s", out.PathOrder, txt)
	}
	for _, rel := range []string{".local/share/mise/shims", ".asdf/shims", ".volta/bin", ".nvm/versions/node/v22.0.0/bin"} {
		vm := filepath.Join(home, rel)
		deps.shellPATH = func(context.Context, string) string { return vm + ":" + shims }
		if txt, out := runDoctorBoth(t, deps, false); out.PathOrder.Status != "mismatch" || !strings.Contains(out.PathOrder.Message, vm) || !strings.Contains(txt, "precedes") {
			t.Fatalf("%s: %+v\n%s", rel, out.PathOrder, txt)
		}
	}
}

func TestDoctorCheckRCBlock(t *testing.T) {
	home, zdot := t.TempDir(), t.TempDir()
	block := "# >>> Fennec CLI integration >>>\n# <<< Fennec CLI integration <<<\n"
	deps := baseDoctorDeps(home)
	deps.zdot = zdot
	if txt, out := runDoctorBoth(t, deps, false); out.RCBlock.Status != "off" || out.RCBlock.Message != shellIntegrationOffMsg || !strings.Contains(txt, "RC block: off - "+shellIntegrationOffMsg) {
		t.Fatalf("want off without consent, got %+v\n%s", out.RCBlock, txt)
	}
	writeTestFile(t, filepath.Join(home, ".local/share/fennec/shims/fen"), "#!/bin/sh\n", 0700)
	writeTestFile(t, filepath.Join(zdot, ".zshrc"), block, 0600)
	if txt, out := runDoctorBoth(t, deps, false); out.RCBlock.Status != "ok" || !strings.Contains(txt, "RC block: ok") {
		t.Fatalf("want ok, got %+v\n%s", out.RCBlock, txt)
	}
	writeTestFile(t, filepath.Join(zdot, ".zshrc"), "# empty\n", 0600)
	writeTestFile(t, filepath.Join(home, ".zshrc"), block, 0600)
	if txt, out := runDoctorBoth(t, deps, false); out.RCBlock.Status != "mismatch" || !strings.Contains(out.RCBlock.Message, "ZDOTDIR=") || !strings.Contains(txt, "ZDOTDIR=") {
		t.Fatalf("want ZDOTDIR mismatch, got %+v\n%s", out.RCBlock, txt)
	}
}

func TestDoctorCheckShellSupport(t *testing.T) {
	home := t.TempDir()
	rc, deps := filepath.Join(home, ".zshrc"), baseDoctorDeps(home)
	writeTestFile(t, rc, "# ok\n", 0600)
	if txt, out := runDoctorBoth(t, deps, false); out.ShellSupport.Status != "ok" || !strings.Contains(txt, "Shell support: ok") {
		t.Fatalf("want ok, got %+v\n%s", out.ShellSupport, txt)
	}
	unsup := baseDoctorDeps(home)
	unsup.shell = "/usr/local/bin/nu"
	if txt, out := runDoctorBoth(t, unsup, false); out.ShellSupport.Status != "mismatch" || !strings.Contains(txt, "unsupported") {
		t.Fatalf("unsupported: %+v\n%s", out.ShellSupport, txt)
	}
	_ = os.Chmod(rc, 0444)
	if _, out := runDoctorBoth(t, deps, false); out.ShellSupport.Status != "mismatch" || !strings.Contains(out.ShellSupport.Message, "read_only") {
		t.Fatalf("read_only: %+v", out.ShellSupport)
	}
	_ = os.Chmod(rc, 0600)
	writeTestFile(t, filepath.Join(home, ".local/share/chezmoi/dot_zshrc"), "# chezmoi\n", 0600)
	if txt, out := runDoctorBoth(t, deps, false); out.ShellSupport.Status != "mismatch" || !strings.Contains(txt, "managed_by_chezmoi") {
		t.Fatalf("chezmoi: %+v\n%s", out.ShellSupport, txt)
	}
	_ = os.Remove(filepath.Join(home, ".local/share/chezmoi/dot_zshrc"))
	deps.rootOwned = func(p string) bool { return p == rc }
	if _, out := runDoctorBoth(t, deps, false); out.ShellSupport.Status != "mismatch" || !strings.Contains(out.ShellSupport.Message, "owned_by_root") {
		t.Fatalf("root_owned: %+v", out.ShellSupport)
	}
	deps.rootOwned = func(string) bool { return false }
	_ = os.Remove(rc)
	_ = os.Symlink("/nix/store/abc-zshrc", rc)
	if txt, out := runDoctorBoth(t, deps, false); out.ShellSupport.Status != "mismatch" || !strings.Contains(txt, "managed_by_nix") {
		t.Fatalf("nix: %+v\n%s", out.ShellSupport, txt)
	}
}

func TestDoctorCheckAgentStatus(t *testing.T) {
	home := t.TempDir()
	writeTestFile(t, filepath.Join(home, ".config/fennec/takeover.json"), `{"agents":["claude"]}`, 0600)
	writeTestFile(t, filepath.Join(home, ".local/share/fennec/shims/claude"), "#!/bin/sh\n# Fennec managed launcher v1\n", 0700)
	deps := baseDoctorDeps(home)
	deps.resolve = func(_ context.Context, _, name string) agentResolution {
		if name == "claude" {
			return agentResolution{Command: name, Kind: "function", Ours: true, Coverage: "covered_by_function"}
		}
		return agentResolution{Command: name, Coverage: "not_installed"}
	}
	if txt, out := runDoctorBoth(t, deps, false); out.AgentStatus.Status != "ok" || !strings.Contains(txt, "Agent status: ok") {
		t.Fatalf("want ok, got %+v\n%s", out.AgentStatus, txt)
	}
	deps.resolve = func(_ context.Context, _, name string) agentResolution {
		if name == "claude" {
			return agentResolution{Command: name, Kind: "command", Path: "/usr/local/bin/claude", Coverage: "not_covered"}
		}
		return agentResolution{Command: name, Coverage: "not_installed"}
	}
	if txt, out := runDoctorBoth(t, deps, false); out.AgentStatus.Status != "mismatch" || !strings.Contains(txt, "shell integration is consented, but claude is not covered") {
		t.Fatalf("want consented mismatch, got %+v\n%s", out.AgentStatus, txt)
	}
}

func TestDoctorCheckLegacyEntries(t *testing.T) {
	home := t.TempDir()
	deps := baseDoctorDeps(home)
	if txt, out := runDoctorBoth(t, deps, false); out.LegacyEntries.Status != "ok" || !strings.Contains(txt, "Legacy entry wrappers: ok") {
		t.Fatalf("want ok, got %+v\n%s", out.LegacyEntries, txt)
	}
	binDir := filepath.Join(home, "bin")
	writeTestFile(t, filepath.Join(binDir, "codex"), "#!/bin/sh\n# Fennec managed entry v1\n", 0700)
	writeTestFile(t, filepath.Join(home, ".config/fennec/diagnostics/legacy-entries.json"), `{"failed":{"/old/claude":"permission denied"}}`, 0600)
	deps.shellPATH = func(context.Context, string) string { return binDir }
	if txt, out := runDoctorBoth(t, deps, false); out.LegacyEntries.Status != "legacy_entry_wrapper" || !strings.Contains(out.LegacyEntries.Message, "run fen doctor agents --fix") || !strings.Contains(txt, "/old/claude") {
		t.Fatalf("want legacy_entry_wrapper, got %+v\n%s", out.LegacyEntries, txt)
	}
}

func TestDoctorCheckCodexDesktopEnv(t *testing.T) {
	home := t.TempDir()
	deps := baseDoctorDeps(home)
	if txt, out := runDoctorBoth(t, deps, false); out.CodexDesktopEnv.Status != "not_applicable" || !strings.Contains(txt, "Codex Desktop env: not applicable") {
		t.Fatalf("non-darwin: %+v\n%s", out.CodexDesktopEnv, txt)
	}
	deps.goos = "darwin"
	if txt, out := runDoctorBoth(t, deps, false); out.CodexDesktopEnv.Status != "ok" || !strings.Contains(txt, "Codex Desktop env: ok") {
		t.Fatalf("darwin ok: %+v\n%s", out.CodexDesktopEnv, txt)
	}
	deps.launchctl = func(context.Context, ...string) (string, error) { return "ws://127.0.0.1:47631/fennec/secret\n", nil }
	if txt, out := runDoctorBoth(t, deps, false); out.CodexDesktopEnv.Status != "mismatch" || !strings.Contains(out.CodexDesktopEnv.Message, "run fen doctor agents --fix") || !strings.Contains(txt, "CODEX_APP_SERVER_WS_URL") {
		t.Fatalf("darwin mismatch: %+v\n%s", out.CodexDesktopEnv, txt)
	}
}

func TestDoctorLegacyEntryReplacesCoveredByEntry(t *testing.T) {
	home := t.TempDir()
	entry := filepath.Join(home, "codex")
	installTestLegacyEntry(t, home, entry)
	got := classifyResolution(home, agentResolution{Command: "codex", Kind: "command", Path: entry})
	if got.Coverage != "legacy_entry_wrapper" || coveredState(got.Coverage) || coveredState("covered_by_entry") {
		t.Fatalf("want legacy_entry_wrapper uncovered, got %+v", got)
	}
}

func TestDoctorAgentsFix(t *testing.T) {
	home := t.TempDir()
	entry := filepath.Join(home, ".local/bin/codex")
	target, daemon := installTestLegacyEntry(t, home, entry)
	rc := filepath.Join(home, ".zshrc")
	writeTestFile(t, filepath.Join(home, ".config/fennec/takeover.json"), `{"agents":["codex"]}`, 0600)
	writeTestFile(t, rc, "# user\n", 0600)
	rcJSON, _ := json.Marshal([]string{rc})
	writeTestFile(t, filepath.Join(home, ".local/share/fennec/shell-files.json"), string(rcJSON), 0600)

	wsURL, reconcileCalls := "ws://127.0.0.1:47631/fennec/tok", 0
	deps := baseDoctorDeps(home)
	deps.goos, deps.executable = "darwin", daemon
	deps.managedEntries = func(string) []string {
		if _, err := os.Lstat(entry + ".fennec-original.json"); err == nil {
			return []string{entry}
		}
		return nil
	}
	deps.launchctl = func(_ context.Context, args ...string) (string, error) {
		if len(args) >= 2 && args[0] == "unsetenv" && args[1] == chatgptEnvironment {
			wsURL = ""
		}
		return wsURL, nil
	}
	deps.reconcile = func(_ context.Context, h, exe string) terminalIntegrationReport {
		reconcileCalls++
		en, _ := launcher.EnabledAgents(filepath.Join(h, ".config/fennec/takeover.json"))
		_ = launcher.SyncShims(filepath.Join(h, ".local/share/fennec/shims"), exe, en)
		return terminalIntegrationReport{Shell: launcher.InstallShellTargets(launcher.ShellTargets{Home: h, Shell: "/bin/zsh", Dispatcher: exe, Agents: en})}
	}
	deps.resolve = func(_ context.Context, _, name string) agentResolution {
		if name == "codex" {
			return classifyResolution(home, agentResolution{Command: name, Kind: "command", Path: entry})
		}
		return agentResolution{Command: name, Coverage: "not_installed"}
	}
	var out1, out2 bytes.Buffer
	if err := runDoctorAgents(context.Background(), deps, true, true, &out1); err != nil {
		t.Fatal(err)
	}
	if link, err := os.Readlink(entry); err != nil || link != target || wsURL != "" || reconcileCalls != 1 || !hasRCBlock(rc, "zsh") {
		t.Fatalf("fix incomplete: link=%q err=%v wsURL=%q reconcile=%d rc=%t", link, err, wsURL, reconcileCalls, hasRCBlock(rc, "zsh"))
	}
	if err := runDoctorAgents(context.Background(), deps, true, false, &out2); err != nil {
		t.Fatal(err)
	}
	if reconcileCalls != 1 || !strings.Contains(out2.String(), "Fix: nothing to fix") {
		t.Fatalf("second --fix not a no-op (reconcile=%d):\n%s", reconcileCalls, out2.String())
	}

	// No-consent case: rc stays byte-identical after --fix.
	homeNo := t.TempDir()
	rcNo, orig := filepath.Join(homeNo, ".zshrc"), "# untouched\n"
	writeTestFile(t, rcNo, orig, 0600)
	writeTestFile(t, filepath.Join(homeNo, ".config/fennec/takeover.json"), `{"agents":["claude"]}`, 0600)
	depsNo, called := baseDoctorDeps(homeNo), false
	depsNo.reconcile = func(context.Context, string, string) terminalIntegrationReport {
		called = true
		return terminalIntegrationReport{}
	}
	if err := runDoctorAgents(context.Background(), depsNo, true, false, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(rcNo); called || string(after) != orig {
		t.Fatalf("rc changed without consent: called=%t after=%q", called, after)
	}
}

func TestDoctorAgentsCloudNotCoveredMismatch(t *testing.T) {
	home := t.TempDir()
	writeTestFile(t, filepath.Join(home, ".config/fennec/takeover.json"), `{"agents":["claude"]}`, 0600)
	deps := baseDoctorDeps(home)
	deps.resolve = func(_ context.Context, _, name string) agentResolution {
		if name == "claude" {
			return agentResolution{Command: name, Kind: "command", Path: "/opt/homebrew/bin/claude", Coverage: "not_covered"}
		}
		return agentResolution{Command: name, Coverage: "not_installed"}
	}
	if txt, out := runDoctorBoth(t, deps, false); out.AgentStatus.Status != "mismatch" || !strings.Contains(txt, "claude is set to Cloud") || !strings.Contains(txt, "/opt/homebrew/bin/claude") {
		t.Fatalf("want Cloud not_covered mismatch, got %+v\n%s", out.AgentStatus, txt)
	}
}
