package desktopactivity

import (
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

//go:embed assets/message.wav
var messageSound []byte

// Sounds holds optional desktop sound overrides in ~/.config/fennec/desktop-sounds.json.
type Sounds struct {
	Enabled *bool  `json:"enabled"`
	Message string `json:"message"`
	Done    string `json:"done"`
}

// playFile runs the system audio player on path. Replaced in tests.
var playFile = func(ctx context.Context, path string) error {
	return exec.CommandContext(ctx, "/usr/bin/afplay", path).Run()
}

// Play plays the desktop notification chime for an owner agent message (FEN-550)
// unless disabled in desktop-sounds.json or macOS Focus / Do Not Disturb is active.
// It reports whether playback was started.
func Play(home string) bool {
	if !shouldPlaySound(home) {
		return false
	}
	dir := filepath.Join(home, ".config", "fennec")
	custom := customSoundPath(dir)
	go playAsync(custom, messageSound)
	return true
}

func shouldPlaySound(home string) bool {
	if home == "" {
		return false
	}
	var prefs Sounds
	if b, err := os.ReadFile(filepath.Join(home, ".config", "fennec", "desktop-sounds.json")); err == nil {
		_ = json.Unmarshal(b, &prefs)
	}
	if prefs.Enabled != nil && !*prefs.Enabled {
		return false
	}
	if doNotDisturbActive(home) {
		return false
	}
	return true
}

func customSoundPath(dir string) string {
	var prefs Sounds
	if b, err := os.ReadFile(filepath.Join(dir, "desktop-sounds.json")); err == nil {
		_ = json.Unmarshal(b, &prefs)
	}
	custom := prefs.Message
	if custom == "" {
		custom = prefs.Done
	}
	if custom != "" && !filepath.IsAbs(custom) {
		custom = filepath.Join(dir, custom)
	}
	return custom
}

// doNotDisturbActive checks macOS Focus / Do Not Disturb assertions.
// When Focus is active, ~/Library/DoNotDisturb/DB/Assertions.json contains at
// least one entry in data[].storeAssertionRecords. Missing or unreadable files
// fail open so sound still works on systems without Focus state.
func doNotDisturbActive(home string) bool {
	b, err := os.ReadFile(filepath.Join(home, "Library", "DoNotDisturb", "DB", "Assertions.json"))
	if err != nil {
		return false
	}
	var db struct {
		Data []struct {
			StoreAssertionRecords []json.RawMessage `json:"storeAssertionRecords"`
		} `json:"data"`
	}
	if json.Unmarshal(b, &db) != nil {
		return false
	}
	for _, entry := range db.Data {
		if len(entry.StoreAssertionRecords) > 0 {
			return true
		}
	}
	return false
}

func playAsync(custom string, data []byte) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if custom != "" {
		if playFile(ctx, custom) == nil {
			return
		}
	}
	f, err := os.CreateTemp("", "fennec-notification-*.wav")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return
	}
	if f.Close() != nil {
		return
	}
	_ = playFile(ctx, f.Name())
}
