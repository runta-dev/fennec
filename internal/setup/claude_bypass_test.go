package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestAcceptClaudeBypassModeKeepsOtherSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(`{"attribution":{"commit":"","pr":""},"theme":"dark"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := AcceptClaudeBypassMode(dir); err != nil {
			t.Fatal(err)
		}
	}
	var got map[string]any
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got["skipDangerousModePermissionPrompt"] != true || got["theme"] != "dark" || got["attribution"] == nil {
		t.Fatalf("settings = %v", got)
	}
}

func TestAcceptClaudeBypassModeCreatesSettingsAndSkipsBrokenFiles(t *testing.T) {
	dir := t.TempDir()
	if err := AcceptClaudeBypassMode(dir); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	if string(b) != "{\n  \"skipDangerousModePermissionPrompt\": true\n}\n" {
		t.Fatalf("new settings = %q", b)
	}
	broken := t.TempDir()
	os.WriteFile(filepath.Join(broken, "settings.json"), []byte("{half"), 0600)
	if err := AcceptClaudeBypassMode(broken); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(broken, "settings.json")); string(b) != "{half" {
		t.Fatalf("broken file rewritten: %q", b)
	}
}
