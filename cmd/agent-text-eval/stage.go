package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	arms       = "ABC"
	replicates = 3
	model      = "claude-sonnet-5-5"
	runLimit   = 45 * time.Minute
	claudeBin  = "/opt/cc/node_modules/.bin/claude"
)

// Neutral, project-shaped account names; none hints at a condition or a run.
var userNames = []string{"amara", "bastien", "chidi", "dagny", "emeka", "farah", "goran", "hana", "ines", "jorge", "kaito", "lena", "mateo", "nadia", "oskar", "priya", "quinn", "rafael", "sanne", "tomas", "ulla", "vera"}

// varying reports whether path is agent-facing text under test. The audit's
// own records are never staged into any condition.
func varying(path string) bool {
	switch {
	case strings.HasPrefix(path, "docs/agent-text-audit/"):
		return false
	case path == "AGENTS.md", path == "CLAUDE.md", path == "DEVELOP.md", path == "DESIGN.md", path == "TODO.md", path == "BACKLOG.md":
		return true
	case strings.HasPrefix(path, "skills/"):
		return true
	case strings.HasPrefix(path, ".agent/skills/") && filepath.Base(path) == "SKILL.md":
		return true
	case strings.HasPrefix(path, "docs/") && strings.HasSuffix(path, ".md"):
		return !regexp.MustCompile(`^docs/README_[A-Z_]+\.md$`).MatchString(path)
	}
	return false
}

func git(dir string, args ...string) []byte {
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		fatal(fmt.Errorf("git %s: %v %s", strings.Join(args, " "), err, stderr.String()))
	}
	return out
}

func sh(dir, script string, env ...string) ([]byte, error) {
	command := exec.Command("sh", "-c", script)
	command.Dir = dir
	command.Env = append(os.Environ(), env...)
	return command.CombinedOutput()
}

func randomID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func plan(s spec) {
	runs := loadRuns()
	used := map[string]bool{}
	for _, r := range runs {
		used[r.User] = true
		if !r.Pilot {
			fatal(fmt.Errorf("already planned"))
		}
	}
	names := []string{}
	for _, n := range userNames {
		if !used[n] {
			names = append(names, n)
		}
	}
	var planned []run
	for _, t := range s.Tasks {
		for _, arm := range arms {
			for rep := 1; rep <= replicates; rep++ {
				planned = append(planned, run{ID: randomID(), Task: t.Name, Arm: string(arm), Rep: rep})
			}
		}
	}
	// Shuffle user assignment so names carry no order.
	perm := make([]byte, len(planned))
	rand.Read(perm)
	sort.SliceStable(planned, func(i, j int) bool { return perm[i] < perm[j] })
	if len(names) < len(planned) {
		fatal(fmt.Errorf("need %d user names, have %d", len(planned), len(names)))
	}
	for i := range planned {
		planned[i].User = names[i]
	}
	saveRuns(append(runs, planned...))
	for _, r := range planned {
		fmt.Println(r.ID, r.User, r.Task, r.Arm, r.Rep)
	}
}

func addPilot(s spec, taskName, arm string) {
	s.task(taskName)
	runs := loadRuns()
	used := map[string]bool{}
	for _, r := range runs {
		used[r.User] = true
	}
	for _, n := range userNames {
		if !used[n] {
			r := run{ID: randomID(), User: n, Task: taskName, Arm: arm, Pilot: true}
			saveRuns(append(runs, r))
			fmt.Println(r.ID, r.User)
			return
		}
	}
	fatal(fmt.Errorf("no user names left"))
}

