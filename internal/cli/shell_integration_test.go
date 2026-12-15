package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/account"
	"fennec/internal/launcher"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func readFileStr(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

func mustAbsent(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("expected absent: %s", p)
		}
	}
}

func setupShellTestEnv(t *testing.T, shellName, zdot, xdg string) (home, exe string) {
	t.Helper()
	home, binDir := t.TempDir(), t.TempDir()
	exe = filepath.Join(binDir, "fen")
	must(t, os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0755))
	shell := filepath.Join(binDir, shellName)
	for k, v := range map[string]string{"HOME": home, "PATH": "", "SHELL": shell, "ZDOTDIR": zdot, "XDG_CONFIG_HOME": xdg} {
		t.Setenv(k, v)
	}
	prev := loginShellOverride
	loginShellOverride = func(context.Context) string { return shell }
	t.Cleanup(func() { loginShellOverride = prev })
	return home, exe
}

func TestShellIntegrationOnPerShell(t *testing.T) {
	ctx := context.Background()
	checkOn := func(t *testing.T, home, exe string, want []string, hintSub string) {
		t.Helper()
		plan, err := getShellIntegration(ctx, home)
		must(t, err)
		res, err := setShellIntegration(ctx, home, exe, true, "cli")
		must(t, err)
		if !reflect.DeepEqual(plan.Files, res.Files) || !reflect.DeepEqual(res.Files, want) {
			t.Fatalf("listed=%v written=%v want=%v", plan.Files, res.Files, want)
		}
		for _, p := range res.Files {
			_, err := os.Stat(p)
			must(t, err)
		}
		if !strings.Contains(res.ReopenHint, hintSub) {
			t.Fatalf("reopen_hint = %q, want %q", res.ReopenHint, hintSub)
		}
	}
	t.Run("zsh_default", func(t *testing.T) {
		home, exe := setupShellTestEnv(t, "zsh", "", "")
		checkOn(t, home, exe, []string{filepath.Join(home, ".zshrc"), filepath.Join(home, ".local/share/fennec/shell-init.sh"), filepath.Join(home, ".local/share/fennec/shims")}, "source ~/.zshrc")
	})
	t.Run("zsh_zdotdir", func(t *testing.T) {
		zdot := t.TempDir()
		home, exe := setupShellTestEnv(t, "zsh", zdot, "")
		homeRC, wantRC := filepath.Join(home, ".zshrc"), filepath.Join(zdot, ".zshrc")
		must(t, os.WriteFile(homeRC, []byte("# untouched\n"), 0644))
		checkOn(t, home, exe, []string{wantRC, filepath.Join(home, ".local/share/fennec/shell-init.sh"), filepath.Join(home, ".local/share/fennec/shims")}, "source "+wantRC)
		if got := readFileStr(homeRC); got != "# untouched\n" {
			t.Fatalf("~/.zshrc modified: %q", got)
		}
	})
	for _, tc := range []struct {
		name, existing, wantProfile string
		untouched                   []string
	}{
		{"bash_profile", ".bash_profile", ".bash_profile", []string{".bash_login", ".profile"}},
		{"bash_login", ".bash_login", ".bash_login", []string{".bash_profile", ".profile"}},
		{"profile", ".profile", ".profile", []string{".bash_profile", ".bash_login"}},
		{"none", "", ".bash_profile", []string{".bash_login", ".profile"}},
	} {
		t.Run("bash_"+tc.name, func(t *testing.T) {
			home, exe := setupShellTestEnv(t, "bash", "", "")
			if tc.existing != "" {
				must(t, os.WriteFile(filepath.Join(home, tc.existing), []byte("# existing\n"), 0644))
			}
			checkOn(t, home, exe, []string{filepath.Join(home, ".bashrc"), filepath.Join(home, tc.wantProfile), filepath.Join(home, ".local/share/fennec/shell-init.sh"), filepath.Join(home, ".local/share/fennec/shims")}, "source ~/.bashrc")
			for _, name := range tc.untouched {
				mustAbsent(t, filepath.Join(home, name))
			}
		})
	}
	t.Run("fish_xdg", func(t *testing.T) {
		xdg := t.TempDir()
		home, exe := setupShellTestEnv(t, "fish", "", xdg)
		wantFish := filepath.Join(xdg, "fish", "conf.d", "fennec.fish")
		checkOn(t, home, exe, []string{wantFish, filepath.Join(home, ".local/share/fennec/shims")}, "source "+wantFish)
		mustAbsent(t, filepath.Join(home, ".local/share/fennec/shell-init.sh"))
	})
}

