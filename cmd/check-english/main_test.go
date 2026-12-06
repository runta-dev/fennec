package main

import (
	"fennec/internal/localization"
	"strings"
	"testing"
)

func TestSourceLanguageReportsAllViolations(t *testing.T) {
	for _, fixture := range []struct {
		path   string
		source string
		lines  []string
	}{
		{"docs/developer.md", "中文\nEnglish\n日本語\n", []string{":1:", ":3:"}},
		{"internal/cli/fen_sessions_test.go", "package fixture\n// 中文\nvar title = \"中文\"\n// 日本語\n", []string{":2:", ":4:"}},
		{"ios/FennecTests/FennecTests.swift", "// 中文\nlet title = \"中文\"\n/* 日本語 */\n", []string{":1:", ":3:"}},
	} {
		t.Run(fixture.path, func(t *testing.T) {
			err := sourceLanguage(fixture.path, []byte(fixture.source))
			if err == nil {
				t.Fatal("non-English source accepted")
			}
			if got := strings.Count(err.Error(), "\n") + 1; got != len(fixture.lines) {
				t.Fatalf("got %d diagnostics: %v", got, err)
			}
			for _, line := range fixture.lines {
				if !strings.Contains(err.Error(), fixture.path+line) {
					t.Fatalf("missing diagnostic at %s%s: %v", fixture.path, line, err)
				}
			}
			for _, word := range []string{"中文", "日本語"} {
				if !strings.Contains(err.Error(), word) {
					t.Fatalf("missing rejected word %q in diagnostic: %v", word, err)
				}
			}
		})
	}
}

func TestSourceLanguagePolicy(t *testing.T) {
	for _, path := range []string{"AGENTS.md", "TODO.md", "app.swift", "app.js"} {
		if sourceLanguage(path, []byte("// 中文注释")) == nil {
			t.Fatal("unlocalized source accepted", path)
		}
	}
	if err := sourceLanguage("native/macos/UI/translations.json", []byte(`{"zh-CN":"中文"}`)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"internal/cli/fen_sessions_test.go", "internal/board/title_test.go"} {
		if err := sourceLanguage(path, []byte("package fixture\nvar title = \"中文标题\"\n")); err != nil {
			t.Fatal(err)
		}
		if sourceLanguage(path, []byte("package fixture\n// 中文注释\nvar title = \"中文标题\"\n")) == nil {
			t.Fatal("fixture exception allowed non-English comments", path)
		}
	}
}

// Four of nine agent runs fixing FEN-888 wrote a Chinese regression fixture
// into a new test file and failed check-english for not registering it.
func TestGoTestStringLiteralsNeedNoRegistration(t *testing.T) {
	const path = "internal/board/new_fixture_test.go"
	if fixtures[path] != "" {
		t.Fatal("fixture unexpectedly registered")
	}
	if err := sourceLanguage(path, []byte("package board\nvar failure = strings.Repeat(\"巡检\", 150)\n")); err != nil {
		t.Fatal(err)
	}
	if err := sourceLanguage(path, []byte("package board\n// 巡检\n")); err == nil || !strings.Contains(err.Error(), "write it in English") {
		t.Fatalf("Chinese comment in a test accepted: %v", err)
	}
	if err := sourceLanguage("internal/board/fix.go", []byte("package board\nvar failure = \"巡检\"\n")); err == nil || !strings.Contains(err.Error(), "translations.json") {
		t.Fatalf("Chinese literal outside a test accepted: %v", err)
	}
}

func TestUnknownMessageReferenceFails(t *testing.T) {
	c := localization.Catalog{Version: 1, Messages: map[string]map[string]string{"ui.retry": {"en-US": "Retry"}}}
	if references("ios/Fennec/Views/SettingsViews.swift", []byte(`Text(L10n.text("ios.missing"))`), c) == nil {
		t.Fatal("missing iOS key accepted")
	}
	if references("native/macos/UI/panel.js", []byte(`button.textContent='[[i18n:ui.missing]]'`), c) == nil {
		t.Fatal("missing key accepted")
	}
	if err := references("native/macos/UI/index.html", []byte(`<button data-i18n="ui.retry">Retry</button>`), c); err != nil {
		t.Fatal(err)
	}
	desktopCatalog := localization.Catalog{Version: 1, Messages: map[string]map[string]string{
		"desktop.usages": {"en-US": "Usages", "zh-CN": "用量"},
	}}
	if references("desktop/src/app/usage_panel.rs", []byte(`.child(t("usage_missing"))`), desktopCatalog) == nil {
		t.Fatal("missing desktop key accepted")
	}
	if err := references("desktop/src/app/usage_panel.rs", []byte(`.child(t("usages"))`), desktopCatalog); err != nil {
		t.Fatal(err)
	}
}

func TestUsageTranslationsCompleteness(t *testing.T) {
	good := localization.Catalog{Version: 1, Messages: map[string]map[string]string{
		"desktop.usages":           {"en-US": "Usages", "zh-CN": "用量"},
		"desktop.usage_unreadable": {"en-US": "Unavailable", "zh-CN": "不可用"},
	}}
	if err := usageTranslations(good); err != nil {
		t.Fatal(err)
	}
	unlocalized := localization.Catalog{Version: 1, Messages: map[string]map[string]string{
		"desktop.usages": {"en-US": "Usages", "zh-CN": "Usages"},
	}}
	if usageTranslations(unlocalized) == nil {
		t.Fatal("unlocalized zh-CN usage copy accepted")
	}
	missing := localization.Catalog{Version: 1, Messages: map[string]map[string]string{
		"desktop.usage_unreadable": {"en-US": "Unavailable"},
	}}
	if usageTranslations(missing) == nil {
		t.Fatal("missing zh-CN usage copy accepted")
	}
}

