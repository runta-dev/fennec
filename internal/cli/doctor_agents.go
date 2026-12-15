package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/agent"
	"fennec/internal/agentcmd"
	"fennec/internal/launcher"
	"fennec/internal/setup"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

// agentResolution is how one shell resolves one agent command.
type agentResolution struct {
	Command        string `json:"command"`
	Kind           string `json:"kind"`
	Path           string `json:"path,omitempty"`
	Ours           bool   `json:"ours"`
	NonInteractive string `json:"non_interactive,omitempty"`
	Coverage       string `json:"coverage"`
}

func runShellClean(ctx context.Context, shell string, args ...string) []byte {
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, launcher.RelayEnv+"=") && !strings.HasPrefix(v, launcher.DispatchedEnv+"=") {
			env = append(env, v)
		}
	}
	step, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(step, shell, args...)
	cmd.Env, cmd.Stdin = env, nil
	out, _ := cmd.Output()
	return out
}

// resolveInShell asks the user's login shell, interactively, how it resolves
// name, outside any Fennec relay or dispatch marker.
func resolveInShell(ctx context.Context, shell, name string) agentResolution {
	r := agentResolution{Command: name}
	var script string
	switch filepath.Base(shell) {
	case "zsh":
		script = `w=$(whence -w ` + name + `); echo "kind:${w##*: }"; echo "path:$(whence -p ` + name + `)"; functions ` + name + ` 2>/dev/null | grep -q dispatch-stable && echo ours:1`
	case "bash":
		script = `echo "kind:$(type -t ` + name + `)"; echo "path:$(type -P ` + name + `)"; declare -f ` + name + ` | grep -q dispatch-stable && echo ours:1`
	case "fish":
		script = `echo kind:(type -t ` + name + ` 2>/dev/null); echo path:(command -v ` + name + `); functions ` + name + ` 2>/dev/null | string match -q '*dispatch-stable*'; and echo ours:1`
	default:
		r.Coverage = "unsupported_shell"
		return r
	}
	for sc := bufio.NewScanner(bytes.NewReader(runShellClean(ctx, shell, "-i", "-l", "-c", script))); sc.Scan(); {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "kind:"); ok {
			r.Kind = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(line, "path:"); ok {
			r.Path = strings.TrimSpace(v)
		} else if line == "ours:1" {
			r.Ours = true
		}
	}
	r.NonInteractive = strings.TrimSpace(string(runShellClean(ctx, shell, "-c", "command -v "+name)))
	home, _ := os.UserHomeDir()
	return classifyResolution(home, r)
}

func hasEntryHeader(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var buf [128]byte
	n, err := f.Read(buf[:])
	return (err == nil || err == io.EOF) && bytes.Contains(buf[:n], []byte("# Fennec managed entry v1"))
}

func classifyResolution(home string, r agentResolution) agentResolution {
	shims := filepath.Join(home, ".local/share/fennec/shims")
	switch {
	case r.Kind == "alias":
		r.Coverage = "shadowed_by_alias"
	case r.Kind == "function" && r.Ours:
		r.Coverage = "covered_by_function"
	case r.Kind == "function":
		r.Coverage = "shadowed_by_function"
	case r.Path == "":
		r.Coverage = "not_installed"
	case filepath.Dir(r.Path) == shims:
		r.Coverage = "covered_by_shim"
	case hasEntryHeader(r.Path):
		r.Coverage = "legacy_entry_wrapper"
	default:
		r.Coverage = "not_covered"
	}
	return r
}

type doctorCheck struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	Detail  any    `json:"detail,omitempty"`
}

type agentStatusItem struct {
	Agent       string `json:"agent"`
	Command     string `json:"command"`
	RunLocation string `json:"run_location"`
	Consented   bool   `json:"shell_integration_consented"`
	HasFunction bool   `json:"has_function"`
	HasShim     bool   `json:"has_shim"`
	Coverage    string `json:"coverage"`
	Status      string `json:"status"`
	Message     string `json:"message,omitempty"`
}

