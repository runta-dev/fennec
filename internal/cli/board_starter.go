package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"fennec/internal/localization"
	uiassets "fennec/native/macos/UI"
)

// starterProjectCopy is the name and description of the project a new board starts
// with (THI-177), in the language the Fennec window shows.
func starterProjectCopy(home string) (name, description string) {
	catalog, err := localization.Decode(uiassets.Translations)
	if err != nil {
		return "My tasks", "Send what you need here. Agents take it in turn and reply to you."
	}
	language := starterProjectLanguage(home)
	return catalog.Text("desktop.starter_project_name", language), catalog.Text("desktop.starter_project_description", language)
}

// starterProjectLanguage follows the app's language setting (settings.json,
// shared by the menu bar and the Desktop window since FEN-588), then the
// system's first preferred language, as DesktopWindow.swift passes it. The
// Desktop window's copy is English or Simplified Chinese.
func starterProjectLanguage(home string) string {
	var prefs struct {
		Language string `json:"language"`
	}
	if raw, err := os.ReadFile(filepath.Join(home, ".config/fennec/settings.json")); err == nil && json.Unmarshal(raw, &prefs) == nil && validAppLanguage(prefs.Language) && prefs.Language != "system" {
		if strings.HasPrefix(prefs.Language, "zh") {
			return "zh-CN"
		}
		return "en-US"
	}
	language := systemPreferredLanguage()
	if strings.HasPrefix(strings.ToLower(language), "zh") {
		return "zh-CN"
	}
	return "en-US"
}
