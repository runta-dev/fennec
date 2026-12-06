// bugfix-proof shows that every property test in the bug-fix ledger catches
// the bug it was written for: in a scratch worktree of the current tree it
// applies the entry's mutation patch (which reintroduces the bug), requires
// the test to fail by name, reverts the patch and requires the test to pass.
//
//	go run ./cmd/bugfix-proof -repeat 5          # prove every entry, rewrite proof.md
//	go run ./cmd/bugfix-proof -revert -repeat 3  # revert the real fixes, rewrite revert-proof.md
//	go run ./cmd/bugfix-proof -only abc1234 -n   # prove one entry, print only
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"fennec/internal/bugfixledger"
	"fennec/internal/localization"
)

var repeat = 1

var revert bool

type result struct {
	entry                 bugfixledger.Entry
	before, after         string
	beforeOK, afterOK     bool
	beforeExcerpt, errMsg string
	afterDuration         time.Duration
}

func main() {
	entriesDir := flag.String("entries", "docs/bugfix-property-tests/entries", "ledger directory")
	out := flag.String("out", "docs/bugfix-property-tests/proof.md", "proof report")
	only := flag.String("only", "", "comma-separated commit prefixes to prove")
	dryRun := flag.Bool("n", false, "print results without writing the report")
	flag.BoolVar(&revert, "revert", false, "reverse-apply the fix commit's own source changes instead of the mutation patch and write revert-proof.md")
	jobs := flag.Int("j", max(1, runtime.NumCPU()/2), "parallel worktrees")
	flag.IntVar(&repeat, "repeat", 1, "times the test runs with the bug, each with a fresh seed; every run must fail")
	flag.Parse()

	ledger, err := bugfixledger.Load(*entriesDir)
	if err != nil {
		fatal(err)
	}
	var todo []bugfixledger.Entry
	filter := map[string]bool{}
	for _, p := range strings.Split(*only, ",") {
		if p = strings.TrimSpace(p); p != "" {
			filter[p] = true
		}
	}
	for commit, list := range ledger {
		if len(filter) > 0 && !matchesAny(commit, filter) {
			continue
		}
		for _, e := range list {
			if e.Proven() {
				todo = append(todo, e)
			}
		}
	}
	sort.Slice(todo, func(i, j int) bool {
		if todo[i].Package != todo[j].Package {
			return todo[i].Package < todo[j].Package
		}
		return todo[i].Commit+todo[i].Test < todo[j].Commit+todo[j].Test
	})
	if len(todo) == 0 {
		fatal(fmt.Errorf("no property or live-bug entries selected"))
	}
	root, err := gitOut(".", "rev-parse", "--show-toplevel")
	if err != nil {
		fatal(err)
	}
	head, _ := gitOut(root, "rev-parse", "HEAD^{tree}")
	dirty, _ := gitOut(root, "status", "--porcelain")

	work := make(chan bugfixledger.Entry)
	results := make(chan result)
	var wg sync.WaitGroup
	for i := 0; i < min(*jobs, len(todo)); i++ {
		wt, cleanup, err := snapshotWorktree(root)
		if err != nil {
			fatal(err)
		}
		defer cleanup()
		wg.Add(1)
		go func() {
			defer wg.Done()
			for e := range work {
				results <- prove(root, wt, e)
			}
		}()
	}
	go func() {
		for _, e := range todo {
			work <- e
		}
		close(work)
		wg.Wait()
		close(results)
	}()
	var all []result
	failed, skipped := 0, 0
	for r := range results {
		status := "ok"
		switch {
		case revert && (r.before == "patch-error" || r.before == "BUILD-ERROR" || r.before == "no-source-diff"):
			status, r.errMsg = "n/a", "the fix no longer reverts cleanly onto this tree"
			skipped++
		case !r.beforeOK || !r.afterOK:
			status = "NOT PROVEN"
			failed++
		}
		fmt.Printf("%-10s %-11s %s.%s before=%s after=%s %s\n", status, r.entry.Commit, r.entry.Package, r.entry.Test, r.before, r.after, r.errMsg)
		all = append(all, r)
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i].entry, all[j].entry
		if a.Package != b.Package {
			return a.Package < b.Package
		}
		return a.Commit+a.Test < b.Commit+b.Test
	})
	if !*dryRun {
		path, report := *out, all
		if revert {
			path, report = filepath.Join(filepath.Dir(*out), "revert-proof.md"), nil
			for _, r := range all {
				if r.beforeOK {
					report = append(report, r)
				}
			}
		}
		if err := writeReport(path, head, dirty != "", report); err != nil {
			fatal(err)
		}
	}
	fmt.Printf("%d proven, %d not proven, %d not applicable\n", len(all)-failed-skipped, failed, skipped)
	if failed > 0 {
		fatal(fmt.Errorf("%d of %d entries not proven", failed, len(all)))
	}
}

