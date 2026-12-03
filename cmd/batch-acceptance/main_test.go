package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestScreenshotValidationRejectsEscapesAndMalformedFiles(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "image.png")
	file, err := os.Create(outside)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	file.Close()
	if err := os.Symlink(outside, filepath.Join(root, "escape.png")); err != nil {
		t.Fatal(err)
	}
	if err := validatePNG(root, "escape.png"); err == nil {
		t.Fatal("escaped evidence root")
	}
	if err := os.WriteFile(filepath.Join(root, "broken.png"), []byte("not a PNG"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := validatePNG(root, "broken.png"); err == nil {
		t.Fatal("accepted malformed image")
	}
}

func TestScenarioUnavailableIsBlockedAndMissingManifestUnclassified(t *testing.T) {
	repo, output := t.TempDir(), t.TempDir()
	installed := installation{BuildID: "batch-1", SourceSHA: "source"}
	missing := runScenario(repo, output, installed, "FEN-12")
	if missing.Classified || missing.Acceptance.Status != "blocked" {
		t.Fatal(missing)
	}
	if err := os.Mkdir(filepath.Join(repo, "acceptance"), 0700); err != nil {
		t.Fatal(err)
	}
	spec := scenario{Schema: 1, Thread: "FEN-12", Session: "calm-fox", UI: new(bool), Steps: []string{"Check installed behavior"}, Command: []string{"sh", "-c", "exit 75"}, TimeoutSeconds: 5}
	if err := saveJSON(filepath.Join(repo, "acceptance", "FEN-12.json"), spec); err != nil {
		t.Fatal(err)
	}
	unavailable := runScenario(repo, output, installed, "FEN-12")
	if !unavailable.Classified || unavailable.Acceptance.Status != "blocked" {
		t.Fatal(unavailable)
	}
	spec.Command = []string{"sh", "-c", "exit 1"}
	if err := saveJSON(filepath.Join(repo, "acceptance", "FEN-12.json"), spec); err != nil {
		t.Fatal(err)
	}
	failed := runScenario(repo, output, installed, "FEN-12")
	if failed.Acceptance.Status != "failed" {
		t.Fatal(failed)
	}
}

func TestUIScenarioRequiresBothThemes(t *testing.T) {
	repo, output := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, "acceptance"), 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(repo, "fixture.png")
	file, err := os.Create(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	file.Close()
	ui := true
	spec := scenario{Schema: 1, Thread: "FEN-12", Session: "calm-fox", UI: &ui, HumanReview: true, Steps: []string{"Open page"}, Command: []string{"sh", "-c", `if [ "$FENNEC_ACCEPTANCE_THEME" = light ]; then cp fixture.png "$FENNEC_ACCEPTANCE_OUTPUT/page.png"; fi`}, Screenshots: []string{"page.png"}, TimeoutSeconds: 5}
	if err := saveJSON(filepath.Join(repo, "acceptance", "FEN-12.json"), spec); err != nil {
		t.Fatal(err)
	}
	entry := runScenario(repo, output, installation{}, "FEN-12")
	if entry.Acceptance.Status != "blocked" || len(entry.Screenshots) != 1 {
		t.Fatal(entry)
	}
	spec.Command = []string{"sh", "-c", `cp fixture.png "$FENNEC_ACCEPTANCE_OUTPUT/page.png"`}
	if err := saveJSON(filepath.Join(repo, "acceptance", "FEN-12.json"), spec); err != nil {
		t.Fatal(err)
	}
	entry = runScenario(repo, t.TempDir(), installation{}, "FEN-12")
	if entry.Acceptance.Status != "human_review" || len(entry.Screenshots) != 2 {
		t.Fatal(entry)
	}
}
