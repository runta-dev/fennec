package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FEN-1264: importing Codex into a cloud whose Magpie had hidden the codex
// provider left it without models (Providers 0) although the import succeeded.
func TestShowMagpieProvidersUnhidesOnlyImportedProviders(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".config/magpie")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "providers.json")
	before := `{"providers":[{"id":"codex","keepLogin":true,"hidden":true,"quiet":true},{"id":"claude","hidden":true}],"groups":[]}`
	if err := os.WriteFile(path, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ShowMagpieProviders(home, []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	got := string(data)
	if strings.Contains(got, `"quiet"`) || !strings.Contains(got, `"keepLogin":true`) {
		t.Fatalf("codex not shown again or fields lost: %s", got)
	}
	if !strings.Contains(got, `{"hidden":true,"id":"claude"}`) {
		t.Fatalf("a provider that was not imported was shown: %s", got)
	}
	if strings.Count(got, `"hidden"`) != 1 {
		t.Fatalf("codex still hidden: %s", got)
	}
	if err := ShowMagpieProviders(t.TempDir(), []string{"codex"}); err != nil {
		t.Fatalf("a cloud without Magpie stores failed: %v", err)
	}
}