func TestMenubarTranslationsCompleteness(t *testing.T) {
	good := localization.Catalog{Version: 1, Messages: map[string]map[string]string{
		"ui.settings": {
			"en-US": "Settings",
			"zh-CN": "设置",
			"zh-TW": "設定",
			"ja":    "設定",
			"ko":    "설정",
		},
		"installation.install_here": {
			"en-US": "Install Here",
			"zh-CN": "安装到此处",
			"zh-TW": "安裝到此處",
			"ja":    "ここにインストール",
			"ko":    "여기에 설치",
		},
		"desktop.only_en": {
			"en-US": "Desktop only",
		},
	}}
	if err := menubarTranslations(good); err != nil {
		t.Fatal(err)
	}
	for _, missingLocale := range []string{"zh-CN", "zh-TW", "ja", "ko"} {
		row := map[string]string{
			"en-US": "Install Here",
			"zh-CN": "安装到此处",
			"zh-TW": "安裝到此處",
			"ja":    "ここにインストール",
			"ko":    "여기에 설치",
		}
		delete(row, missingLocale)
		bad := localization.Catalog{Version: 1, Messages: map[string]map[string]string{
			"installation.install_here": row,
		}}
		if menubarTranslations(bad) == nil {
			t.Fatalf("missing %s menubar translation accepted", missingLocale)
		}
	}
}

func TestLocalizedReadmeDoesNotExemptOtherDocumentation(t *testing.T) {
	links := []byte(`<a href="docs/README_ZH.md" lang="zh-CN">简体中文</a> · <a href="docs/README_ZH_TW.md" lang="zh-TW">繁體中文</a> · <a href="docs/README_JA.md" lang="ja">日本語</a> · <a href="docs/README_KO.md" lang="ko">한국어</a>`)
	if err := sourceLanguage("README.md", links); err != nil {
		t.Fatal("native language selector rejected", err)
	}
	for _, path := range []string{"docs/README_ZH.md", "docs/README_ZH_TW.md", "docs/README_JA.md", "docs/README_KO.md"} {
		if err := sourceLanguage(path, []byte("# 认识 Fennec\n日本語ガイド\n한국어 가이드")); err != nil {
			t.Fatal("translated user guide rejected", path, err)
		}
	}
	for _, path := range []string{"AGENTS.md", "docs/developer.md", "docs/README_ZH.go"} {
		if sourceLanguage(path, links) == nil {
			t.Fatal("selector exemption escaped the README", path)
		}
	}
	if sourceLanguage("README.md", append(links, []byte("\n其他中文正文")...)) == nil {
		t.Fatal("selector exemption allowed translated English README prose")
	}
}

func TestSwiftUnicodeFixturePolicy(t *testing.T) {
	const path = "ios/FennecTests/FennecTests.swift"
	if err := sourceLanguage(path, []byte("let title = \"中文标题\"\n")); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"// 中文注释\n", "/* 中文注释 */\n", "let 中文 = 1\n"} {
		if sourceLanguage(path, []byte(source)) == nil {
			t.Fatal("fixture allowed non-English code/comment")
		}
	}
}

func TestMonitorTranslationsPolicy(t *testing.T) {
	good := localization.Catalog{Version: 1, Messages: map[string]map[string]string{
		"desktop.ingestions":   {"en-US": "Monitors", "en-GB": "Monitors", "zh-CN": "监控"},
		"desktop.routine_open": {"en-US": "View monitor", "zh-CN": "查看监控"},
	}}
	if err := monitorTranslations(good); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []localization.Catalog{
		{Version: 1, Messages: map[string]map[string]string{"desktop.ingestions": {"en-US": "Routines", "zh-CN": "监控"}}},
		{Version: 1, Messages: map[string]map[string]string{"desktop.ingestions": {"en-US": "Monitors", "zh-CN": "例行任务"}}},
		{Version: 1, Messages: map[string]map[string]string{"desktop.routine_open": {"en-US": "View routine", "zh-CN": "查看监控"}}},
		{Version: 1, Messages: map[string]map[string]string{"desktop.ingestion_quiet": {"en-US": "All good", "zh-CN": "例行检查都正常"}}},
	} {
		if monitorTranslations(bad) == nil {
			t.Fatalf("legacy routine terminology accepted: %+v", bad.Messages)
		}
	}
}

func TestEscapedCJKLiterals(t *testing.T) {
	for _, tc := range []struct{ path, source, want string }{
		{"internal/wrapped/card.go", "package p\nconst badge = \"\\u957f\\u6587\\u6d3e\"\n", "长文派"},
		{"internal/wrapped/card.go", "package p\nconst ch = '\\U00004e2d'\n", "中"},
		{"website/app/page.tsx", "const s = '\\u957f\\u6587\\u6d3e';\n", "长文派"},
		{"native/macos/UI/panel.js", "const s = `\\u{4e2d}`;\n", "中"},
		{"ios/Fennec/App.swift", "let s = \"\\u{957f}\\u{6587}\\u{6d3e}\"\n", "长文派"},
	} {
		if err := sourceLanguage(tc.path, []byte(tc.source)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("sourceLanguage(%s) = %v, want %q", tc.path, err, tc.want)
		}
	}
	if err := sourceLanguage("internal/wrapped/card.go", []byte("package p\nconst ok = \"\\\\u4e2d\"\nconst raw = `\\u4e2d`\n")); err != nil {
		t.Fatalf("non-escape literal rejected: %v", err)
	}
	if err := sourceLanguage("internal/wrapped/persona_test.go", []byte("package wrapped\nconst s = \"\\u4fee\\u590d\"\n")); err != nil {
		t.Fatalf("exempt fixture rejected: %v", err)
	}
}
