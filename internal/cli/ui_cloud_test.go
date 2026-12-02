package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestComputersPageOmitsMultiCloudManagement(t *testing.T) {
	root := "../../native/macos/UI"
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	index := read(filepath.Join(root, "index.html"))
	sources := map[string]string{"index.html": index}
	for _, match := range regexp.MustCompile(`<script src="([^"]+)"`).FindAllStringSubmatch(index, -1) {
		if match[1] != "locale-data.js" {
			sources[match[1]] = read(filepath.Join(root, match[1]))
		}
	}
	sources["desktop preferences"] = read("../../desktop/src/app_preferences.rs")
	sources["native bridge"] = read("../../native/macos/Fennec.swift")
	for name, source := range sources {
		for _, forbidden := range []string{
			"cloud-computers-card", "cloud-create-dialog", "cloud-remove-dialog",
			"desktop-cloud-new-btn", "cloud_active_badge", "cloud_new_button",
			"cloud_switch_button", "cloud_remove_confirm", "cloud.computers.",
		} {
			if strings.Contains(source, forbidden) {
				t.Errorf("%s exposes multi-cloud management: %s", name, forbidden)
			}
		}
	}
	for name, required := range map[string]string{
		"index.html":          `id="computers"`,
		"panel.js":            "runtime-metrics-card",
		"tailnet.js":          "tailnet-card",
		"desktop preferences": "archive-export-row",
	} {
		if !strings.Contains(sources[name], required) {
			t.Errorf("%s must retain %s", name, required)
		}
	}
}

func TestProductionUIHidesInternalTeardownControls(t *testing.T) {
	if _, err := os.Stat("../../native/macos/UI/cloud-computer.js"); !os.IsNotExist(err) {
		t.Fatalf("internal cloud deletion UI script must not ship in production UI: %v", err)
	}
	files := []string{
		"../../native/macos/UI/index.html",
		"../../native/macos/UI/panel.js",
		"../../native/macos/Fennec.swift",
	}
	forbidden := []string{
		"cloud-computer.js",
		"cloud-delete",
		"cloud.delete",
		"ui.cloud_delete_title",
		"ui.cloud_manage",
		"uninstall-dialog",
		"uninstall.execute",
	}
	for _, path := range files {
		data, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		for _, token := range forbidden {
			if strings.Contains(text, token) {
				t.Fatalf("%s exposes internal teardown token %q in production UI", path, token)
			}
		}
	}
}