func TestShellIntegrationOffAndIdempotency(t *testing.T) {
	ctx := context.Background()
	home, exe := setupShellTestEnv(t, "bash", "", "")
	bashrc, profile, initPath := filepath.Join(home, ".bashrc"), filepath.Join(home, ".bash_profile"), filepath.Join(home, ".local/share/fennec/shell-init.sh")
	original := "# user bashrc\nexport EDITOR=vim\n"
	must(t, os.WriteFile(bashrc, []byte(original), 0644))
	var out bytes.Buffer
	must(t, runShellIntegrationCommand(ctx, home, exe, []string{"on", "--yes"}, nil, &out, false))
	s1 := []string{readFileStr(bashrc), readFileStr(profile), readFileStr(initPath)}
	must(t, runShellIntegrationCommand(ctx, home, exe, []string{"on", "--yes"}, nil, &out, false))
	if !reflect.DeepEqual(s1, []string{readFileStr(bashrc), readFileStr(profile), readFileStr(initPath)}) {
		t.Fatal("second on modified generated files")
	}
	for i := 0; i < 2; i++ {
		must(t, runShellIntegrationCommand(ctx, home, exe, []string{"off"}, nil, &out, false))
		if got := readFileStr(bashrc); got != original {
			t.Fatalf("off #%d .bashrc = %q, want %q", i+1, got, original)
		}
		mustAbsent(t, profile, initPath, filepath.Join(home, ".local/share/fennec/shims"))
	}
	if rec, decided, err := launcher.ReadShellIntegration(home); err != nil || !decided || rec.Enabled {
		t.Fatalf("record = %+v decided=%v err=%v", rec, decided, err)
	}
}

func TestShellIntegrationDeclinedNo(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name            string
		tty, noTakeover bool
		stdin           string
	}{
		{"install_no_takeover", false, true, ""},
		{"install_answer_n", true, false, "n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, exe := setupShellTestEnv(t, "zsh", "", "")
			zshrc := filepath.Join(home, ".zshrc")
			must(t, os.WriteFile(zshrc, []byte("# mine\n"), 0644))
			var out bytes.Buffer
			must(t, installShellIntegrationConsent(ctx, home, exe, strings.NewReader(tc.stdin), &out, tc.tty, false, tc.noTakeover))
			if !strings.Contains(out.String(), shellIntegrationDeclinedLine) || readFileStr(zshrc) != "# mine\n" {
				t.Fatalf("out=%q zshrc=%q", out.String(), readFileStr(zshrc))
			}
			mustAbsent(t, filepath.Join(home, ".local/share/fennec/shims"))
			if rec, decided, err := launcher.ReadShellIntegration(home); err != nil || !decided || rec.Enabled || rec.Source != "install" {
				t.Fatalf("record = %+v decided=%v err=%v", rec, decided, err)
			}
			out.Reset()
			if err := installShellIntegrationConsent(ctx, home, exe, strings.NewReader("y\n"), &out, true, false, false); err != nil || out.Len() != 0 {
				t.Fatalf("asked again: out=%q err=%v", out.String(), err)
			}
		})
	}
	home, exe := setupShellTestEnv(t, "zsh", "", "")
	var out bytes.Buffer
	if err := installShellIntegrationConsent(ctx, home, exe, strings.NewReader("y\n"), &out, false, false, false); err != nil || out.Len() != 0 {
		t.Fatalf("non-terminal install: out=%q err=%v", out.String(), err)
	}
	if _, decided, err := launcher.ReadShellIntegration(home); err != nil || decided {
		t.Fatalf("unexpected record: decided=%v err=%v", decided, err)
	}
	if err := runShellIntegrationCommand(ctx, home, exe, []string{"on"}, strings.NewReader("y\n"), &out, false); err == nil {
		t.Fatal("on without --yes should refuse on non-terminal")
	}
}