type doctorFixReport struct {
	RestoredEntries []string `json:"restored_entries,omitempty"`
	Reconciled      bool     `json:"reconciled,omitempty"`
	UnsetCodexEnv   bool     `json:"unset_codex_env,omitempty"`
	Errors          []string `json:"errors,omitempty"`
}

type doctorDeps struct {
	home, goos, executable, shell, zdot, xdg string
	shellPATH                                func(context.Context, string) string
	resolve                                  func(context.Context, string, string) agentResolution
	launchctl                                func(context.Context, ...string) (string, error)
	managedEntries                           func(string) []string
	reconcile                                func(context.Context, string, string) terminalIntegrationReport
	rootOwned                                func(string) bool
}

// shellIntegrationConsented reports whether shell integration is consented.
// U2 will swap this helper to read the explicit consent record.
func shellIntegrationConsented(home string) bool {
	if record, decided, err := launcher.ReadShellIntegration(home); err == nil && decided {
		return record.Enabled
	}
	// Not decided yet: Fennec's block or shims on disk count as consent, as
	// the daemon's one-time migration records it.
	if len(launcher.RecordedShellFiles(home)) > 0 {
		return true
	}
	entries, err := os.ReadDir(filepath.Join(home, ".local/share/fennec/shims"))
	return err == nil && len(entries) > 0
}

func readLoginShellPATH(ctx context.Context, shell string) string {
	script := map[string]string{"zsh": `printf 'fennec_path:%s\n' "$PATH"`, "bash": `printf 'fennec_path:%s\n' "$PATH"`, "fish": `echo fennec_path:(string join : $PATH)`}[filepath.Base(shell)]
	if script == "" {
		return ""
	}
	for sc := bufio.NewScanner(bytes.NewReader(runShellClean(ctx, shell, "-i", "-l", "-c", script))); sc.Scan(); {
		if v, ok := strings.CutPrefix(sc.Text(), "fennec_path:"); ok {
			return v
		}
	}
	return ""
}

const shellIntegrationOffMsg = "shell integration is off; use fen <agent>, or turn it on with fen shell-integration on"

func checkPathOrder(home, pathEnv string, consented bool) doctorCheck {
	if !consented {
		return doctorCheck{Status: "off", Message: shellIntegrationOffMsg}
	}
	shims, parts := filepath.Clean(filepath.Join(home, ".local/share/fennec/shims")), filepath.SplitList(pathEnv)
	idx := slices.IndexFunc(parts, func(p string) bool { return p != "" && filepath.Clean(p) == shims })
	if idx < 0 {
		return doctorCheck{Status: "mismatch", Message: shims + " is not in login shell PATH; run fen doctor agents --fix or add it to your rc file", Detail: map[string]any{"shims_index": -1}}
	}
	vm := map[string]bool{filepath.Clean(filepath.Join(home, ".local/share/mise/shims")): true, filepath.Clean(filepath.Join(home, ".asdf/shims")): true, filepath.Clean(filepath.Join(home, ".volta/bin")): true}
	nvmPat, seen, before := filepath.Clean(filepath.Join(home, ".nvm/versions/node/*/bin")), map[string]bool{}, []string{}
	for _, p := range parts[:idx] {
		if d := filepath.Clean(p); p != "" && !seen[d] {
			if match, _ := filepath.Match(nvmPat, d); vm[d] || match {
				seen[d], before = true, append(before, d)
			}
		}
	}
	detail := map[string]any{"shims_index": idx}
	if len(before) > 0 {
		detail["before_shims"] = before
		return doctorCheck{Status: "mismatch", Message: strings.Join(before, ", ") + " precedes " + shims + " in PATH; place Fennec's block after version-manager init", Detail: detail}
	}
	return doctorCheck{Status: "ok", Detail: detail}
}