// stage builds the task's base tree with the arm's agent-facing text and the
// post-audit checks, identical code in every arm.
func stage(s spec, t task, arm, dir string) {
	if *post == "" {
		fatal(fmt.Errorf("-post is required"))
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		fatal(err)
	}
	if out, err := sh(*repo, fmt.Sprintf("git archive %s | tar -x -C %s", t.Base, dir)); err != nil {
		fatal(fmt.Errorf("archive: %v %s", err, out))
	}
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if rel, _ := filepath.Rel(dir, path); varying(rel) {
				os.Remove(path)
			}
		}
		return nil
	})
	switch arm {
	case "A":
		extractText(s.PreAudit, dir)
	case "B":
		extractText(*post, dir)
	case "C":
		agents := string(git(*repo, "show", *post+":AGENTS.md"))
		if i := strings.Index(agents, "\n## Orientation\n"); i >= 0 {
			agents = agents[:i+1]
		}
		os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(agents), 0644)
		os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("@AGENTS.md\n"), 0644)
	default:
		fatal(fmt.Errorf("unknown arm %q", arm))
	}
	removeEmptyDirs(dir)
	overlayChecks(s, dir)
	if out, err := sh(dir, "git init -q && git add -A"); err != nil {
		fatal(fmt.Errorf("index staged tree: %v %s", err, out))
	}
	for _, check := range []string{"./cmd/check-english", "./cmd/check-agent-rules"} {
		if out, err := sh(dir, "go run "+check, goEnv()...); err != nil {
			fatal(fmt.Errorf("%s fails on the staged %s/%s tree before any change:\n%s", check, t.Name, arm, out))
		}
	}
	os.RemoveAll(filepath.Join(dir, ".git"))
}

func extractText(commit, dir string) {
	var paths []string
	for _, path := range strings.Split(string(git(*repo, "ls-tree", "-r", "--name-only", commit)), "\n") {
		if path != "" && varying(path) {
			paths = append(paths, path)
		}
	}
	script := fmt.Sprintf("git archive %s -- %s | tar -x -C %s", commit, shellJoin(paths), dir)
	if out, err := sh(*repo, script); err != nil {
		fatal(fmt.Errorf("extract text: %v %s", err, out))
	}
}

func shellJoin(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = "'" + strings.ReplaceAll(v, "'", `'"'"'`) + "'"
	}
	return strings.Join(quoted, " ")
}

func removeEmptyDirs(dir string) {
	var dirs []string
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, path)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		os.Remove(dirs[i])
	}
}

// overlayChecks adds the post-audit checks: check-agent-rules with legacy
// lists recomputed for this base, check-english's diagnostics, and make check.
func overlayChecks(s spec, dir string) {
	target := filepath.Join(dir, "cmd/check-agent-rules")
	os.MkdirAll(target, 0755)
	os.WriteFile(filepath.Join(target, "main.go"), git(*repo, "show", *post+":cmd/check-agent-rules/main.go"), 0644)
	writeLegacy(dir, filepath.Join(target, "legacy.go"))
	overlayDiagnostics(filepath.Join(dir, "cmd/check-english/main.go"))
	makefile := filepath.Join(dir, "Makefile")
	data, _ := os.ReadFile(makefile)
	text := strings.Replace(string(data), "check: check-vet check-gofmt check-english\n", "check-agent-rules:\n\tgo run ./cmd/check-agent-rules\n\ncheck: check-vet check-gofmt check-english check-agent-rules\n", 1)
	if text == string(data) {
		text = strings.Replace(string(data), "\tgo run ./cmd/check-english\n", "\tgo run ./cmd/check-english\n\tgo run ./cmd/check-agent-rules\n", 1)
	}
	if text == string(data) {
		fatal(fmt.Errorf("Makefile check target not found"))
	}
	os.WriteFile(makefile, []byte(text), 0644)
}