func TestShellIntegrationDetectionU3(t *testing.T) {
	ctx := context.Background()
	for _, shellName := range []string{"nu", "xonsh", "elvish"} {
		home, exe := setupShellTestEnv(t, shellName, "", "")
		res, err := setShellIntegration(ctx, home, exe, true, "cli")
		must(t, err)
		shims := filepath.Join(home, ".local/share/fennec/shims")
		if res.Supported || len(res.Files) != 0 || !strings.Contains(res.Snippet, shims) || !strings.Contains(res.Snippet, "PATH") || !strings.Contains(res.Snippet, "fen <agent>") {
			t.Fatalf("%s: %+v", shellName, res)
		}
		mustAbsent(t, shims)
	}
	checkSkipped := func(t *testing.T, home, exe, rc, target, wantOrig, wantReason string) {
		t.Helper()
		res, err := setShellIntegration(ctx, home, exe, true, "cli")
		must(t, err)
		if res.Skipped[rc] != wantReason || !strings.Contains(res.Snippet, "# >>> Fennec CLI integration >>>") || readFileStr(target) != wantOrig {
			t.Fatalf("got %+v target=%q want reason=%s", res, readFileStr(target), wantReason)
		}
	}
	t.Run("read_only", func(t *testing.T) {
		home, exe := setupShellTestEnv(t, "zsh", "", "")
		rc := filepath.Join(home, ".zshrc")
		must(t, os.WriteFile(rc, []byte("# locked\n"), 0644))
		must(t, os.Chmod(rc, 0444))
		t.Cleanup(func() { _ = os.Chmod(rc, 0644) })
		checkSkipped(t, home, exe, rc, rc, "# locked\n", "read_only")
	})
	t.Run("chezmoi", func(t *testing.T) {
		home, exe := setupShellTestEnv(t, "zsh", "", "")
		rc := filepath.Join(home, ".zshrc")
		must(t, os.WriteFile(rc, []byte("# chezmoi\n"), 0644))
		must(t, os.MkdirAll(filepath.Join(home, ".local/share/chezmoi"), 0700))
		must(t, os.WriteFile(filepath.Join(home, ".local/share/chezmoi/private_dot_zshrc.tmpl"), []byte("# src\n"), 0600))
		checkSkipped(t, home, exe, rc, rc, "# chezmoi\n", "managed_by_chezmoi")
	})
	t.Run("nix_symlink", func(t *testing.T) {
		home, exe := setupShellTestEnv(t, "zsh", "", "")
		nixDir := filepath.Join(t.TempDir(), "nix", "store")
		must(t, os.MkdirAll(nixDir, 0755))
		target, rc := filepath.Join(nixDir, "abc123-zshrc"), filepath.Join(home, ".zshrc")
		must(t, os.WriteFile(target, []byte("# nix\n"), 0644))
		must(t, os.Symlink(target, rc))
		checkSkipped(t, home, exe, rc, target, "# nix\n", "managed_by_nix")
	})
}

