// check-english enforces English source/docs while retaining explicit Unicode
// fixtures and validating every static UI message reference against the catalog.
package main

import (
	"bytes"
	"errors"
	"fennec/internal/localization"
	"fmt"
	"go/scanner"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

var fixtures = map[string]string{
	"scripts/thread-metrics.py":                        "patterns that match Chinese thread messages (FEN-815)",
	"internal/board/action_entry.go":                   "multilingual login intent detection (FEN-703)",
	"internal/board/action_entry_test.go":              "multilingual login request fixtures (FEN-703)",
	"internal/board/external_history_test.go":          "multilingual external-history formatting fixtures (FEN-795, FEN-818)",
	"internal/board/fix_title_test.go":                 "multibyte monitor fix titles cut on UTF-8 boundaries (FEN-888)",
	"internal/agents/owner/action_entry_test.go":       "worker-to-owner language handoff fixtures (FEN-703)",
	"desktop/src/app/main_channel/forms_tests.rs":      "multilingual message form wrapping fixtures (FEN-556)",
	"ios/Fennec/Projects/MessageFormView.swift":        "debug-only multilingual message form wrapping fixture (FEN-556)",
	"ios/FennecUITests/MessageFormUITests.swift":       "localized form placeholder assertions (FEN-556)",
	"ios/FennecUITests/NewProjectUITests.swift":        "localized new project menu assertions (FEN-622)",
	"ios/FennecUITests/ProjectHomeSupport.swift":       "localized Account and Sign out labels in the shared sign-out step (FEN-828)",
	"desktop/src/app/agenda.rs":                        "legacy Chinese AGENDA.md section heading parser (FEN-557)",
	"desktop/src/app/agenda_live_tests.rs":             "multilingual agenda wrapping fixtures",
	"desktop/src/app/preview_focus_tests.rs":           "CJK text typed into the composer after previews close (FEN-867)",
	"ios/Fennec/Projects/ProjectModels.swift":          "legacy Chinese AGENDA.md section heading parser (FEN-557)",
	"ios/FennecTests/AgendaTests.swift":                "multilingual roadmap section heading fixtures (FEN-557)",
	"ios/FennecUITests/RoadmapUITests.swift":           "localized OKR section assertions (FEN-814)",
	"desktop/src/terminal/drag_paths.rs":               "upstream herdr-app multilingual path fixtures",
	"desktop/src/terminal.rs":                          "upstream herdr-app multilingual shaping fixtures",
	"desktop/src/vt.rs":                                "upstream herdr-app multilingual terminal fixtures",
	"desktop/src/links.rs":                             "upstream herdr-app multilingual file URL fixture",
	"desktop/src/app/thread_refs.rs":                   "Chinese list separators and unit words in request references",
	"internal/board/refs.go":                           "Chinese list separators and unit words in request references",
	"internal/board/mac_wait_text.go":                  "Mac wait notices sent to Chinese threads (FEN-830)",
	"internal/board/mac_wait_test.go":                  "Chinese Mac wait notice assertions (FEN-830)",
	"internal/board/push_test.go":                      "Chinese Mac wait push assertions (FEN-830)",
	"website/deploy/push.test.js":                      "Chinese push payload fixture (FEN-830)",
	"scripts/qa/ios-push.sh":                           "Chinese push sent in simulator acceptance (FEN-830)",
	"scripts/nightly-bisect/messages_zh.go":            "nightly failure messages sent back to Chinese threads (FEN-817)",
	"internal/wrapped/longform_test.go":                "CJK unit counting and Long-form writer badge fixtures",
	"internal/board/links_test.go":                     "multilingual request reference fixtures",
	"desktop/src/app/card_preview.rs":                  "multilingual request card preview fixtures",
	"desktop/src/app/main_channel/proposal.rs":         "Chinese watcher card copy fixtures",
	"internal/board/title_test.go":                     "multilingual session title fixtures",
	"internal/board/thread_search_test.go":             "multilingual thread search fixtures",
	"internal/board/watchers_test.go":                  "multilingual watcher proposal reasons",
	"internal/agents/owner/threads_test.go":            "multilingual thread search fixtures",
	"internal/threadscheduler/scheduler_test.go":       "multilingual request text fixtures",
	"internal/transcript/transcript_test.go":           "multilingual user messages in agent transcripts",
	"ios/FennecTests/FennecTests.swift":                "multilingual chat preview and Markdown fixtures",
	"ios/FennecUITests/ScreenTourUITests.swift":        "Unicode user-authored session titles in UI screenshots",
	"internal/browserterminal/server_test.go":          "terminal UTF-8 output",
	"internal/cli/fen_sessions_test.go":                "Unicode titles and truncation",
	"internal/cli/ui_copy_test.go":                     "locale punctuation and Unicode translation fixtures",
	"internal/localssh/alias_test.go":                  "non-ASCII device aliases",
	"internal/setup/migrate_test.go":                   "credential JSON Unicode round trips",
	"internal/localization/catalog_test.go":            "translation catalog fixtures",
	"internal/localization/native_test.go":             "native locale and fallback fixtures",
	"internal/predict/engine_test.go":                  "wide CJK input typed into composers",
	"internal/predict/keys_test.go":                    "UTF-8 key decoding",
	"internal/predict/wrap_test.go":                    "wide-character wrapping",
	"cmd/check-english/main_test.go":                   "language-policy fixtures",
	"scripts/tests/session-status.cjs":                 "Unicode user-authored session titles",
	"scripts/tests/terminal-bridge.cjs":                "UTF-8 split across terminal frames",
	"internal/agents/owner/watchreview.go":             "Chinese question words for spotting a repeated question (FEN-442)",
	"internal/agents/owner/agenda.go":                  "Chinese agenda headings it reads and the card's list headings in the person's language (FEN-471)",
	"internal/agents/owner/agenda_test.go":             "multilingual agenda and agenda cards (FEN-471)",
	"internal/agents/owner/agenda_align.go":            "Chinese agenda headings it reads and the person's word for a number still to measure (FEN-475)",
	"internal/agents/owner/agenda_align_test.go":       "multilingual agendas and metrics cards (FEN-475)",
	"internal/board/agenda_format.go":                  "the agenda's section titles in Chinese, which it writes and reads (FEN-484)",
	"internal/board/agenda_format_test.go":             "Chinese agendas (FEN-484)",
	"internal/agents/owner/agenda_format_test.go":      "Chinese agenda sections and items (FEN-484)",
	"internal/agents/owner/demand_scan.go":             "Chinese words agents and the person use for loose ends, blocks and recurring trouble (FEN-451)",
	"internal/threadscheduler/patrol_outcomes.go":      "Chinese progress and stuck words in an agent's answer to a nudge (FEN-442)",
	"internal/agents/owner/watchreview_test.go":        "multilingual repeated questions (FEN-442)",
	"internal/board/watcher_ledger_test.go":            "multilingual thread titles (FEN-442)",
	"internal/threadscheduler/patrol_outcomes_test.go": "multilingual agent replies (FEN-442)",
	"internal/agents/owner/demand_test.go":             "multilingual agent reports and proposals (FEN-451)",
	"internal/agents/owner/runner.go":                  "Chinese words the person uses, quoted in the owner agent's prompt",
	"internal/agents/owner/prompt.go":                  "Existing localized examples moved from the owner system prompt (FEN-525)",
	"internal/agents/owner/watchers.go":                "Chinese trigger name quoted in the watcher tool description",
	"internal/board/knowledge_edit.go":                 "Chinese sentence punctuation trimmed from knowledge entries",
	"internal/agents/owner/events_test.go":             "multilingual channel messages",
	"internal/agents/owner/ingestions_test.go":         "Chinese words a review list must not show",
	"internal/agents/owner/knowledge_test.go":          "multilingual knowledge edit reasons",
	"internal/board/knowledge_edit_test.go":            "multilingual knowledge entries",
	"internal/board/main_reviews_test.go":              "multilingual review replies",
	"desktop/src/mermaid.rs":                           "Chinese diagram labels in rendering tests (FEN-396)",
	"internal/board/trigger_test.go":                   "multi-byte script text for the trigger detail truncation test",
}

// Only the explicit documentation selector may use native language labels in
// the English README. Other prose and developer documentation stay English.
var readmeLanguageLink = regexp.MustCompile(`<a href="docs/README_[A-Z_]+\.md" lang="[a-zA-Z-]+">[^<\r\n]*</a>`)

var localizedReadmes = map[string]bool{
	"docs/README_ZH.md":    true,
	"docs/README_ZH_TW.md": true,
	"docs/README_JA.md":    true,
	"docs/README_KO.md":    true,
	"docs/README_ES.md":    true,
	"docs/README_FR.md":    true,
	"docs/README_DE.md":    true,
	"docs/README_PT.md":    true,
	"docs/README_RU.md":    true,
}

func sourceLanguage(path string, data []byte) error {
	var failures []error
	// Vendored upstream source retains its original copy and Unicode tests.
	if strings.HasPrefix(path, "desktop/vendor/") {
		return nil
	}
	if path == "native/macos/UI/translations.json" || localizedReadmes[path] || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil
	}
	// Recorded terminal sessions (agents' screens, including Chinese typed
	// through an input method) for the predictive echo replay tests.
	if strings.HasPrefix(path, "internal/predict/testdata/traces/") {
		return nil
	}
	// The iPhone design mockup shows projects with user-written (Chinese)
	// request titles and messages as sample content.
	if path == "ios/DESIGN.html" {
		return nil
	}
	// OKR view design mockups (FEN-856, FEN-866) show real Chinese AGENDA.md sample content.
	if strings.HasPrefix(path, "design/okr-view/") && strings.HasSuffix(path, ".html") {
		return nil
	}
	if path == "README.md" {
		data = readmeLanguageLink.ReplaceAll(data, nil)
	}
	if fixtures[path] != "" {
		if filepath.Ext(path) == ".go" {
			var s scanner.Scanner
			fset := token.NewFileSet()
			f := fset.AddFile(path, -1, len(data))
			s.Init(f, data, nil, scanner.ScanComments)
			for {
				pos, kind, literal := s.Scan()
				if kind == token.EOF {
					break
				}
				if kind != token.STRING && kind != token.CHAR && strings.IndexFunc(literal, localization.IsCJK) >= 0 {
					failures = append(failures, fmt.Errorf("%s: non-English code/comment outside a Unicode fixture (found %q)", fset.Position(pos), cjkSnippet(literal)))
				}
			}
			return errors.Join(failures...)
		}
		// CJS and Swift fixtures may contain Unicode strings, but their code/comments remain English.
		for i := 0; i < len(data); i++ {
			if bytes.HasPrefix(data[i:], []byte("//")) || bytes.HasPrefix(data[i:], []byte("/*")) {
				end := len(data)
				if data[i+1] == '/' {
					if n := bytes.IndexByte(data[i:], '\n'); n >= 0 {
						end = i + n
					}
				} else if n := bytes.Index(data[i+2:], []byte("*/")); n >= 0 {
					end = i + 2 + n + 2
				}
				if strings.IndexFunc(string(data[i:end]), localization.IsCJK) >= 0 {
					failures = append(failures, fmt.Errorf("%s:%d: non-English fixture comment (found %q)", path, bytes.Count(data[:i], []byte{'\n'})+1, cjkSnippet(string(data[i:end]))))
				}
				i = end - 1
				continue
			}
			if data[i] == '\'' || data[i] == '"' || data[i] == '`' {
				q := data[i]
				i++
				for i < len(data) {
					if data[i] == '\\' {
						i += 2
						continue
					}
					if data[i] == q {
						break
					}
					i++
				}
				continue
			}
			if data[i] >= utf8.RuneSelf {
				r, n := utf8.DecodeRune(data[i:])
				if localization.IsCJK(r) {
					failures = append(failures, fmt.Errorf("%s:%d: non-English code/comment outside a Unicode fixture (found %q)", path, bytes.Count(data[:i], []byte{'\n'})+1, cjkSnippet(string(data[i:]))))
				}
				i += n - 1
			}
		}
		return errors.Join(failures...)
	}
	for index, line := range bytes.Split(data, []byte{'\n'}) {
		if strings.IndexFunc(string(line), localization.IsCJK) >= 0 {
			failures = append(failures, fmt.Errorf("%s:%d: move translated copy to the catalog or write source/documentation in English (found %q)", path, index+1, cjkSnippet(string(line))))
		}
	}
	return errors.Join(failures...)
}