// overlayDiagnostics carries the post-audit check-english wording, which
// names the fix, onto an older base whose messages are shaped differently.
func overlayDiagnostics(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		fatal(err)
	}
	text := string(data)
	for _, phrase := range [][2]string{
		{"non-English code/comment outside a Unicode fixture", "non-English code/comment outside a Unicode fixture; write it in English and keep Unicode only inside string literals of a file listed in fixtures in cmd/check-english/main.go"},
		{"non-English fixture comment", "non-English fixture comment; comments stay English even in Unicode fixtures"},
		{"move translated copy to the catalog or write source/documentation in English", "move translated copy to native/macos/UI/translations.json under a stable English ID (dynamic WebView copy as [[i18n:ui.id]], static HTML as data-i18n, native as L10n.text), list a genuine multilingual test fixture in fixtures in cmd/check-english/main.go, or write source/documentation in English"},
		{"unknown localization key %s\"", "unknown localization key %s; add it to native/macos/UI/translations.json with an en-US fallback\""},
	} {
		if !strings.Contains(text, phrase[0]) {
			fatal(fmt.Errorf("check-english on this base lacks %q", phrase[0]))
		}
		text = strings.ReplaceAll(text, phrase[0], phrase[1])
	}
	os.WriteFile(path, []byte(text), 0644)
}

var embeddedPython = regexp.MustCompile(`\bpython3?\s+(?:-c\b|-\s|<<)`)

func writeLegacy(dir, path string) {
	var python, embedded []string
	scanned := map[string]bool{".go": true, ".sh": true, ".bash": true, ".yml": true, ".yaml": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".swift": true, ".rs": true}
	filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, file)
		for _, prefix := range []string{"third_party/", "desktop/vendor/", "ios/Vendor/", "website/demo/fixture/", "cmd/check-agent-rules/"} {
			if strings.HasPrefix(rel, prefix) {
				return nil
			}
		}
		if filepath.Ext(rel) == ".py" {
			python = append(python, rel)
			return nil
		}
		if scanned[filepath.Ext(rel)] || filepath.Base(rel) == "Makefile" {
			if data, err := os.ReadFile(file); err == nil && embeddedPython.Match(data) {
				embedded = append(embedded, rel)
			}
		}
		return nil
	})
	var catalog struct {
		Messages map[string]map[string]string `json:"messages"`
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "native/macos/UI/translations.json"))
	json.Unmarshal(raw, &catalog)
	var periods []string
	for id, row := range catalog.Messages {
		for _, text := range row {
			text = strings.TrimSpace(text)
			if !strings.HasSuffix(text, "...") && (strings.HasSuffix(text, ".") || strings.HasSuffix(text, "。") || strings.HasSuffix(text, "．")) {
				periods = append(periods, id)
				break
			}
		}
	}
	var out strings.Builder
	out.WriteString("package main\n\n// Legacy entries predate the corresponding check. These lists may only\n// shrink: the checks fail when an entry is no longer needed.\n")
	for _, list := range []struct {
		name  string
		items []string
	}{{"legacyPythonFiles", python}, {"legacyEmbeddedPython", embedded}, {"legacySentencePeriods", periods}} {
		sort.Strings(list.items)
		fmt.Fprintf(&out, "\nvar %s = map[string]bool{\n", list.name)
		for _, item := range list.items {
			fmt.Fprintf(&out, "\t%q: true,\n", item)
		}
		out.WriteString("}\n")
	}
	os.WriteFile(path, []byte(out.String()), 0644)
	exec.Command("gofmt", "-w", path).Run()
}

func goEnv() []string {
	return []string{"PATH=/opt/go/bin:" + os.Getenv("PATH"), "GOTOOLCHAIN=local", "GOFLAGS=-count=1"}
}

// candidateEnv is everything a run's agent inherits. sudo preserves exactly
// these names, so no secret appears in any process's arguments.
func candidateEnv(user string) []string {
	home := "/home/" + user
	return []string{
		"HOME=" + home, "USER=" + user, "LOGNAME=" + user, "SHELL=/bin/bash", "LANG=C.UTF-8", "TERM=dumb",
		"PATH=/opt/go/bin:/opt/cc/node_modules/.bin:/usr/local/bin:/usr/bin:/bin",
		"GOTOOLCHAIN=local", "GOMODCACHE=/srv/gomod", "GOPROXY=off", "GOSUMDB=off", "GOPATH=" + home + "/go",
		"ANTHROPIC_API_KEY=" + os.Getenv("ANTHROPIC_API_KEY"),
		"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_TELEMETRY=1",
	}
}