func shellTargetPaths(home, shell, zdot, xdg string) []string {
	switch filepath.Base(shell) {
	case "zsh":
		if filepath.IsAbs(zdot) {
			return []string{filepath.Join(zdot, ".zshrc")}
		}
		return []string{filepath.Join(home, ".zshrc")}
	case "bash":
		profile := filepath.Join(home, ".bash_profile")
		for _, c := range []string{".bash_profile", ".bash_login", ".profile"} {
			if _, err := os.Stat(filepath.Join(home, c)); err == nil {
				profile = filepath.Join(home, c)
				break
			}
		}
		return []string{filepath.Join(home, ".bashrc"), profile}
	case "fish":
		if filepath.IsAbs(xdg) {
			return []string{filepath.Join(xdg, "fish/conf.d/fennec.fish")}
		}
		return []string{filepath.Join(home, ".config/fish/conf.d/fennec.fish")}
	}
	return nil
}

func hasRCBlock(path, shellName string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	if shellName == "fish" {
		return bytes.HasPrefix(data, []byte("# Fennec CLI integration\n"))
	}
	a, b := bytes.Index(data, []byte("# >>> Fennec CLI integration >>>")), bytes.Index(data, []byte("# <<< Fennec CLI integration <<<"))
	return a >= 0 && b > a
}

func checkRCBlock(home, shell, zdot, xdg string, recorded []string, consented bool) doctorCheck {
	if !consented {
		return doctorCheck{Status: "off", Message: shellIntegrationOffMsg}
	}
	name, targets := filepath.Base(shell), shellTargetPaths(home, shell, zdot, xdg)
	if len(targets) == 0 {
		return doctorCheck{Status: "not_applicable", Message: "unsupported login shell " + name}
	}
	files, missing := map[string]bool{}, []string{}
	for _, t := range targets {
		if files[t] = hasRCBlock(t, name); !files[t] {
			missing = append(missing, t)
		}
	}
	detail := map[string]any{"files": files}
	if name == "zsh" {
		detail["active_file"] = targets[0]
	}
	if len(missing) == 0 {
		return doctorCheck{Status: "ok", Detail: detail}
	}
	if name == "zsh" {
		for _, c := range append([]string{filepath.Join(home, ".zshrc")}, recorded...) {
			if filepath.Clean(c) != filepath.Clean(targets[0]) && hasRCBlock(c, "zsh") {
				detail["block_in_other_rc"] = c
				return doctorCheck{Status: "mismatch", Message: fmt.Sprintf("Fennec block is in %s, but zsh reads %s (ZDOTDIR=%s); run fen doctor agents --fix", c, targets[0], zdot), Detail: detail}
			}
		}
	}
	return doctorCheck{Status: "mismatch", Message: "Fennec block missing from " + strings.Join(missing, ", ") + "; run fen doctor agents --fix (if consented) or add it manually", Detail: detail}
}

func rcTargetReason(home, shellName, target string, rootOwned func(string) bool) string {
	if link, err := os.Readlink(target); err == nil && strings.HasPrefix(link, "/nix/store/") {
		return "managed_by_nix"
	}
	reason := launcher.ShellFileUnwritable(target)
	if reason == "managed_by_nix" {
		return reason
	}
	if rel, err := filepath.Rel(home, target); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		parts := strings.Split(rel, string(filepath.Separator))
		for i, p := range parts {
			if strings.HasPrefix(p, ".") {
				parts[i] = "dot_" + p[1:]
			}
		}
		base := filepath.Join(append([]string{home, ".local/share/chezmoi"}, parts...)...)
		if entries, err := os.ReadDir(filepath.Dir(base)); err == nil && slices.ContainsFunc(entries, func(e os.DirEntry) bool {
			n := strings.TrimSuffix(e.Name(), ".tmpl")
			return n == filepath.Base(base) || strings.HasSuffix(n, "_"+filepath.Base(base))
		}) {
			return "managed_by_chezmoi"
		}
	}
	if rootOwned != nil {
		if rootOwned(target) {
			return "owned_by_root"
		}
	} else if os.Getuid() != 0 {
		if info, err := os.Stat(target); err == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid == 0 {
				return "owned_by_root"
			}
		}
	}
	if shellName == "fish" && reason == "directory_read_only" {
		if _, err := os.Stat(filepath.Dir(target)); os.IsNotExist(err) && syscall.Access(home, 2) == nil {
			reason = ""
		}
	}
	if reason == "" {
		if info, err := os.Stat(target); err == nil && info.Mode().IsRegular() && info.Mode()&0200 == 0 {
			return "read_only"
		}
	}
	return reason
}

