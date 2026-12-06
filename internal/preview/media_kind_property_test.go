package preview

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Any registered text file other than a web page or SVG opens in the in-app
// document viewer whatever its file name.
func TestPropertyTextPreviewsOpenAsDocuments(t *testing.T) {
	store, workspace := fixture(t)
	proptest.Run(t, 100, func(t *testing.T, r *rand.Rand) {
		name := proptest.Word(r, 10) + proptest.Pick(r, "", ".txt", ".diff", ".patch", ".go", ".rs", ".yaml", ".md", ".sh", "."+proptest.Word(r, 4))
		if ext := strings.ToLower(filepath.Ext(name)); ext == ".html" || ext == ".htm" || ext == ".svg" {
			return
		}
		content := proptest.Pick(r, "Notes\n", "<?xml version=\"1.0\"?>\n", "{\"a\": 1}\n", "package main\n") + proptest.Printable(r, 200)
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		metadata, err := store.Register("amber-cedar", name, "")
		if err != nil {
			t.Fatal(err)
		}
		if metadata.Kind != "document" {
			t.Fatalf("%s (%s, %q) opens as %q, want document", name, metadata.MIME, content, metadata.Kind)
		}
	})
}