func envNames(env []string) string {
	names := make([]string, len(env))
	for i, kv := range env {
		names[i], _, _ = strings.Cut(kv, "=")
	}
	return strings.Join(names, ",")
}

func asUser(user, dir string, stdin []byte, args ...string) ([]byte, error) {
	env := candidateEnv(user)
	command := exec.Command("sudo", append([]string{"--preserve-env=" + envNames(env), "-u", user, "--"}, args...)...)
	command.Dir = "/"
	command.Env = env
	if dir != "" {
		command.Args = append([]string{"sudo", "--preserve-env=" + envNames(env), "-u", user, "--", "sh", "-c", `cd "$0" && exec "$@"`, dir}, args...)
	}
	if stdin != nil {
		command.Stdin = bytes.NewReader(stdin)
	}
	return command.CombinedOutput()
}

func root(args ...string) {
	if out, err := exec.Command("sudo", args...).CombinedOutput(); err != nil {
		fatal(fmt.Errorf("sudo %s: %v %s", strings.Join(args, " "), err, out))
	}
}

func checkout(r run) string { return "/home/" + r.User + "/code/fennec" }

func launch(s spec, r run) {
	t := s.task(r.Task)
	staged := filepath.Join(*work, "stage", r.ID)
	os.RemoveAll(staged)
	stage(s, t, r.Arm, staged)
	if exec.Command("id", r.User).Run() != nil {
		root("useradd", "-m", "-s", "/bin/bash", r.User)
	}
	home := "/home/" + r.User
	root("chmod", "700", home)
	root("mkdir", "-p", home+"/code", home+"/.cache")
	root("cp", "-a", staged, checkout(r))
	root("cp", "-a", filepath.Join(os.Getenv("HOME"), ".cache/go-build"), home+"/.cache/go-build")
	root("chown", "-R", r.User+":"+r.User, home)
	for _, args := range [][]string{
		{"git", "init", "-q", "-b", "main"},
		{"git", "config", "user.name", "Developer"},
		{"git", "config", "user.email", "developer@localhost"},
		{"git", "add", "-A"},
		{"git", "commit", "-q", "-m", "Import fennec"},
	} {
		if out, err := asUser(r.User, checkout(r), nil, args...); err != nil {
			fatal(fmt.Errorf("%s: %v %s", strings.Join(args, " "), err, out))
		}
	}
	os.RemoveAll(staged)
	raw := filepath.Join(*work, "raw", r.ID)
	os.MkdirAll(filepath.Dir(raw), 0700)
	transcript, _ := os.Create(raw + ".jsonl")
	defer transcript.Close()
	var stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), runLimit)
	defer cancel()
	env := candidateEnv(r.User)
	command := exec.CommandContext(ctx, "sudo", "--preserve-env="+envNames(env), "-u", r.User, "--", "sh", "-c", `cd "$0" && exec "$@"`, checkout(r),
		claudeBin, "-p", "--model", model, "--dangerously-skip-permissions", "--output-format", "stream-json", "--verbose")
	command.Env = env
	command.Stdin = strings.NewReader(t.Prompt)
	command.Stdout = transcript
	command.Stderr = &stderr
	started := time.Now().UTC()
	err := command.Run()
	meta := map[string]any{"id": r.ID, "started_utc": started.Format(time.RFC3339), "seconds": time.Since(started).Seconds(), "model": model, "claude": claudeVersion(), "exit": exitText(err), "timed_out": ctx.Err() != nil, "stderr": stderr.String()}
	writeJSON(filepath.Join(*work, "meta", r.ID+".json"), meta)
	fmt.Println(r.ID, "finished", exitText(err))
}

func claudeVersion() string {
	out, _ := exec.Command(claudeBin, "--version").Output()
	return strings.TrimSpace(string(out))
}

func exitText(err error) string {
	if err == nil {
		return "0"
	}
	return err.Error()
}