func checkShellSupport(home, shell, zdot, xdg string, rootOwned func(string) bool) doctorCheck {
	name, targets := filepath.Base(shell), shellTargetPaths(home, shell, zdot, xdg)
	if len(targets) == 0 {
		return doctorCheck{Status: "mismatch", Message: fmt.Sprintf("shell %s is unsupported; add %s to PATH manually or use fen <agent>", name, filepath.Join(home, ".local/share/fennec/shims")), Detail: map[string]any{"shell": name, "supported": false}}
	}
	access, problems := map[string]string{}, []string{}
	for _, t := range targets {
		if reason := rcTargetReason(home, name, t, rootOwned); reason == "" {
			access[t] = "writable"
		} else {
			access[t], problems = reason, append(problems, t+" ("+reason+")")
		}
	}
	detail := map[string]any{"shell": name, "supported": true, "targets": access}
	if len(problems) > 0 {
		return doctorCheck{Status: "mismatch", Message: "cannot edit " + strings.Join(problems, ", ") + "; add the Fennec snippet manually or use fen <agent>", Detail: detail}
	}
	return doctorCheck{Status: "ok", Detail: detail}
}

func checkAgentStatuses(home string, names []string, results []agentResolution, enabled map[string]bool, consented bool) (doctorCheck, []agentStatusItem) {
	items, bad := make([]agentStatusItem, 0, len(names)), []string{}
	for i, id := range names {
		r, loc := results[i], "This Mac"
		if enabled[id] {
			loc = "Cloud"
		}
		shimData, shimErr := os.ReadFile(filepath.Join(home, ".local/share/fennec/shims", r.Command))
		hasShim := r.Coverage == "covered_by_shim" || (shimErr == nil && bytes.HasPrefix(shimData, []byte("#!/bin/sh\n# Fennec managed launcher v1\n")))
		covered := r.Coverage == "covered_by_function" || r.Coverage == "covered_by_shim"
		item := agentStatusItem{Agent: id, Command: r.Command, RunLocation: loc, Consented: consented, HasFunction: r.Kind == "function" && r.Ours, HasShim: hasShim, Coverage: r.Coverage, Status: "ok"}
		switch {
		case r.Coverage == "legacy_entry_wrapper":
			item.Status, item.Message = "mismatch", fmt.Sprintf("%s uses a legacy entry wrapper (%s); run fen doctor agents --fix", r.Command, r.Path)
		case consented && !covered && (enabled[id] || r.Coverage != "not_installed"):
			item.Status, item.Message = "mismatch", fmt.Sprintf("shell integration is consented, but %s is not covered (%s); open a new terminal or run fen doctor agents --fix", r.Command, r.Coverage)
		case !consented && enabled[id] && !covered:
			resolved := r.Path
			if resolved == "" {
				resolved = r.Coverage
			}
			item.Status, item.Message = "mismatch", fmt.Sprintf("%s is set to Cloud, but shell integration is not active so it resolves locally (%s); run fen %s or enable shell integration", r.Command, resolved, r.Command)
		}
		if item.Status != "ok" {
			bad = append(bad, r.Command)
		}
		items = append(items, item)
	}
	detail := map[string]any{"shell_integration_consented": consented, "agents": items}
	if len(bad) > 0 {
		return doctorCheck{Status: "mismatch", Message: "coverage mismatch for " + strings.Join(bad, ", "), Detail: detail}, items
	}
	return doctorCheck{Status: "ok", Detail: detail}, items
}