func cjkSnippet(s string) string {
	idx := strings.IndexFunc(s, localization.IsCJK)
	if idx < 0 {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, r := range s[idx:] {
		if r == '\n' || r == '\r' || count >= 32 {
			break
		}
		if !localization.IsCJK(r) && count > 0 {
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}

var referencePatterns = []*regexp.Regexp{
	regexp.MustCompile(`L10n\.text\("([a-zA-Z][a-zA-Z0-9_.]*)"`),
	regexp.MustCompile(`\[\[i18n:([a-zA-Z][a-zA-Z0-9_.]*)\]\]`),
	regexp.MustCompile(`data-i18n(?:-(?:aria-label|placeholder|title))?="([a-zA-Z][a-zA-Z0-9_.]*)"`),
	regexp.MustCompile(`setAttribute\(['"]data-i18n['"],\s*['"]([a-zA-Z][a-zA-Z0-9_.]*)['"]\)`),
	regexp.MustCompile(`text\("(installation\.[a-zA-Z0-9_.]+)"\)`),
}

var desktopReferencePattern = regexp.MustCompile(`(?:^|[^a-zA-Z0-9_.:])(?:t|tf)\("([a-zA-Z][a-zA-Z0-9_.]*)"`)

func references(path string, data []byte, c localization.Catalog) error {
	if strings.HasPrefix(path, "desktop/src/") && strings.HasSuffix(path, ".rs") {
		for _, line := range strings.Split(string(data), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") {
				continue
			}
			for _, m := range desktopReferencePattern.FindAllStringSubmatch(line, -1) {
				key := "desktop." + m[1]
				if _, ok := c.Messages[key]; !ok {
					return fmt.Errorf("%s: unknown localization key %s", path, key)
				}
			}
		}
		return nil
	}
	if !strings.HasPrefix(path, "native/macos/") && !strings.HasPrefix(path, "ios/Fennec/") {
		return nil
	}
	keys := []string{}
	for _, pattern := range referencePatterns {
		for _, m := range pattern.FindAllSubmatch(data, -1) {
			keys = append(keys, string(m[1]))
		}
	}
	if strings.HasSuffix(path, ".swift") {
		for _, key := range regexp.MustCompile(`"(permission\.[a-zA-Z0-9_.]+)"`).FindAllSubmatch(data, -1) {
			keys = append(keys, string(key[1]))
		}
	}
	for _, key := range keys {
		if _, ok := c.Messages[key]; !ok {
			return fmt.Errorf("%s: unknown localization key %s", path, key)
		}
	}
	return nil
}
func usageTranslations(c localization.Catalog) error {
	for key, row := range c.Messages {
		if key != "desktop.usages" && key != "desktop.no_usage" && !strings.HasPrefix(key, "desktop.usage_") {
			continue
		}
		en := strings.TrimSpace(row["en-US"])
		zh := strings.TrimSpace(row["zh-CN"])
		if en == "" {
			return fmt.Errorf("native/macos/UI/translations.json: %s missing en-US translation", key)
		}
		if zh == "" {
			return fmt.Errorf("native/macos/UI/translations.json: %s missing zh-CN translation", key)
		}
		if strings.IndexFunc(zh, localization.IsCJK) < 0 {
			return fmt.Errorf("native/macos/UI/translations.json: %s zh-CN translation %q is not localized", key, zh)
		}
	}
	return nil
}

var menubarRequiredLocales = []string{"en-US", "zh-CN", "zh-TW", "ja", "ko"}

func menubarTranslations(c localization.Catalog) error {
	keys := make([]string, 0, len(c.Messages))
	for key := range c.Messages {
		if strings.HasPrefix(key, "ui.") || strings.HasPrefix(key, "installation.") || strings.HasPrefix(key, "permission.") {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var missing []string
	for _, key := range keys {
		row := c.Messages[key]
		for _, locale := range menubarRequiredLocales {
			if strings.TrimSpace(row[locale]) == "" {
				missing = append(missing, fmt.Sprintf("%s[%s]", key, locale))
			}
		}
	}
	if len(missing) > 0 {
		limit := len(missing)
		if limit > 10 {
			limit = 10
		}
		return fmt.Errorf("native/macos/UI/translations.json: missing menubar translations (%d): %s", len(missing), strings.Join(missing[:limit], ", "))
	}
	return nil
}

var routineWordPattern = regexp.MustCompile(`(?i)\broutines?\b`)

func monitorTranslations(c localization.Catalog) error {
	keys := make([]string, 0, len(c.Messages))
	for key := range c.Messages {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if key == "desktop.monitor_routines" {
			continue
		}
		row := c.Messages[key]
		for locale, value := range row {
			if routineWordPattern.MatchString(value) || strings.Contains(value, "\u4f8b\u884c") {
				return fmt.Errorf("native/macos/UI/translations.json: %s[%s] still uses legacy routine terminology: %q", key, locale, value)
			}
		}
	}
	if row, ok := c.Messages["desktop.ingestions"]; ok {
		if row["en-US"] != "Monitors" || row["zh-CN"] != "\u76d1\u63a7" {
			return fmt.Errorf("native/macos/UI/translations.json: desktop.ingestions must be Monitors / \u76d1\u63a7, got %q / %q", row["en-US"], row["zh-CN"])
		}
	}
	return nil
}

func run() error {
	var failures []error
	raw, err := os.ReadFile("native/macos/UI/translations.json")
	if err != nil {
		return err
	}
	catalog, err := localization.Decode(raw)
	if err != nil {
		return err
	}
	if err := usageTranslations(catalog); err != nil {
		failures = append(failures, err)
	}
	if err := menubarTranslations(catalog); err != nil {
		failures = append(failures, err)
	}
	if err := monitorTranslations(catalog); err != nil {
		failures = append(failures, err)
	}
	files, err := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		return err
	}
	for _, path := range strings.Split(string(files), "\x00") {
		if path == "" {
			continue
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if err = sourceLanguage(path, data); err != nil {
			failures = append(failures, err)
		}
		if err = references(path, data, catalog); err != nil {
			failures = append(failures, err)
		}
	}
	if len(failures) != 0 {
		return errors.Join(failures...)
	}
	fmt.Println("PASS English source/docs, localized README, explicit Unicode fixtures, and localization references")
	return nil
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
