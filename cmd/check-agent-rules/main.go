// check-agent-rules enforces repository conventions that used to live only as
// prose in AGENTS.md and project skills. Each failure names the replacement.
package main

import (
	"bytes"
	"errors"
	"fennec/internal/localization"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const catalogPath = "native/macos/UI/translations.json"

type check struct {
	name string
	run  func(tree) []error
}

// tree is the set of tracked and non-ignored untracked files, read lazily.
type tree struct {
	paths []string
	read  func(string) ([]byte, error)
}

var checks = []check{
	{"workflow-action-pins", workflowActionPins},
	{"no-new-python", noNewPython},
	{"ui-copy-sentence-periods", uiCopySentencePeriods},
	{"ui-bold-weight", uiBoldWeight},
	{"swift-optional-call-arguments", swiftOptionalCallArguments},
	{"service-skill-imports", serviceSkillImports},
	{"generated-locale-artifacts", generatedLocaleArtifacts},
	{"production-ui-uninstall", productionUIUninstall},
	{"permission-presets", permissionPresets},
	{"guardian-no-subprocess", guardianNoSubprocess},
}

var vendored = []string{"third_party/", "desktop/vendor/", "ios/Vendor/", "website/demo/fixture/"}

func isVendored(path string) bool {
	for _, prefix := range vendored {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

var usesLine = regexp.MustCompile(`^\s*(?:-\s*)?uses:\s*['"]?([^'"\s#]+)`)
var fullSHA = regexp.MustCompile(`@[0-9a-f]{40}$`)

func workflowActionPins(t tree) []error {
	var failures []error
	for _, path := range t.paths {
		if !strings.HasPrefix(path, ".github/workflows/") || (filepath.Ext(path) != ".yml" && filepath.Ext(path) != ".yaml") {
			continue
		}
		data, err := t.read(path)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			match := usesLine.FindStringSubmatch(line)
			if match == nil || strings.HasPrefix(match[1], "./") || strings.HasPrefix(match[1], "docker://") || fullSHA.MatchString(match[1]) {
				continue
			}
			failures = append(failures, fmt.Errorf("%s:%d: pin %s to a full 40-character commit SHA (uses: owner/action@<sha> # vN); repository policy rejects tag and branch refs at job setup (FEN-541)", path, i+1, match[1]))
		}
	}
	return failures
}

var embeddedPython = regexp.MustCompile(`\bpython3?\s+(?:-c\b|-\s|<<)`)

var embeddedPythonScanned = map[string]bool{".go": true, ".sh": true, ".bash": true, ".yml": true, ".yaml": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".swift": true, ".rs": true}

func noNewPython(t tree) []error {
	var failures []error
	present := map[string]bool{}
	for _, path := range t.paths {
		if isVendored(path) || strings.HasPrefix(path, "cmd/check-agent-rules/") {
			continue
		}
		if filepath.Ext(path) == ".py" {
			present[path] = true
			if !legacyPythonFiles[path] {
				failures = append(failures, fmt.Errorf("%s: new Python file; write tools and tests in Go instead (`go run path/to/probe.go`, `go test path/to/probe_test.go`)", path))
			}
			continue
		}
		if !embeddedPythonScanned[filepath.Ext(path)] && filepath.Base(path) != "Makefile" {
			continue
		}
		data, err := t.read(path)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if loc := embeddedPython.FindIndex(data); loc != nil {
			present[path] = true
			if !legacyEmbeddedPython[path] {
				line := bytes.Count(data[:loc[0]], []byte{'\n'}) + 1
				failures = append(failures, fmt.Errorf("%s:%d: Python embedded in another language; implement the logic in Go instead of `python3 -c` or a heredoc", path, line))
			}
		}
	}
	for _, list := range []map[string]bool{legacyPythonFiles, legacyEmbeddedPython} {
		for path := range list {
			if !present[path] {
				failures = append(failures, fmt.Errorf("%s: no longer contains Python; remove it from the legacy list in cmd/check-agent-rules/legacy.go", path))
			}
		}
	}
	return failures
}

// sentencePeriod reports a trailing full stop. Ellipses are not periods.
func sentencePeriod(text string) bool {
	text = strings.TrimSpace(text)
	if strings.HasSuffix(text, "...") {
		return false
	}
	return strings.HasSuffix(text, ".") || strings.HasSuffix(text, "。") || strings.HasSuffix(text, "．")
}

func uiCopySentencePeriods(t tree) []error {
	raw, err := t.read(catalogPath)
	if err != nil {
		return []error{err}
	}
	catalog, err := localization.Decode(raw)
	if err != nil {
		return []error{err}
	}
	var failures []error
	var ids []string
	for id := range catalog.Messages {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		var locales []string
		for locale, text := range catalog.Messages[id] {
			if sentencePeriod(text) {
				locales = append(locales, locale)
			}
		}
		sort.Strings(locales)
		switch {
		case len(locales) != 0 && !legacySentencePeriods[id]:
			failures = append(failures, fmt.Errorf("%s: %s ends with a sentence period in %s; UI copy has none in any language, so drop it or rewrite as a phrase (versions, URLs and file names inside the text are fine)", catalogPath, id, strings.Join(locales, ", ")))
		case len(locales) == 0 && legacySentencePeriods[id]:
			failures = append(failures, fmt.Errorf("%s: %s has no sentence period any more; remove it from legacySentencePeriods in cmd/check-agent-rules/legacy.go", catalogPath, id))
		}
	}
	return failures
}

var heavyWeight = regexp.MustCompile(`font-weight\s*:\s*(700|800|900|bold|bolder)\b`)
var baseBold = regexp.MustCompile(`(?:^|[^\w-])b,strong[^{]*\{font-weight:600\}`)

func uiBoldWeight(t tree) []error {
	var failures []error
	for _, path := range t.paths {
		if filepath.Ext(path) != ".css" || !(strings.HasPrefix(path, "native/macos/UI/") || strings.HasPrefix(path, "internal/gui/assets/")) {
			continue
		}
		data, err := t.read(path)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, loc := range heavyWeight.FindAllIndex(data, -1) {
			line := bytes.Count(data[:loc[0]], []byte{'\n'}) + 1
			failures = append(failures, fmt.Errorf("%s:%d: %s; use font-weight:600 for bold text (THI-187) or 500 for titles and badges", path, line, data[loc[0]:loc[1]]))
		}
		if path == "native/macos/UI/panel.css" && !baseBold.Match(data) {
			failures = append(failures, fmt.Errorf("%s: keep the base rule b,strong,...{font-weight:600} so unstyled <strong> never falls back to the browser's 700", path))
		}
	}
	return failures
}

// An optional-chained closure call skips evaluating its arguments when the
// closure is nil, so a side effect written inside them silently disappears.
var optionalCallWithCall = regexp.MustCompile(`\b[A-Za-z_]\w*\?\([^()\n]*\b[A-Za-z_][\w.]*\(`)

func swiftOptionalCallArguments(t tree) []error {
	var failures []error
	for _, path := range t.paths {
		if filepath.Ext(path) != ".swift" || isVendored(path) {
			continue
		}
		data, err := t.read(path)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, loc := range optionalCallWithCall.FindAllIndex(data, -1) {
			line := bytes.Count(data[:loc[0]], []byte{'\n'}) + 1
			failures = append(failures, fmt.Errorf("%s:%d: call inside an optional-chained closure call's arguments is skipped when the closure is nil; bind it first (`let opened = NSWorkspace.shared.open(url); done?(opened)`)", path, line))
		}
	}
	return failures
}

var tsImport = regexp.MustCompile(`(?m)(?:^\s*import\s[^;]*?from\s*|^\s*import\s*|\bimport\(\s*|\brequire\(\s*)["']([^"']+)["']`)

func serviceSkillImports(t tree) []error {
	var failures []error
	for _, path := range t.paths {
		if !strings.HasPrefix(path, ".agent/skills/") || filepath.Ext(path) != ".ts" {
			continue
		}
		data, err := t.read(path)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, match := range tsImport.FindAllSubmatchIndex(data, -1) {
			module := string(data[match[2]:match[3]])
			if strings.HasPrefix(module, "node:") || strings.HasPrefix(module, "bun:") || module == "bun" {
				continue
			}
			if strings.HasPrefix(module, "./") && !strings.Contains(module[2:], "/") {
				continue
			}
			line := bytes.Count(data[:match[0]], []byte{'\n'}) + 1
			failures = append(failures, fmt.Errorf("%s:%d: imports %q; service skills stay copyable on their own, so use node:/bun: built-ins or a file in the same directory", path, line, module))
		}
	}
	return failures
}

func generatedLocaleArtifacts(t tree) []error {
	var failures []error
	for _, path := range t.paths {
		if base := filepath.Base(path); base == "locale-data.js" || base == "FennecEnglish.swift" {
			failures = append(failures, fmt.Errorf("%s: packaging generates this from %s into the build directory; delete it from source control", path, catalogPath))
		}
	}
	return failures
}

var uninstallEntry = regexp.MustCompile(`(?i)uninstall|delete[_ -]?cloud[_ -]?computer`)

// The production menu bar, Settings, Account and Sessions UI never offer to
// uninstall Fennec or delete the cloud computer; `fen uninstall` and
// `fen cloud` stay internal test-preparation CLI tools.
func productionUIUninstall(t tree) []error {
	var failures []error
	for _, path := range t.paths {
		ext := filepath.Ext(path)
		ui := strings.HasPrefix(path, "native/macos/UI/") && (ext == ".js" || ext == ".html")
		native := filepath.Dir(path) == "native/macos" && ext == ".swift"
		if !ui && !native {
			continue
		}
		data, err := t.read(path)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, loc := range uninstallEntry.FindAllIndex(data, -1) {
			line := bytes.Count(data[:loc[0]], []byte{'\n'}) + 1
			failures = append(failures, fmt.Errorf("%s:%d: %q in production UI; uninstall and cloud-computer deletion stay internal CLI tools (`fen uninstall`, `fen cloud`)", path, line, data[loc[0]:loc[1]]))
		}
	}
	return failures
}

var permissionSelect = regexp.MustCompile(`(?s)<select id="permission-mode"[^>]*>(.*?)</select>`)
var optionValue = regexp.MustCompile(`<option value="([^"]*)"`)

func permissionPresets(t tree) []error {
	const path = "native/macos/UI/index.html"
	data, err := t.read(path)
	if err != nil {
		return []error{err}
	}
	match := permissionSelect.FindSubmatch(data)
	if match == nil {
		return []error{fmt.Errorf("%s: missing <select id=\"permission-mode\">; Governance offers its presets in that one compact select", path)}
	}
	var values []string
	for _, option := range optionValue.FindAllSubmatch(match[1], -1) {
		values = append(values, string(option[1]))
	}
	if strings.Join(values, ",") != "ask,auto,full" {
		return []error{fmt.Errorf("%s: permission-mode offers %v; Governance has exactly Ask for approval (ask), Approve for me (auto) and Full access (full), persisted as permission_mode", path, values)}
	}
	return nil
}

func gitFiles() ([]string, error) {
	out, err := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, path := range strings.Split(string(out), "\x00") {
		if path == "" {
			continue
		}
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

func main() {
	paths, err := gitFiles()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	t := tree{paths: paths, read: os.ReadFile}
	var failures []error
	for _, c := range checks {
		for _, err := range c.run(t) {
			failures = append(failures, fmt.Errorf("[%s] %w", c.name, err))
		}
	}
	// AGENT_RULES_COMMITS (A..B) also checks the pushed commits; CI sets it to
	// the push's range, and an all-zero or empty start means no range.
	if spec := os.Getenv("AGENT_RULES_COMMITS"); spec != "" && !strings.HasPrefix(spec, "0000000") && !strings.HasPrefix(spec, "..") {
		commits, err := commitsIn(spec)
		if err != nil {
			failures = append(failures, err)
		}
		for _, err := range fixCommitsWithoutTests(commits) {
			failures = append(failures, fmt.Errorf("[fix-commits-carry-tests] %w", err))
		}
	}
	if len(failures) != 0 {
		fmt.Fprintln(os.Stderr, errors.Join(failures...))
		os.Exit(1)
	}
	fmt.Printf("PASS %d agent rules\n", len(checks))
}

var subprocessImport = regexp.MustCompile(`"os/exec"`)

// Auto-review calls the Responses API in-process; `codex exec` costs seconds
// of cold start and cannot send the reviewer header.
func guardianNoSubprocess(t tree) []error {
	var failures []error
	for _, path := range t.paths {
		if !strings.HasPrefix(path, "internal/guardian/") || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			continue
		}
		data, err := t.read(path)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if loc := subprocessImport.FindIndex(data); loc != nil {
			line := bytes.Count(data[:loc[0]], []byte{'\n'}) + 1
			failures = append(failures, fmt.Errorf("%s:%d: imports %s; auto-review must call the Responses API directly (POST .../codex/responses with x-codex-guardian: reviewer), never shell out to `codex exec`", path, line, data[loc[0]:loc[1]]))
		}
	}
	return failures
}