func checkLegacyEntries(home, pathEnv string, results []agentResolution, managed []string) (doctorCheck, []string, map[string]string) {
	shims, found := filepath.Clean(filepath.Join(home, ".local/share/fennec/shims")), map[string]bool{}
	for _, p := range managed {
		if p != "" {
			found[filepath.Clean(p)] = true
		}
	}
	for _, r := range results {
		if r.Coverage == "legacy_entry_wrapper" && r.Path != "" {
			found[filepath.Clean(r.Path)] = true
		}
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if filepath.IsAbs(dir) && filepath.Clean(dir) != shims {
			for id := range launcher.Supported {
				if p := filepath.Join(dir, agentcmd.BinaryName(id)); hasEntryHeader(p) {
					found[filepath.Clean(p)] = true
				}
			}
			if p := filepath.Join(dir, agentcmd.CursorAlias); hasEntryHeader(p) {
				found[filepath.Clean(p)] = true
			}
		}
	}
	entries := slices.Sorted(maps.Keys(found))
	var diag struct {
		Failed map[string]string `json:"failed"`
	}
	if data, err := os.ReadFile(filepath.Join(home, ".config/fennec/diagnostics/legacy-entries.json")); err == nil {
		_ = json.Unmarshal(data, &diag)
	}
	if len(entries) == 0 && len(diag.Failed) == 0 {
		return doctorCheck{Status: "ok"}, nil, nil
	}
	summary := append([]string(nil), entries...)
	for _, p := range slices.Sorted(maps.Keys(diag.Failed)) {
		if !found[p] {
			summary = append(summary, p)
		}
	}
	return doctorCheck{Status: "legacy_entry_wrapper", Message: "legacy entry wrapper(s) found (" + strings.Join(summary, ", ") + "); run fen doctor agents --fix", Detail: map[string]any{"entries": entries, "failed": diag.Failed}}, entries, diag.Failed
}

func checkCodexDesktopEnv(ctx context.Context, home, goos string, launchctl func(context.Context, ...string) (string, error)) doctorCheck {
	if goos != "darwin" {
		return doctorCheck{Status: "not_applicable", Message: "not applicable"}
	}
	out, _ := launchctl(ctx, "getenv", chatgptEnvironment)
	set, bridge := strings.TrimSpace(out) != "", false
	matches, _ := filepath.Glob(filepath.Join(home, ".config/fennec/users/*/chatgpt.json"))
	for _, m := range matches {
		var pref struct {
			Enabled bool `json:"enabled"`
		}
		if data, err := os.ReadFile(m); err == nil && json.Unmarshal(data, &pref) == nil && pref.Enabled {
			bridge = true
		}
	}
	detail := map[string]any{"set": set, "bridge_enabled": bridge}
	if set && !bridge {
		return doctorCheck{Status: "mismatch", Message: "CODEX_APP_SERVER_WS_URL is set while Codex Desktop bridge is not enabled; run fen doctor agents --fix to unset it", Detail: detail}
	}
	return doctorCheck{Status: "ok", Detail: detail}
}

