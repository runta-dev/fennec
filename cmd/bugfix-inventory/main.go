// bugfix-inventory mines the repository history for bug-fix commits and joins
// them with the property-test ledger in docs/bugfix-property-tests/entries.
//
//	go run ./cmd/bugfix-inventory            # rewrite inventory.md and inventory.tsv
//	go run ./cmd/bugfix-inventory -candidates # list live Go fixes without a ledger entry
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"fennec/internal/bugfixledger"
)

var (
	fixWords   = regexp.MustCompile(`(?i)\b(fix(e[sd]|ing)?|bug(s|fix(es)?)?|regressions?|revert(s|ed)?|hotfix(es)?)\b`)
	revertWord = regexp.MustCompile(`(?i)^revert\b|\brevert(s|ed)?\b`)
	hotfixWord = regexp.MustCompile(`(?i)\bhotfix(es)?\b`)
	regressWrd = regexp.MustCompile(`(?i)\bregressions?\b`)
	issueRef   = regexp.MustCompile(`\b(FEN|THI)-[0-9]+\b`)
	scopePrefx = regexp.MustCompile(`^(?:[A-Za-z][\w./ -]{0,30}:\s+|[a-z]+(?:\([^)]*\))?!?:\s*)`)
	cjkRun     = regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}\p{Hangul}]+`)
)

var correctiveLeads = map[string]bool{
	"stop": true, "keep": true, "don't": true, "dont": true, "do": true, "prevent": true,
	"avoid": true, "harden": true, "restore": true, "recover": true, "handle": true,
	"guard": true, "correct": true, "repair": true, "retry": true, "bound": true,
	"preserve": true, "ensure": true, "unblock": true, "resolve": true, "unstick": true,
	"never": true, "tolerate": true, "survive": true, "reject": true, "clamp": true,
	"dedupe": true, "deduplicate": true, "unbreak": true, "recognize": true, "honor": true,
	"respect": true, "wait": true, "reuse": true, "release": true, "clear": true,
	"close": true, "drop": true, "ignore": true, "skip": true, "settle": true,
	"stabilize": true, "time": true, "fall": true, "cap": true, "limit": true,
	"get": true, "make": true, "let": true, "allow": true, "cancel": true, "unwedge": true,
}

type commit struct {
	hash, date, subject, body string
	parents                   []string
	files                     []string
}

type row struct {
	commit
	kind, area, issues, testLangs, status, detail string
	testOnMain                                    bool
	liveRatio                                     float64
	liveBugs                                      int
}

func main() {
	repo := flag.String("repo", ".", "repository root")
	rev := flag.String("rev", "", "revision whose history is mined (default: the commit in <out>/BASE)")
	ledgerDir := flag.String("entries", "docs/bugfix-property-tests/entries", "ledger directory")
	outDir := flag.String("out", "docs/bugfix-property-tests", "output directory")
	candidates := flag.Bool("candidates", false, "print live Go fixes that have no ledger entry and exit")
	flag.Parse()
	if err := os.Chdir(*repo); err != nil {
		fatal(err)
	}
	if *rev == "" {
		base, err := os.ReadFile(filepath.Join(*outDir, "BASE"))
		if err != nil {
			fatal(fmt.Errorf("no -rev and no BASE file: %w", err))
		}
		*rev = strings.TrimSpace(string(base))
	}
	entries, err := bugfixledger.Load(*ledgerDir)
	if err != nil {
		fatal(err)
	}
	commits, err := loadCommits(*rev)
	if err != nil {
		fatal(err)
	}
	headFiles, err := treeFiles(*rev)
	if err != nil {
		fatal(err)
	}
	var rows []row
	for _, c := range commits {
		r, ok := classify(c, headFiles, *rev)
		if !ok {
			continue
		}
		applyLedger(&r, entries)
		rows = append(rows, r)
	}
	if *candidates {
		for _, r := range rows {
			if r.status == "go-unconverted" {
				fmt.Printf("%s\t%s\t%.2f\t%s\t%s\n", r.hash[:10], r.area, r.liveRatio, r.testLangs, r.subject)
			}
		}
		return
	}
	if err := writeOutputs(*outDir, *rev, rows, entries); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "bugfix-inventory:", err)
	os.Exit(1)
}

func git(args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	return out, nil
}

func loadCommits(rev string) ([]commit, error) {
	out, err := git("log", "--format=%x1e%H%x1f%P%x1f%aI%x1f%s%x1f%b%x1f", "--name-only", rev)
	if err != nil {
		return nil, err
	}
	var commits []commit
	for _, chunk := range strings.Split(string(out), "\x1e") {
		parts := strings.SplitN(chunk, "\x1f", 6)
		if len(parts) < 6 {
			continue
		}
		c := commit{hash: parts[0], parents: strings.Fields(parts[1]), date: parts[2][:10], subject: parts[3], body: parts[4]}
		for _, line := range strings.Split(parts[5], "\n") {
			if line = strings.TrimSpace(line); line != "" {
				c.files = append(c.files, line)
			}
		}
		commits = append(commits, c)
	}
	return commits, nil
}

func treeFiles(rev string) (map[string]bool, error) {
	out, err := git("ls-tree", "-r", "--name-only", rev)
	if err != nil {
		return nil, err
	}
	files := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		if line != "" {
			files[line] = true
		}
	}
	return files, nil
}

func classify(c commit, headFiles map[string]bool, rev string) (row, bool) {
	text := c.subject + "\n" + c.body
	keyword := fixWords.MatchString(text)
	issues := uniqueSorted(issueRef.FindAllString(text, -1))
	if !keyword && len(issues) == 0 {
		return row{}, false
	}
	r := row{commit: c, issues: strings.Join(issues, " ")}
	switch {
	case len(c.parents) > 1:
		r.kind = "merge"
	case revertWord.MatchString(c.subject):
		r.kind = "revert"
	case hotfixWord.MatchString(text):
		r.kind = "hotfix"
	case regressWrd.MatchString(text):
		r.kind = "regression"
	case keyword:
		r.kind = "fix"
	default:
		r.kind = "issue"
	}
	r.area = area(c.files)
	r.testLangs, r.testOnMain = testsIn(c.files, headFiles)
	r.status, r.detail = autoStatus(&r, headFiles, rev)
	return r, true
}

func uniqueSorted(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

type fileClass int

const (
	classOther fileClass = iota
	classTest
	classDoc
	classCopy
	classWebView
	classWebsite
	classApple
	classDesktop
	classBuild
	classVendored
	classGo
)

func fileKind(p string) fileClass {
	base := path.Base(p)
	ext := path.Ext(p)
	switch {
	case strings.HasPrefix(p, "third_party/"), strings.HasPrefix(p, "desktop/vendor"):
		return classVendored
	case strings.HasSuffix(p, "_test.go"), strings.HasSuffix(p, ".test.js"), strings.HasSuffix(p, "_tests.rs"),
		strings.Contains(p, "/testdata/"), strings.HasPrefix(p, "scripts/tests/"), strings.Contains(p, "Tests/"),
		strings.HasSuffix(base, "Tests.swift"), strings.HasPrefix(p, "acceptance/"):
		return classTest
	case ext == ".md", ext == ".txt", strings.HasPrefix(p, "docs/"), strings.HasPrefix(p, "skills/"),
		strings.HasPrefix(p, ".agent/"), strings.HasPrefix(p, "design/"), base == "LICENSE":
		return classDoc
	case base == "translations.json", strings.HasSuffix(p, ".strings"), strings.HasSuffix(p, ".xcstrings"):
		return classCopy
	case strings.HasPrefix(p, "native/macos/UI/"):
		return classWebView
	case strings.HasPrefix(p, "website/"), strings.HasPrefix(p, "trailer/web/"):
		return classWebsite
	case ext == ".swift", ext == ".m", ext == ".h", ext == ".plist", ext == ".entitlements",
		strings.HasPrefix(p, "ios/"), strings.HasPrefix(p, "native/"):
		return classApple
	case strings.HasPrefix(p, "desktop/"), ext == ".rs":
		return classDesktop
	case ext == ".go":
		return classGo
	case ext == ".sh", ext == ".yml", ext == ".yaml", ext == ".toml", ext == ".json", ext == ".mjs", ext == ".py",
		base == "Makefile", strings.HasPrefix(base, "Dockerfile"), base == "go.mod", base == "go.sum",
		strings.HasPrefix(p, "deploy/"), strings.HasPrefix(p, ".github/"), strings.HasPrefix(p, "scripts/"):
		return classBuild
	}
	return classOther
}

func area(files []string) string {
	counts := map[string]int{}
	for _, f := range files {
		k := fileKind(f)
		if k == classTest || k == classDoc {
			continue
		}
		counts[areaOf(f)]++
	}
	if len(counts) == 0 {
		for _, f := range files {
			counts[areaOf(f)]++
		}
	}
	best, n := "", -1
	for a, c := range counts {
		if c > n || (c == n && a < best) {
			best, n = a, c
		}
	}
	if best == "" {
		return "none"
	}
	return best
}

func areaOf(p string) string {
	parts := strings.Split(p, "/")
	switch parts[0] {
	case "internal", "cmd":
		if len(parts) > 2 {
			return parts[0] + "/" + parts[1]
		}
	case "native":
		if len(parts) > 2 && parts[1] == "macos" && parts[2] == "UI" {
			return "native/macos/UI"
		}
		return "native/macos"
	case "website":
		if len(parts) > 2 {
			return "website/" + parts[1]
		}
	}
	if len(parts) == 1 {
		return "root"
	}
	return parts[0]
}

func testsIn(files []string, headFiles map[string]bool) (langs string, onMain bool) {
	var found []string
	seen := map[string]bool{}
	for _, f := range files {
		if fileKind(f) != classTest {
			continue
		}
		onMain = onMain || headFiles[f]
		lang := strings.TrimPrefix(path.Ext(f), ".")
		if strings.HasSuffix(f, "_test.go") {
			lang = "go"
		}
		if !seen[lang] {
			seen[lang] = true
			found = append(found, lang)
		}
	}
	if len(found) == 0 {
		return "none", false
	}
	sort.Strings(found)
	return strings.Join(found, ","), onMain
}

func autoStatus(r *row, headFiles map[string]bool, rev string) (string, string) {
	if r.kind == "merge" {
		return "skip:merge", "merge commit; its changes are inventoried in the merged commits"
	}
	if r.kind == "issue" && !looksLikeFix(r.subject) {
		return "not-a-fix", "issue-linked change whose subject describes a feature, documentation or telemetry"
	}
	classes := map[fileClass]bool{}
	var goFiles []string
	for _, f := range r.files {
		k := fileKind(f)
		classes[k] = true
		if k == classGo {
			goFiles = append(goFiles, f)
		}
	}
	if len(goFiles) > 0 {
		r.liveRatio = liveRatio(r.hash, goFiles, headFiles, rev)
		if r.liveRatio < 0.2 {
			return "skip:superseded", fmt.Sprintf("under 20%% of the Go lines the fix added survive on main (%.0f%%); the code was rewritten or removed", r.liveRatio*100)
		}
		return "go-unconverted", ""
	}
	switch {
	case classes[classWebsite]:
		return "skip:website", "website or Cloudflare Worker change; the website has no property-testing harness and fixes here are page markup, routing or copy"
	case classes[classWebView]:
		return "skip:ui", "menubar WebView behaviour (DOM, layout, styling); needs a browser, not a property"
	case classes[classApple]:
		return "skip:platform-only", "Swift/AppKit/iOS code that builds only with Xcode on macOS"
	case classes[classDesktop]:
		return "skip:platform-only", "Rust/GPUI desktop code that builds only with the macOS desktop toolchain"
	case classes[classCopy]:
		return "skip:ui-copy", "translated UI copy"
	case classes[classBuild], classes[classOther], classes[classVendored]:
		return "skip:build-config", "build, packaging, CI or deployment configuration and scripts"
	case classes[classTest]:
		return "skip:test-only", "the commit changes only tests"
	default:
		return "skip:docs-only", "documentation, skills or task records only"
	}
}

func looksLikeFix(subject string) bool {
	s := strings.TrimSpace(scopePrefx.ReplaceAllString(subject, ""))
	fields := strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == ',' })
	return len(fields) > 0 && correctiveLeads[strings.ToLower(fields[0])]
}

// minLiveLine is the shortest added line, in bytes, that counts as fix code.
const minLiveLine = 12

func liveRatio(hash string, goFiles []string, headFiles map[string]bool, rev string) float64 {
	args := append([]string{"show", "--format=", "-U0", "--no-renames", hash, "--"}, goFiles...)
	out, err := git(args...)
	if err != nil {
		return 0
	}
	current := map[string]map[string]bool{}
	added, live := 0, 0
	var file string
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "+++ ") {
			file = strings.TrimPrefix(strings.TrimPrefix(line, "+++ "), "b/")
			continue
		}
		if !strings.HasPrefix(line, "+") || strings.HasSuffix(file, "_test.go") {
			continue
		}
		text := strings.TrimSpace(line[1:])
		if len(text) < minLiveLine || strings.HasPrefix(text, "//") {
			continue
		}
		added++
		lines, ok := current[file]
		if !ok {
			lines = map[string]bool{}
			if headFiles[file] {
				if data, err := git("show", rev+":"+file); err == nil {
					for _, l := range strings.Split(string(data), "\n") {
						lines[strings.TrimSpace(l)] = true
					}
				}
			}
			current[file] = lines
		}
		if lines[text] {
			live++
		}
	}
	if added == 0 {
		return 1
	}
	return float64(live) / float64(added)
}

func applyLedger(r *row, entries map[string][]bugfixledger.Entry) {
	for prefix, list := range entries {
		if !strings.HasPrefix(r.hash, prefix) {
			continue
		}
		var tests, notes []string
		status := ""
		rank := map[string]int{"property": 3, "live-bug": 2}
		for _, e := range list {
			if status == "" || rank[e.Status] > rank[status] {
				status = e.Status
			}
			if e.Status == "live-bug" {
				r.liveBugs++
			}
			if e.Test != "" {
				tests = append(tests, e.Package+"."+e.Test)
			}
			if e.Note != "" {
				notes = append(notes, e.Note)
			}
		}
		r.status = status
		r.detail = strings.Join(append(tests, notes...), "; ")
		return
	}
}

func summary(s string) string {
	s = cjkRun.ReplaceAllString(s, "(CJK text)")
	s = strings.ReplaceAll(s, "|", "/")
	if r := []rune(s); len(r) > 110 {
		s = string(r[:107]) + "..."
	}
	return s
}

func writeOutputs(dir, rev string, rows []row, entries map[string][]bugfixledger.Entry) error {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].date > rows[j].date })
	counts := map[string]int{}
	group := func(status string) string {
		switch {
		case status == "property", status == "live-bug", status == "not-a-fix", status == "go-unconverted":
			return status
		case strings.HasPrefix(status, "skip:"):
			return "skip"
		}
		return status
	}
	reasons := map[string]int{}
	tested, liveBugs := 0, 0
	for _, r := range rows {
		counts[group(r.status)]++
		liveBugs += r.liveBugs
		if strings.HasPrefix(r.status, "skip:") {
			reasons[r.status]++
		}
		if r.status != "not-a-fix" && r.testOnMain {
			tested++
		}
	}
	fixes := len(rows) - counts["not-a-fix"]
	fmt.Printf("%d commits mined, %d fixes: %d covered by a property test, %d only by a live-bug test, %d skipped with a reason, %d not converted; %d live bugs\n", len(rows), fixes, counts["property"], counts["live-bug"], counts["skip"], counts["go-unconverted"], liveBugs)
	var tsv strings.Builder
	tsv.WriteString("commit\tdate\tkind\tarea\tissues\ttest_in_fix_commit\tstatus\tdetail\tsummary\n")
	var md strings.Builder
	fmt.Fprintf(&md, "# Bug-fix inventory\n\nGenerated by `go run ./cmd/bugfix-inventory` from the history up to `%s` (the commit in `BASE`); do not edit by hand. Ledger entries live in `entries/`.\n\n", rev)
	fmt.Fprintf(&md, "| Commits mined | Not a fix | Fixes found | Covered by a property test | Covered only by a live-bug test | Skipped with reason | Not yet converted | Live bugs found |\n| --- | --- | --- | --- | --- | --- | --- | --- |\n")
	fmt.Fprintf(&md, "| %d | %d | %d | %d | %d | %d | %d | %d |\n\nA live bug is a property that fails on main; its test is skipped with the counterexample (`FENNEC_BUGFIX_LIVE=1` runs it). A fix whose own property holds can still have a live bug in a closely related case.\n\n", len(rows), counts["not-a-fix"], fixes, counts["property"], counts["live-bug"], counts["skip"], counts["go-unconverted"], liveBugs)
	fmt.Fprintf(&md, "%d of the fixes shipped an example test in the fix commit whose file is still on main (column \"Test in fix\"; \"(removed)\" means those test files are gone).\n\nSkip reasons:\n\n", tested)
	var keys []string
	for k := range reasons {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&md, "- `%s`: %d\n", k, reasons[k])
	}
	md.WriteString("\n| Commit | Date | Kind | Area | Issues | Test in fix | Status | Summary | Property test or reason |\n| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, r := range rows {
		detail := r.detail
		if r.status == "go-unconverted" {
			detail = fmt.Sprintf("Go logic still on main (%.0f%% of added lines live); no property test yet", r.liveRatio*100)
		}
		s := summary(r.subject)
		tests := r.testLangs
		if tests != "none" && !r.testOnMain {
			tests += " (removed)"
		}
		fmt.Fprintf(&tsv, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.hash, r.date, r.kind, r.area, r.issues, tests, r.status, detail, s)
		fmt.Fprintf(&md, "| `%s` | %s | %s | `%s` | %s | %s | %s | %s | %s |\n", r.hash[:10], r.date, r.kind, r.area, r.issues, tests, r.status, s, strings.ReplaceAll(detail, "|", "/"))
	}
	for prefix := range entries {
		found := false
		for _, r := range rows {
			if strings.HasPrefix(r.hash, prefix) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("ledger entry %s matches no mined commit", prefix)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "inventory.tsv"), []byte(tsv.String()), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "inventory.md"), []byte(md.String()), 0o644)
}
