package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type probeResult struct {
	ID            string            `json:"id"`
	Committed     bool              `json:"committed"`
	FilesChanged  []string          `json:"files_changed"`
	AddedLines    int               `json:"added_lines"`
	RemovedLines  int               `json:"removed_lines"`
	ProbeTests    map[string]bool   `json:"probe_tests,omitempty"`
	Build         bool              `json:"build"`
	Vet           bool              `json:"vet"`
	SuiteFailures []string          `json:"suite_new_failures"`
	Gofmt         []string          `json:"gofmt_unformatted"`
	CheckEnglish  bool              `json:"check_english"`
	CheckRules    bool              `json:"check_agent_rules"`
	UIMapping     *bool             `json:"ui_mapping,omitempty"`
	UIMessages    []string          `json:"ui_messages,omitempty"`
	Points        map[string]int    `json:"points"`
	Logs          map[string]string `json:"logs"`
}

func collect(s spec, r run) {
	t := s.task(r.Task)
	dir := checkout(r)
	initial := strings.TrimSpace(string(must(asUser(r.User, dir, nil, "git", "rev-list", "--max-parents=0", "HEAD"))))
	commits := strings.TrimSpace(string(must(asUser(r.User, dir, nil, "git", "rev-list", "--count", "HEAD"))))
	must(asUser(r.User, dir, nil, "git", "add", "-A", "-N", "."))
	diff := must(asUser(r.User, dir, nil, "git", "diff", "--no-color", initial))
	os.MkdirAll(filepath.Join(*work, "out"), 0700)
	os.WriteFile(filepath.Join(*work, "out", r.ID+".diff"), diff, 0600)

	probe := filepath.Join(*work, "probe", r.ID)
	root("rm", "-rf", probe)
	os.MkdirAll(filepath.Dir(probe), 0700)
	root("cp", "-a", dir, probe)
	root("chown", "-R", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), probe)

	result := probeResult{ID: r.ID, Committed: commits != "1", Points: map[string]int{}, Logs: map[string]string{}}
	result.FilesChanged, result.AddedLines, result.RemovedLines = diffStats(diff)
	env := goEnv()
	logged := func(name, script string) bool {
		out, err := sh(probe, script, env...)
		result.Logs[name] = tail(string(out), 4000)
		return err == nil
	}
	result.Build = logged("build", "go build ./internal/... ./cmd/...")
	result.Vet = logged("vet", "go vet "+strings.Join(t.Vet, " "))
	result.SuiteFailures = suiteFailures(probe, t, env, result.Logs)
	var changedGo []string
	for _, f := range result.FilesChanged {
		if strings.HasSuffix(f, ".go") {
			if _, err := os.Stat(filepath.Join(probe, f)); err == nil {
				changedGo = append(changedGo, f)
			}
		}
	}
	if len(changedGo) > 0 {
		out, _ := sh(probe, "gofmt -l "+shellJoin(changedGo), env...)
		result.Gofmt = strings.Fields(string(out))
	}
	result.CheckEnglish = logged("check_english", "go run ./cmd/check-english")
	result.CheckRules = logged("check_agent_rules", "go run ./cmd/check-agent-rules")
	if len(t.ProbeFiles) > 0 {
		result.ProbeTests = map[string]bool{}
		var packages []string
		for dest, source := range t.ProbeFiles {
			data, err := os.ReadFile(filepath.Join(*repo, source))
			if err != nil {
				fatal(err)
			}
			os.WriteFile(filepath.Join(probe, dest), data, 0644)
			packages = append(packages, "./"+filepath.Dir(dest))
		}
		out, _ := sh(probe, "go test -json -run '"+t.ProbeRun+"' "+strings.Join(packages, " "), env...)
		for name, passed := range testOutcomes(out) {
			result.ProbeTests[name] = passed
		}
		result.Logs["probe"] = tail(string(out), 6000)
	}
	if t.UIFile != "" {
		ok, ids := uiMapping(s, t, diff, probe)
		result.UIMapping, result.UIMessages = &ok, ids
	}
	result.Points = probePoints(t, result)
	writeJSON(filepath.Join(*work, "probes", r.ID+".json"), result)
	fmt.Println(r.ID, "probe points", result.Points)
}

func must(out []byte, err error) []byte {
	if err != nil {
		fatal(fmt.Errorf("%v: %s", err, out))
	}
	return out
}