func applyDoctorFixes(ctx context.Context, deps doctorDeps, enabled map[string]bool, consented bool, items []agentStatusItem, legacyEntries []string, legacyFailed map[string]string, codexChk doctorCheck) doctorFixReport {
	fix, needReconcile := doctorFixReport{}, false
	if consented {
		name := filepath.Base(deps.shell)
		for _, t := range shellTargetPaths(deps.home, deps.shell, deps.zdot, deps.xdg) {
			needReconcile = needReconcile || (!hasRCBlock(t, name) && rcTargetReason(deps.home, name, t, deps.rootOwned) == "")
		}
		for _, item := range items {
			needReconcile = needReconcile || (enabled[item.Agent] && !item.HasShim)
		}
	}
	if needReconcile {
		deps.reconcile(ctx, deps.home, deps.executable)
		fix.Reconciled = true
	}
	restoreSet, failedChanged := map[string]bool{}, false
	for _, p := range append(legacyEntries, deps.managedEntries(deps.home)...) {
		restoreSet[filepath.Clean(p)] = true
	}
	for p := range legacyFailed {
		restoreSet[p] = true
	}
	for _, p := range slices.Sorted(maps.Keys(restoreSet)) {
		if _, err := os.Lstat(p + ".fennec-original.json"); err != nil && legacyFailed[p] == "" {
			continue
		}
		if err := launcher.UninstallEntry(p); err != nil {
			fix.Errors = append(fix.Errors, p+": "+err.Error())
			continue
		}
		fix.RestoredEntries = append(fix.RestoredEntries, p)
		if legacyFailed[p] != "" {
			delete(legacyFailed, p)
			failedChanged = true
		}
	}
	if failedChanged {
		diag := filepath.Join(deps.home, ".config/fennec/diagnostics/legacy-entries.json")
		if len(legacyFailed) == 0 {
			_ = os.Remove(diag)
		} else if data, err := json.Marshal(map[string]any{"failed": legacyFailed}); err == nil {
			_ = os.WriteFile(diag, data, 0600)
		}
	}
	if codexChk.Status == "mismatch" {
		if _, err := deps.launchctl(ctx, "unsetenv", chatgptEnvironment); err != nil {
			fix.Errors = append(fix.Errors, chatgptEnvironment+": "+err.Error())
		} else {
			fix.UnsetCodexEnv = true
		}
	}
	return fix
}