func TestTakeoverSetLeavesShellIntegrationUnchanged(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	home, exe := setupShellTestEnv(t, "zsh", "", "")
	_, err := setShellIntegration(ctx, home, exe, true, "cli")
	must(t, err)
	zshrc, initPath, shimsDir := filepath.Join(home, ".zshrc"), filepath.Join(home, ".local/share/fennec/shell-init.sh"), filepath.Join(home, ".local/share/fennec/shims")
	snap := func() map[string]string {
		entries, err := os.ReadDir(shimsDir)
		must(t, err)
		m := map[string]string{".zshrc": readFileStr(zshrc), "shell-init.sh": readFileStr(initPath)}
		for _, e := range entries {
			m["shims/"+e.Name()] = readFileStr(filepath.Join(shimsDir, e.Name()))
		}
		return m
	}
	before := snap()
	manager := account.New(ctx, serviceCredentials{}, "")
	must(t, manager.Restore(ctx))
	lifecycle, _, epoch, _ := manager.Session()
	s := newDaemonServices(home, manager)
	s.ctx, s.epoch, s.brokerReady, s.brokerRunning = lifecycle, epoch, true, true
	s.config = brokerConfiguration{RuntimeID: "owned"}
	s.selected, s.ready = map[string]bool{}, map[string]bool{"claude": true, "codex": true}
	for _, payload := range []string{`{"agent":"claude","enabled":true}`, `{"agent":"codex","enabled":true}`, `{"agent":"claude","enabled":false}`, `{"agent":"codex","enabled":false}`} {
		_, err := s.setTakeover(ctx, json.RawMessage(payload))
		must(t, err)
		if !reflect.DeepEqual(snap(), before) {
			t.Fatalf("shell integration changed after %s", payload)
		}
	}
}

func TestShellIntegrationMixedAgents(t *testing.T) {
	ctx := context.Background()
	home, exe := setupShellTestEnv(t, "zsh", "", "")
	must(t, launcher.PublishEnabled(filepath.Join(home, ".config/fennec/takeover.json"), []string{"claude", "codex"}))
	_, err := setShellIntegration(ctx, home, exe, true, "cli")
	must(t, err)
	for _, bin := range []string{"claude", "codex", "cursor-agent", "fen"} {
		_, err := os.Stat(filepath.Join(home, ".local/share/fennec/shims", bin))
		must(t, err)
	}
	init := readFileStr(filepath.Join(home, ".local/share/fennec/shell-init.sh"))
	for _, fn := range []string{"function claude {", "function codex {", "function cursor-agent {", "function agent {"} {
		if !strings.Contains(init, fn) {
			t.Fatalf("shell-init.sh missing %q", fn)
		}
	}
	if enabled, err := launcher.EnabledAgents(filepath.Join(home, ".config/fennec/takeover.json")); err != nil || !enabled["claude"] || !enabled["codex"] || enabled["cursor"] {
		t.Fatalf("takeover.json = %v err=%v", enabled, err)
	}
}

func TestShellIntegrationMigrationAndNoticeAck(t *testing.T) {
	ctx := context.Background()
	home, exe := setupShellTestEnv(t, "zsh", "", "")
	takeoverPath := filepath.Join(home, ".config/fennec/takeover.json")
	must(t, launcher.PublishEnabled(takeoverPath, []string{"claude"}))
	takeoverBefore := readFileStr(takeoverPath)
	launcher.InstallShellTargets(launcher.ShellTargets{Home: home, Shell: "/bin/zsh", Dispatcher: exe, Agents: map[string]bool{"claude": true}})
	if migrated, err := launcher.MigrateShellIntegration(home); err != nil || !migrated {
		t.Fatalf("migrate = %v, %v", migrated, err)
	}
	rec, decided, err := launcher.ReadShellIntegration(home)
	if err != nil || !decided || !rec.Enabled || rec.Source != "migrated" || !rec.NoticePending || !reflect.DeepEqual(rec.Agents, launcher.AllSupportedAgents()) || readFileStr(takeoverPath) != takeoverBefore {
		t.Fatalf("migrated = %+v decided=%v err=%v", rec, decided, err)
	}
	recBefore := readFileStr(launcher.ShellIntegrationPath(home))
	if migrated, err := launcher.MigrateShellIntegration(home); err != nil || migrated || readFileStr(launcher.ShellIntegrationPath(home)) != recBefore {
		t.Fatalf("second migrate = %v, %v", migrated, err)
	}
	if res, err := getShellIntegration(ctx, home); err != nil || res.Notice != "migrated" {
		t.Fatalf("notice before ack = %+v err=%v", res, err)
	}
	_, err = (&daemonServices{home: home}).terminalCoverageHandlers()["shell_integration.notice_ack"](ctx, json.RawMessage(`{}`))
	must(t, err)
	if res, err := getShellIntegration(ctx, home); err != nil || res.Notice != "" {
		t.Fatalf("notice after ack = %+v err=%v", res, err)
	}
	fresh, _ := setupShellTestEnv(t, "zsh", "", "")
	if migrated, err := launcher.MigrateShellIntegration(fresh); err != nil || migrated {
		t.Fatalf("no-legacy migrate = %v, %v", migrated, err)
	}
	if _, decided, err := launcher.ReadShellIntegration(fresh); err != nil || decided {
		t.Fatalf("unexpected record: decided=%v err=%v", decided, err)
	}
}

