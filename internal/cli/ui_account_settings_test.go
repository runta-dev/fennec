package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// FEN-588: Sign out is a visible button in the panel's Account tab, labelled
// from the catalog (so it follows the app's language), next to the account
// name's menu entry.
func TestAccountTabHasSignOut(t *testing.T) {
	html, err := os.ReadFile(filepath.Join("..", "..", "native/macos/UI/index.html"))
	if err != nil {
		t.Fatal(err)
	}
	account := regexp.MustCompile(`<section id="account"[^>]*>.*?</section>`).FindString(string(html))
	if !strings.Contains(account, `id="account-sign-out"`) || !strings.Contains(account, `data-i18n="ui.sign_out"`) {
		t.Fatalf("Account tab has no Sign out button: %s", account)
	}
	if !strings.Contains(string(html), `id="logout"`) {
		t.Fatal("the account name's Sign out entry is gone")
	}
	panel, err := os.ReadFile(filepath.Join("..", "..", "native/macos/UI/panel.js"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"#account-sign-out').onclick", "#account-sign-out').hidden = false", "#account-sign-out').hidden = true", "#account-sign-out span"} {
		if !strings.Contains(string(panel), want) {
			t.Errorf("panel.js lacks %q", want)
		}
	}
	css, err := os.ReadFile(filepath.Join("..", "..", "native/macos/UI/panel.css"))
	if err != nil {
		t.Fatal(err)
	}
	rule := regexp.MustCompile(`\.account-sign-out\{[^}]*\}`).FindString(string(css))
	if !strings.Contains(rule, "border:0") || !strings.Contains(rule, "background:transparent") || !strings.Contains(string(css), ".account-sign-out:hover") {
		t.Fatalf("Sign out is not a borderless secondary button with hover: %s", rule)
	}
	var catalog struct {
		Messages map[string]map[string]string `json:"messages"`
	}
	raw, _ := os.ReadFile(filepath.Join("..", "..", "native/macos/UI/translations.json"))
	if json.Unmarshal(raw, &catalog) != nil || catalog.Messages["ui.sign_out"]["en-US"] != "Sign out" || catalog.Messages["ui.sign_out"]["zh-CN"] == "" {
		t.Fatal("ui.sign_out copy missing")
	}
}

func TestPanelLanguageReadFailureDefaultsToEnglish(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "native/macos/UI/locale.js"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	start, end := strings.Index(source, "const supportedLanguages"), strings.Index(source, "const textSources")
	if start < 0 || end <= start {
		t.Fatal("language setup unavailable")
	}
	script := `const assert=require('node:assert/strict');
for(const system of [undefined,null,'',42,{},'fr-FR','zh???','zh--CN','zh_CN.UTF-8','zhong','zh-']){
globalThis.FennecSystemLanguage=system;
Object.defineProperty(globalThis,'navigator',{value:{language:'zh-CN',languages:['zh-CN']},configurable:true});
globalThis.localStorage={getItem:()=>{throw new Error('storage unavailable')}};
const languageSelect={value:''};
` + source[start:end] + `
assert.equal(language,'en-US',JSON.stringify(system));
assert.equal(languageSetting,'system');
}`
	if output, err := exec.Command("node", "-e", script).CombinedOutput(); err != nil {
		t.Fatalf("language fallback check: %v %s", err, output)
	}
}

func TestPanelMissingTranslationFallsBackToEnglish(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "native/macos/UI/locale.js"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	start, end := strings.Index(source, "function messageText("), strings.Index(source, "function uiCopy(")
	if start < 0 || end <= start {
		t.Fatal("message lookup unavailable")
	}
	script := `const assert=require('node:assert/strict');const messages={test:{'en-US':'English','zh-CN':'Chinese'}};` + source[start:end] + `
assert.equal(messageText('test','zh-TW'),'English');
assert.equal(messageText('test','unknown'),'English');
assert.equal(messageText('test','zh-CN'),'Chinese');`
	if output, err := exec.Command("node", "-e", script).CombinedOutput(); err != nil {
		t.Fatalf("translation fallback check: %v %s", err, output)
	}
}

// FEN-588: the panel's language setting can follow the system (the default),
// and that is what it shows and what a new install imports.
func TestPanelLanguageSettingFollowsSystem(t *testing.T) {
	html, err := os.ReadFile(filepath.Join("..", "..", "native/macos/UI/index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), `<select id="language"><option value="system" data-i18n="ui.system">`) {
		t.Fatal("language menu has no System option first")
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "native/macos/UI/locale.js"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	start, end := strings.Index(source, "const supportedLanguages"), strings.Index(source, "const textSources")
	if start < 0 || end <= start {
		t.Fatal("language setup unavailable")
	}
	script := `const out=[];for(const [saved,system] of [[null,'ja-JP'],['system','zh-Hans-CN'],['ko','en-US'],['fr','en-GB'],[null,'en-US'],[null,'zh-Hans-CN'],[null,'fr-FR'],['zh-CN','en-US']]){
globalThis.FennecSystemLanguage=system;
Object.defineProperty(globalThis,'navigator',{value:{language:'zh-CN',languages:['zh-CN']},configurable:true});
globalThis.localStorage={getItem:()=>saved};
const languageSelect={value:''};
` + source[start:end] + `
out.push([languageSetting,language,languageSelect.value]);}
process.stdout.write(JSON.stringify(out));`
	output, err := exec.Command("node", "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("language check: %v %s", err, output)
	}
	var got [][]string
	if json.Unmarshal(output, &got) != nil {
		t.Fatalf("invalid result %s", output)
	}
	want := [][]string{{"system", "ja", "system"}, {"system", "zh-CN", "system"}, {"ko", "ko", "ko"}, {"system", "en-GB", "system"}, {"system", "en-US", "system"}, {"system", "zh-CN", "system"}, {"system", "en-US", "system"}, {"zh-CN", "zh-CN", "zh-CN"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