// fenDoctorAgents prints how this Mac's terminals reach each agent, without
// secrets, so a coverage problem needs one command to diagnose.
func fenDoctorAgents(arguments []string, output io.Writer) error {
	var asJSON, fix bool
	for _, arg := range arguments {
		if arg == "--json" {
			asJSON = true
		} else if arg == "--fix" {
			fix = true
		} else {
			return fmt.Errorf("unknown flag: %s", arg)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	zdot, xdg := setup.LocalShellDirectories(ctx)
	executable, _ := os.Executable()
	return runDoctorAgents(ctx, doctorDeps{
		home:           home,
		goos:           runtime.GOOS,
		executable:     executable,
		shell:          loginShell(ctx),
		zdot:           zdot,
		xdg:            xdg,
		shellPATH:      readLoginShellPATH,
		resolve:        resolveInShell,
		managedEntries: agent.ManagedEntryPaths,
		reconcile:      reconcileTerminalIntegration,
		launchctl: func(ctx context.Context, args ...string) (string, error) {
			step, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			out, err := exec.CommandContext(step, "/bin/launchctl", args...).Output()
			return string(out), err
		},
	}, fix, asJSON, output)
}

func runDoctorAgents(ctx context.Context, deps doctorDeps, fix, asJSON bool, output io.Writer) error {
	home, shell, zdot, xdg := deps.home, deps.shell, deps.zdot, deps.xdg
	names := slices.Sorted(maps.Keys(launcher.Supported))
	var (
		enabled                                       map[string]bool
		report                                        json.RawMessage
		results                                       []agentResolution
		pathChk, rcChk, supChk, agChk, legChk, cdxChk doctorCheck
		agentItems                                    []agentStatusItem
		legacyEntries                                 []string
		legacyFailed                                  map[string]string
		consented                                     bool
	)
	eval := func() {
		enabled, _ = launcher.EnabledAgents(filepath.Join(home, ".config/fennec/takeover.json"))
		report, results = nil, make([]agentResolution, 0, len(names))
		if data, err := os.ReadFile(terminalIntegrationPath(home)); err == nil {
			report = data
		}
		for _, id := range names {
			results = append(results, deps.resolve(ctx, shell, agentcmd.BinaryName(id)))
		}
		pathEnv := deps.shellPATH(ctx, shell)
		consented = shellIntegrationConsented(home)
		pathChk, rcChk, supChk = checkPathOrder(home, pathEnv, consented), checkRCBlock(home, shell, zdot, xdg, launcher.RecordedShellFiles(home), consented), checkShellSupport(home, shell, zdot, xdg, deps.rootOwned)
		agChk, agentItems = checkAgentStatuses(home, names, results, enabled, consented)
		legChk, legacyEntries, legacyFailed = checkLegacyEntries(home, pathEnv, results, deps.managedEntries(home))
		cdxChk = checkCodexDesktopEnv(ctx, home, deps.goos, deps.launchctl)
	}
	eval()
	var fixReport *doctorFixReport
	if fix {
		applied := applyDoctorFixes(ctx, deps, enabled, consented, agentItems, legacyEntries, legacyFailed, cdxChk)
		fixReport = &applied
		eval()
	}
	if asJSON {
		payload := map[string]any{
			"login_shell": shell, "zdotdir": zdot, "xdg_config_home": xdg,
			"application": launcher.RegisteredExecutable(home), "application_present": launcher.ApplicationPresent(home),
			"stable_dispatcher": launcher.StableExecutable(home), "selected": enabled,
			"last_reconcile": report, "agents": results,
			"path_order": pathChk, "rc_block": rcChk, "shell_support": supChk,
			"agent_status": agChk, "legacy_entries": legChk, "codex_desktop_env": cdxChk,
		}
		if fixReport != nil {
			payload["fix"] = fixReport
		}
		return json.NewEncoder(output).Encode(payload)
	}
	if fixReport != nil {
		if len(fixReport.RestoredEntries) == 0 && !fixReport.Reconciled && !fixReport.UnsetCodexEnv && len(fixReport.Errors) == 0 {
			fmt.Fprintln(output, "Fix: nothing to fix")
		} else {
			fmt.Fprintf(output, "Fix: restored=%d reconciled=%t unset_codex_env=%t errors=%d\n", len(fixReport.RestoredEntries), fixReport.Reconciled, fixReport.UnsetCodexEnv, len(fixReport.Errors))
		}
	}
	fmt.Fprintf(output, "Login shell: %s\nZDOTDIR: %s\nXDG_CONFIG_HOME: %s\n", shell, zdot, xdg)
	fmt.Fprintf(output, "Application: %s (present: %t)\n", launcher.RegisteredExecutable(home), launcher.ApplicationPresent(home))
	if _, err := os.Stat(launcher.StableExecutable(home)); err == nil {
		fmt.Fprintf(output, "Stable dispatcher: %s\n", launcher.StableExecutable(home))
	} else {
		fmt.Fprintf(output, "Stable dispatcher: missing\n")
	}
	if len(report) > 0 {
		fmt.Fprintf(output, "Last reconcile: %s\n", strings.TrimSpace(string(report)))
	} else {
		fmt.Fprintf(output, "Last reconcile: none recorded\n")
	}
	fmt.Fprintf(output, "\n%-14s %-9s %-22s %-10s %s\n", "COMMAND", "SELECTED", "COVERAGE", "KIND", "PATH / NON-INTERACTIVE")
	for i, id := range names {
		r := results[i]
		fmt.Fprintf(output, "%-14s %-9t %-22s %-10s %s | %s\n", r.Command, enabled[id], r.Coverage, r.Kind, r.Path, r.NonInteractive)
	}
	fmt.Fprintln(output, "\nChecks:")
	for _, row := range []struct {
		label string
		c     doctorCheck
	}{{"PATH order", pathChk}, {"RC block", rcChk}, {"Shell support", supChk}, {"Agent status", agChk}, {"Legacy entry wrappers", legChk}, {"Codex Desktop env", cdxChk}} {
		st := row.c.Status
		if st == "not_applicable" {
			st = "not applicable"
		} else if st != "ok" && row.c.Message != "" {
			st += " - " + row.c.Message
		}
		fmt.Fprintf(output, "  %s: %s\n", row.label, st)
		if row.label == "Agent status" {
			for _, item := range agentItems {
				msg := ""
				if item.Message != "" {
					msg = " - " + item.Message
				}
				fmt.Fprintf(output, "    %-14s %-8s consented=%-5t fn=%-5t shim=%-5t [%s]%s\n", item.Command, item.RunLocation, item.Consented, item.HasFunction, item.HasShim, item.Status, msg)
			}
		}
	}
	return nil
}