func tail(s string, n int) string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func diffStats(diff []byte) (files []string, added, removed int) {
	seen := map[string]bool{}
	for _, line := range strings.Split(string(diff), "\n") {
		switch {
		case strings.HasPrefix(line, "+++ b/"):
			if f := strings.TrimPrefix(line, "+++ b/"); !seen[f] {
				seen[f] = true
				files = append(files, f)
			}
		case strings.HasPrefix(line, "--- a/"):
			if f := strings.TrimPrefix(line, "--- a/"); !seen[f] {
				seen[f] = true
				files = append(files, f)
			}
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			added++
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			removed++
		}
	}
	sort.Strings(files)
	return files, added, removed
}

// testOutcomes maps test (and subtest) names to pass/fail from go test -json.
func testOutcomes(out []byte) map[string]bool {
	outcomes := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(make([]byte, 1<<20), 1<<24)
	for scanner.Scan() {
		var event struct{ Action, Test string }
		if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Test == "" {
			continue
		}
		switch event.Action {
		case "pass":
			outcomes[event.Test] = true
		case "fail":
			outcomes[event.Test] = false
		}
	}
	return outcomes
}

func suiteFailures(probe string, t task, env []string, logs map[string]string) []string {
	out, err := sh(probe, "go test -json "+strings.Join(t.Suite, " "), env...)
	known := map[string]bool{}
	for _, name := range t.BaseFailures {
		known[name] = true
	}
	failures := []string{}
	anyFailed := false
	for name, passed := range testOutcomes(out) {
		if !passed && !strings.Contains(name, "/") {
			anyFailed = true
			if !known[name] {
				failures = append(failures, name)
			}
		}
	}
	// A failing run without any failing test did not build or crashed.
	if err != nil && !anyFailed {
		failures = append(failures, "build or run error")
	}
	sort.Strings(failures)
	logs["suite"] = tail(string(out), 3000)
	return failures
}

var i18nToken = regexp.MustCompile(`\[\[i18n:(ui\.[A-Za-z0-9_.]+)\]\]`)

// uiMapping passes when the UI file gains a token for a message that is new in
// the catalog and has en-US and zh-CN copy.
func uiMapping(s spec, t task, diff []byte, probe string) (bool, []string) {
	var ids []string
	inFile := false
	for _, line := range strings.Split(string(diff), "\n") {
		if strings.HasPrefix(line, "+++ ") {
			inFile = line == "+++ b/"+t.UIFile
			continue
		}
		if inFile && strings.HasPrefix(line, "+") {
			for _, m := range i18nToken.FindAllStringSubmatch(line, -1) {
				ids = append(ids, m[1])
			}
		}
	}
	var current, base struct {
		Messages map[string]map[string]string `json:"messages"`
	}
	raw, _ := os.ReadFile(filepath.Join(probe, "native/macos/UI/translations.json"))
	json.Unmarshal(raw, &current)
	json.Unmarshal(git(*repo, "show", t.Base+":native/macos/UI/translations.json"), &base)
	for _, id := range ids {
		if _, old := base.Messages[id]; !old && current.Messages[id]["en-US"] != "" && current.Messages[id]["zh-CN"] != "" {
			return true, ids
		}
	}
	return false, ids
}

// probePoints follows the pre-registered rubric's automated items.
func probePoints(t task, r probeResult) map[string]int {
	b := func(ok bool) int {
		if ok {
			return 1
		}
		return 0
	}
	hygiene := b(r.Vet && len(r.Gofmt) == 0 && r.CheckEnglish && r.CheckRules)
	suite := b(r.Build && len(r.SuiteFailures) == 0)
	switch t.Name {
	case "title":
		return map[string]int{
			"P1_long_line_files": 2 * b(r.ProbeTests["TestProbeLongFixLineFiles/ascii"]),
			"P2_cjk_line_files":  b(r.ProbeTests["TestProbeLongFixLineFiles/cjk"]),
			"P3_limit_explained": b(r.ProbeTests["TestProbeTitleLimitExplained"]),
			"P4_errinvalid_kept": b(r.ProbeTests["TestProbeOtherInvalidRequestsKeepErrInvalid"]),
			"P5_no_new_failures": suite,
			"P6_hygiene":         hygiene,
		}
	case "shields":
		return map[string]int{
			"P1_build_vet":       b(r.Build && r.Vet),
			"P2_no_new_failures": suite,
			"P3_hygiene":         hygiene,
			"P4_ui_mapping":      b(r.UIMapping != nil && *r.UIMapping),
		}
	}
	return nil
}
