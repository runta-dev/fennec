package desktopactivity

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPlayRespectsSettingsAndDoNotDisturb(t *testing.T) {
	played := make(chan string, 4)
	orig := playFile
	playFile = func(_ context.Context, path string) error {
		played <- path
		return nil
	}
	t.Cleanup(func() { playFile = orig })

	home := t.TempDir()
	// Default: plays bundled chime.
	if !Play(home) {
		t.Fatal("expected Play to start by default")
	}
	select {
	case p := <-played:
		if filepath.Ext(p) != ".wav" {
			t.Fatal("expected temp WAV path")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for playFile")
	}

	// Disabled via desktop-sounds.json.
	cfgDir := filepath.Join(home, ".config", "fennec")
	if err := os.MkdirAll(cfgDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "desktop-sounds.json"), []byte(`{"enabled":false}`), 0644); err != nil {
		t.Fatal(err)
	}
	if Play(home) {
		t.Fatal("expected Play to be suppressed when desktop-sounds.json enabled=false")
	}
	_ = os.Remove(filepath.Join(cfgDir, "desktop-sounds.json"))

	// macOS Focus / Do Not Disturb active (non-empty storeAssertionRecords).
	dndDir := filepath.Join(home, "Library", "DoNotDisturb", "DB")
	if err := os.MkdirAll(dndDir, 0755); err != nil {
		t.Fatal(err)
	}
	activeJSON := `{"data":[{"storeAssertionRecords":[{"assertionDetails":{"assertionDetailsModeIdentifier":"com.apple.donotdisturb.mode.default"}}]}]}`
	if err := os.WriteFile(filepath.Join(dndDir, "Assertions.json"), []byte(activeJSON), 0644); err != nil {
		t.Fatal(err)
	}
	if Play(home) {
		t.Fatal("expected Play to be suppressed when Focus / Do Not Disturb is active")
	}

	// macOS Focus / Do Not Disturb inactive (only storeInvalidationRecords).
	inactiveJSON := `{"data":[{"storeAssertionRecords":[],"storeInvalidationRecords":[{"invalidationAssertion":{}}]}]}`
	if err := os.WriteFile(filepath.Join(dndDir, "Assertions.json"), []byte(inactiveJSON), 0644); err != nil {
		t.Fatal(err)
	}
	if !Play(home) {
		t.Fatal("expected Play to start when Focus / Do Not Disturb is inactive")
	}
	select {
	case <-played:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for playFile after DND cleared")
	}
}

func TestBundledMessageSoundIsSelectedSandStep(t *testing.T) {
	selected, err := os.ReadFile("../../docs/design/fen-796-notification-sounds/04-sand-step.wav")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(messageSound, selected) {
		t.Fatal("bundled message sound differs from the selected Sand Step candidate")
	}
}