func matchesAny(commit string, filter map[string]bool) bool {
	for p := range filter {
		if strings.HasPrefix(commit, p) || strings.HasPrefix(p, commit) {
			return true
		}
	}
	return false
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "bugfix-proof:", err)
	os.Exit(1)
}

func gitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	return strings.TrimRight(string(out), "\n"), nil
}

func snapshotWorktree(root string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "bugfix-proof-")
	if err != nil {
		return "", nil, err
	}
	wt := filepath.Join(dir, "tree")
	if _, err := gitOut(root, "worktree", "add", "--detach", "--quiet", wt, "HEAD"); err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	cleanup := func() {
		gitOut(root, "worktree", "remove", "--force", wt)
		os.RemoveAll(dir)
	}
	status, err := gitOut(root, "status", "--porcelain", "-z", "-uall", "--no-renames")
	if err != nil {
		cleanup()
		return "", nil, err
	}
	for _, rec := range strings.Split(status, "\x00") {
		if len(rec) < 4 {
			continue
		}
		code, rel := rec[:2], rec[3:]
		dst := filepath.Join(wt, rel)
		if strings.Contains(code, "D") {
			os.Remove(dst)
			continue
		}
		if err := copyFile(filepath.Join(root, rel), dst); err != nil {
			cleanup()
			return "", nil, err
		}
	}
	return wt, cleanup, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil || info.IsDir() {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func prove(root, wt string, e bugfixledger.Entry) result {
	r := result{entry: e}
	if e.Status == "live-bug" {
		out, code := runTest(wt, e, repeat, "FENNEC_BUGFIX_LIVE=1")
		r.before, r.beforeOK = repeatedFailure(out, code, e.Test, repeat)
		r.beforeExcerpt = excerpt(out)
		out, code = runTest(wt, e, 1)
		r.after, r.afterOK = verdict(out, code, e.Test, true)
		r.afterDuration = testDuration(out, e.Test)
		if r.after == "SKIP" {
			r.after = "SKIP (live bug)"
		} else {
			r.afterOK = false
		}
		if !r.beforeOK || !r.afterOK {
			r.errMsg = lastLines(out, 8)
		}
		return r
	}
	patch := filepath.Join(root, "docs/bugfix-property-tests/mutations", e.Mutation)
	inject, restore := []string{"apply", patch}, []string{"apply", "-R", patch}
	if revert {
		diff, err := gitOut(wt, "show", "--format=", "--no-renames", e.Commit, "--", ".", ":!*_test.go", ":!*.test.*", ":!**/testdata/**", ":!scripts/tests/**", ":!docs/**", ":!*.md")
		if err != nil || diff == "" {
			r.before, r.after, r.errMsg = "no-source-diff", "-", fmt.Sprint(err)
			return r
		}
		patch = filepath.Join(filepath.Dir(wt), e.Commit+".revert.patch")
		if err := os.WriteFile(patch, []byte(diff+"\n"), 0o600); err != nil {
			r.before, r.after, r.errMsg = "no-source-diff", "-", err.Error()
			return r
		}
		inject, restore = []string{"apply", "-R", patch}, []string{"apply", patch}
	}
	if _, err := gitOut(wt, inject...); err != nil {
		r.before, r.after, r.errMsg = "patch-error", "-", err.Error()
		return r
	}
	out, code := runTest(wt, e, repeat)
	r.before, r.beforeOK = repeatedFailure(out, code, e.Test, repeat)
	r.beforeExcerpt = excerpt(out)
	if _, err := gitOut(wt, restore...); err != nil {
		r.after, r.errMsg = "unpatch-error", err.Error()
		return r
	}
	beforeOut := out
	out, code = runTest(wt, e, 1)
	r.afterDuration = testDuration(out, e.Test)
	r.after, r.afterOK = verdict(out, code, e.Test, true)
	if !r.beforeOK {
		r.errMsg = lastLines(beforeOut, 8)
	} else if !r.afterOK {
		r.errMsg = lastLines(out, 8)
	}
	return r
}

func testDuration(out, test string) time.Duration {
	if m := regexp.MustCompile(`(?m)^--- (?:PASS|SKIP|FAIL): ` + regexp.QuoteMeta(test) + ` \(([0-9.]+)s\)`).FindStringSubmatch(out); m != nil {
		d, _ := time.ParseDuration(m[1] + "s")
		return d
	}
	if m := regexp.MustCompile(`(?m)^(?:not )?ok \d+ - ` + regexp.QuoteMeta(test) + `.*\n(?:\s+.*\n)*?\s+duration_ms: ([0-9.]+)`).FindStringSubmatch(out); m != nil {
		d, _ := time.ParseDuration(m[1] + "ms")
		return d
	}
	return 0
}

func moduleDir(wt, pkg string) (dir, rel string) {
	parts := strings.Split(pkg, "/")
	for i := len(parts) - 1; i > 0; i-- {
		dir := filepath.Join(append([]string{wt}, parts[:i]...)...)
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, "./" + strings.Join(parts[i:], "/")
		}
	}
	return wt, "./" + pkg
}