func TestShellIntegrationControlContract(t *testing.T) {
	ctx := context.Background()
	home, _ := setupShellTestEnv(t, "zsh", "", "")
	handlers := (&daemonServices{home: home}).terminalCoverageHandlers()
	wantKeys := []string{"decided", "enabled", "files", "notice", "reopen_hint", "shell", "skipped", "snippet", "supported"}
	decode := func(t *testing.T, v any) map[string]any {
		t.Helper()
		raw, err := json.Marshal(v)
		must(t, err)
		var obj map[string]any
		must(t, json.Unmarshal(raw, &obj))
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if !reflect.DeepEqual(keys, wantKeys) {
			t.Fatalf("keys = %v, want %v", keys, wantKeys)
		}
		return obj
	}
	got, err := handlers["shell_integration.get"](ctx, json.RawMessage(`{}`))
	must(t, err)
	if obj := decode(t, got); obj["decided"] != false || obj["enabled"] != false || obj["shell"] != "zsh" || obj["supported"] != true || obj["reopen_hint"] != "" || obj["notice"] != "" {
		t.Fatalf("get = %v", obj)
	}
	setOn, err := handlers["shell_integration.set"](ctx, json.RawMessage(`{"enabled":true,"source":"app"}`))
	must(t, err)
	if obj := decode(t, setOn); obj["decided"] != true || obj["enabled"] != true || obj["reopen_hint"] == "" {
		t.Fatalf("set on = %v", obj)
	}
	if info, err := os.Stat(launcher.ShellIntegrationPath(home)); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("record mode = %v err=%v", info.Mode(), err)
	}
	if rec, decided, err := launcher.ReadShellIntegration(home); err != nil || !decided || rec.Version != 1 || rec.Source != "app" {
		t.Fatalf("record = %+v decided=%v err=%v", rec, decided, err)
	} else if _, err := time.Parse(time.RFC3339, rec.DecidedAt); err != nil {
		t.Fatalf("decided_at = %q: %v", rec.DecidedAt, err)
	}
	setOff, err := handlers["shell_integration.set"](ctx, json.RawMessage(`{"enabled":false,"source":"app"}`))
	must(t, err)
	if obj := decode(t, setOff); obj["decided"] != true || obj["enabled"] != false || obj["reopen_hint"] != "" {
		t.Fatalf("set off = %v", obj)
	}
	if _, err := handlers["shell_integration.set"](ctx, json.RawMessage(`{"enabled":true,"source":"invalid"}`)); err == nil {
		t.Fatal("invalid source accepted")
	}
	ack, err := handlers["shell_integration.notice_ack"](ctx, json.RawMessage(`{}`))
	must(t, err)
	if raw, _ := json.Marshal(ack); string(raw) != "{}" {
		t.Fatalf("notice_ack = %s", raw)
	}
}
