package main

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
)

func memoryTree(files map[string]string) tree {
	t := tree{read: func(path string) ([]byte, error) {
		if data, ok := files[path]; ok {
			return []byte(data), nil
		}
		return nil, fs.ErrNotExist
	}}
	for path := range files {
		t.paths = append(t.paths, path)
	}
	return t
}

const goodCatalog = `{"version":1,"messages":{"ui.ok":{"en-US":"Choose any model for your cloud agents","zh-CN":"选择模型"}}}`

func TestEachCheckRejectsAViolation(t *testing.T) {
	for _, tc := range []struct {
		check   func(tree) []error
		files   map[string]string
		message string
	}{
		{workflowActionPins, map[string]string{".github/workflows/x.yml": "steps:\n  - uses: actions/checkout@v4\n"}, "pin actions/checkout@v4 to a full 40-character commit SHA"},
		{noNewPython, map[string]string{"scripts/probe.py": "print(1)\n"}, "write tools and tests in Go"},
		{noNewPython, map[string]string{"scripts/run.sh": "python3 -c 'print(1)'\n"}, "implement the logic in Go"},
		{noNewPython, map[string]string{"internal/x/x.go": "const s = \"python3 - <<'EOF'\"\n"}, "implement the logic in Go"},
		{uiCopySentencePeriods, map[string]string{catalogPath: `{"version":1,"messages":{"ui.new":{"en-US":"Sign in again.","zh-CN":"请重新登录。"}}}`}, "ui.new ends with a sentence period in en-US, zh-CN"},
		{uiBoldWeight, map[string]string{"native/macos/UI/panel.css": "b,strong{font-weight:600}.title{font-weight:700}"}, "use font-weight:600"},
		{uiBoldWeight, map[string]string{"native/macos/UI/panel.css": ".title{font-weight:500}"}, "keep the base rule b,strong"},
		{swiftOptionalCallArguments, map[string]string{"native/macos/Bridge.swift": "done?(NSWorkspace.shared.open(url))\n"}, "bind it first"},
		{serviceSkillImports, map[string]string{".agent/skills/x/x.ts": "import { z } from \"zod\";\nimport { a } from \"../y/y.ts\";\n"}, `imports "zod"`},
		{serviceSkillImports, map[string]string{".agent/skills/x/x.ts": "const m = await import(\"../../internal/x\");\n"}, `imports "../../internal/x"`},
		{generatedLocaleArtifacts, map[string]string{"native/macos/UI/locale-data.js": "x"}, "delete it from source control"},
		{productionUIUninstall, map[string]string{"native/macos/UI/index.html": `<button data-i18n="ui.uninstall_fennec">Uninstall Fennec</button>`}, "stay internal CLI tools"},
		{productionUIUninstall, map[string]string{"native/macos/UI/panel.js": `call('cloud.delete', {label: '[[i18n:ui.delete_cloud_computer]]'})`}, "stay internal CLI tools"},
		{guardianNoSubprocess, map[string]string{"internal/guardian/review.go": "package guardian\nimport \"os/exec\"\n"}, "never shell out to `codex exec`"},
		{permissionPresets, map[string]string{"native/macos/UI/index.html": `<select id="permission-mode"><option value="ask">a</option><option value="workspace">w</option><option value="auto">b</option><option value="full">c</option></select>`}, "exactly Ask for approval (ask)"},
	} {
		failures := tc.check(memoryTree(tc.files))
		if failures == nil {
			t.Errorf("%v accepted a violation", tc.files)
			continue
		}
		if err := errors.Join(failures...); !strings.Contains(err.Error(), tc.message) {
			t.Errorf("%v: diagnostic does not name the replacement %q: %v", tc.files, tc.message, err)
		}
	}
}

func TestChecksAcceptConformingSources(t *testing.T) {
	sha := strings.Repeat("a", 40)
	files := map[string]string{
		".github/workflows/x.yml":       "jobs:\n  a:\n    uses: ./.github/workflows/y.yml\n    steps:\n      - uses: actions/setup-go@" + sha + "\n",
		catalogPath:                     goodCatalog,
		"native/macos/UI/panel.css":     "/* note */b,strong,th{font-weight:600}.title{font-weight:500}",
		"native/macos/UI/index.html":    `<select id="permission-mode" hidden><option value="ask">a</option><option value="auto">b</option><option value="full">c</option></select>`,
		"native/macos/Bridge.swift":     "let opened = NSWorkspace.shared.open(url)\ndone?(opened)\n",
		".agent/skills/x/x.ts":          "import { join } from \"node:path\";\nimport { dlopen } from \"bun:ffi\";\nimport { h } from \"./helper.ts\";\n",
		"internal/board/trigger.go":     "const hint = \"python3 check.py\"\n",
		"native/macos/UI/settings.js":   "const label = '[[i18n:ui.sign_out]]';\n",
		"internal/guardian/guardian.go": "package guardian\nimport \"net/http\"\n",
	}
	for _, c := range checks {
		if c.name == "no-new-python" {
			continue
		}
		if failures := c.run(memoryTree(files)); failures != nil {
			t.Errorf("%s rejected conforming sources: %v", c.name, errors.Join(failures...))
		}
	}
}

func TestLegacyListsOnlyShrink(t *testing.T) {
	var someID string
	for id := range legacySentencePeriods {
		someID = id
		break
	}
	catalog := `{"version":1,"messages":{"` + someID + `":{"en-US":"Fixed copy"}}}`
	if err := errors.Join(uiCopySentencePeriods(memoryTree(map[string]string{catalogPath: catalog}))...); err == nil || !strings.Contains(err.Error(), someID+" has no sentence period any more") {
		t.Fatalf("stale period exemption accepted: %v", err)
	}
	if err := errors.Join(noNewPython(memoryTree(map[string]string{}))...); err == nil || !strings.Contains(err.Error(), "scripts/thread-metrics.py: no longer contains Python") {
		t.Fatalf("stale Python exemption accepted: %v", err)
	}
}

// Five of nine agent runs fixing FEN-888 changed internal/board without a
// regression check; the original fix carried one.
func TestFixCommitsCarryTests(t *testing.T) {
	failures := fixCommitsWithoutTests([]commit{
		{hash: "1111111111", subject: "fix(board): keep fix titles within the limit", files: []string{"internal/board/fix.go"}},
		{hash: "2222222222", subject: "Fix tailnet status", files: []string{"internal/cli/control_tailnet.go", "internal/cli/control_tailnet_test.go"}},
		{hash: "3333333333", subject: "fix(ci): repair go vet", body: "No-regression-test: vet itself is the check", files: []string{"cmd/x/main.go"}},
		{hash: "4444444444", subject: "Fix README wording", files: []string{"README.md"}},
		{hash: "5555555555", subject: "Add title helper", files: []string{"internal/board/fix.go"}},
	})
	if len(failures) != 1 || !strings.Contains(failures[0].Error(), "1111111111") || !strings.Contains(failures[0].Error(), "No-regression-test") {
		t.Fatalf("failures = %v", failures)
	}
}

func TestSentencePeriod(t *testing.T) {
	for text, want := range map[string]bool{
		"Sign in again.":      true,
		"请重新登录。":              true,
		"Loading...":          false,
		"Updated to v1.2.3":   false,
		"Open fennec.app now": false,
	} {
		if sentencePeriod(text) != want {
			t.Errorf("sentencePeriod(%q) != %v", text, want)
		}
	}
}