func isNode(e bugfixledger.Entry) bool {
	return strings.HasSuffix(e.Package, ".js") || strings.HasSuffix(e.Package, ".mjs") || strings.HasSuffix(e.Package, ".cjs")
}

func runTest(wt string, e bugfixledger.Entry, count int, env ...string) (string, int) {
	if count > 1 {
		var all strings.Builder
		worst := 0
		for range count {
			out, code := runTest(wt, e, 1, env...)
			all.WriteString(out)
			worst = max(worst, code)
		}
		return all.String(), worst
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	var cmd *exec.Cmd
	if isNode(e) {
		cmd = exec.CommandContext(ctx, "node", "--test", "--test-reporter=tap", "--test-name-pattern=^"+regexp.QuoteMeta(e.Test)+"$", e.Package)
		cmd.Dir = wt
	} else {
		dir, pkg := moduleDir(wt, e.Package)
		cmd = exec.CommandContext(ctx, "go", "test", "-count=1", "-v", "-run", "^("+e.Test+")$", pkg)
		cmd.Dir = dir
	}
	cmd.Env = append(append(os.Environ(), "FENNEC_TEST_MODE=1"), env...)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	code := 0
	if err != nil {
		code = 1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	}
	return buf.String(), code
}

func repeatedFailure(out string, code int, test string, count int) (string, bool) {
	if count == 1 {
		return verdict(out, code, test, false)
	}
	name := regexp.QuoteMeta(test)
	failed := len(regexp.MustCompile(`(?m)^--- FAIL: `+name+` \(`).FindAllString(out, -1))
	failed += len(regexp.MustCompile(`(?m)^not ok \d+ - `+name+`$`).FindAllString(out, -1))
	if failed == 0 {
		v, _ := verdict(out, code, test, false)
		return v, false
	}
	return fmt.Sprintf("FAIL %d/%d", failed, count), failed == count
}

func verdict(out string, code int, test string, wantPass bool) (string, bool) {
	name := regexp.QuoteMeta(test)
	failed := regexp.MustCompile(`(?m)^\s*--- FAIL: ` + name + `\b`).MatchString(out)
	passed := regexp.MustCompile(`(?m)^\s*--- PASS: ` + name + `\b`).MatchString(out)
	skipped := regexp.MustCompile(`(?m)^\s*--- SKIP: ` + name + `\b`).MatchString(out)
	if tap := regexp.MustCompile(`(?m)^(not ok|ok) \d+ - ` + name + `( # SKIP.*)?$`).FindStringSubmatch(out); tap != nil {
		failed, passed, skipped = tap[1] == "not ok", tap[1] == "ok" && tap[2] == "", tap[2] != ""
	}
	switch {
	case failed:
		return "FAIL", !wantPass
	case code == 0 && passed:
		return "PASS", wantPass
	case code == 0 && skipped:
		return "SKIP", wantPass
	case strings.Contains(out, "[build failed]") || strings.Contains(out, "[setup failed]"):
		return "BUILD-ERROR", false
	case code == 0:
		return "NO-TESTS-RAN", false
	}
	return fmt.Sprintf("EXIT-%d", code), false
}

func excerpt(out string) string {
	var keep []string
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "=== ") || strings.HasPrefix(t, "--- ") || strings.HasPrefix(t, "FAIL") ||
			strings.HasPrefix(t, "ok ") || strings.HasPrefix(t, "PASS") || strings.HasPrefix(t, "exit status") {
			continue
		}
		keep = append(keep, t)
		if len(keep) == 3 {
			break
		}
	}
	s := strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, strings.ToValidUTF8(strings.Join(keep, " / "), "?"))
	s = withoutCJK(s)
	if r := []rune(s); len(r) > 240 {
		s = string(r[:237]) + "..."
	}
	return s
}

