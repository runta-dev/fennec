package desktopactivity

import (
	"bytes"
	"os"
	"testing"
)

func TestBundledMessageSoundIsSelectedSandStep(t *testing.T) {
	selected, err := os.ReadFile("../../docs/design/fen-796-notification-sounds/04-sand-step.wav")
	if err != nil {
		t.Fatal(err)
	}
	bundled, err := os.ReadFile("assets/message.wav")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bundled, selected) {
		t.Fatal("bundled message sound differs from the selected Sand Step candidate")
	}
}
