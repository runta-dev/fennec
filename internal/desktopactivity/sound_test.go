package desktopactivity

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

// FEN-1152: the bundled message sound is the converted fennec-task-done.mp3
// documented in assets/README.md.
func TestBundledMessageSoundIsTaskDone(t *testing.T) {
	bundled, err := os.ReadFile("assets/task-done.wav")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bundled)
	if got, want := hex.EncodeToString(sum[:]), "d868860dcc536cf31b0d7434749968f9fcec1298308377daabff5bec91d994ee"; got != want {
		t.Fatalf("bundled message sound sha256 = %s, want %s", got, want)
	}
}