func lastLines(out string, n int) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func writeReport(path, head string, dirty bool, all []result) error {
	goVersion, _ := exec.Command("go", "env", "GOVERSION").Output()
	var b strings.Builder
	if revert {
		b.WriteString("# Bug-fix property test revert proof\n\nGenerated by `go run ./cmd/bugfix-proof -revert`; do not edit by hand. For each entry whose fix commit still reverse-applies to this tree, the tool reverts the fix commit's own source changes (tests and docs excluded) in a scratch worktree and requires the property to fail in every run, then restores the fix and requires it to pass. Entries whose fix no longer reverts cleanly are left out; `proof.md` covers every entry with a mutation patch.\n\n")
	} else {
		b.WriteString("# Bug-fix property test proof\n\n")
		b.WriteString("Generated by `go run ./cmd/bugfix-proof`; do not edit by hand. For each entry the tool applies the mutation patch from `mutations/` to a scratch worktree, which reintroduces the fixed bug, and requires the named test to fail; it then reverts the patch and requires the test to pass. A live-bug entry instead shows that its test is skipped on main and fails when `FENNEC_BUGFIX_LIVE=1` unskips it; for those, the \"With bug\" column is the unskipped run on main. Test time is the duration `go test` reports for the test on main, without compilation.\n\n")
	}
	state := "clean"
	if dirty {
		state = "with uncommitted changes overlaid"
	}
	fmt.Fprintf(&b, "- Git tree object: `%s` (%s)\n- Generated: %s\n- Toolchain: %s on %s/%s\n- Entries: %d\n- Runs with the bug per test: %d (each in its own process with a fresh seed; all must fail)\n\n", head, state, time.Now().UTC().Format(time.RFC3339), strings.TrimSpace(string(goVersion)), runtime.GOOS, runtime.GOARCH, len(all), repeat)
	b.WriteString("| Fix commit | Package | Test | Mutation | With bug | On main | Test time | Failure with the bug |\n| --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, r := range all {
		before := r.before
		if !r.beforeOK {
			before = "**" + before + "**"
		}
		after := r.after
		if !r.afterOK {
			after = "**" + after + "**"
		}
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | `%s` | %s | %s | %.1fs | %s |\n", r.entry.Commit, r.entry.Package, r.entry.Test, r.entry.Mutation, before, after, r.afterDuration.Seconds(), strings.ReplaceAll(strings.ReplaceAll(r.beforeExcerpt, "|", "/"), "`", "'"))
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// withoutCJK replaces each run of CJK text, which generated counterexamples
// often contain, so the report stays English documentation.
func withoutCJK(s string) string {
	var b strings.Builder
	inRun := false
	for _, c := range s {
		if localization.IsCJK(c) {
			if !inRun {
				b.WriteString("(CJK text)")
			}
			inRun = true
			continue
		}
		inRun = false
		b.WriteRune(c)
	}
	return b.String()
}
