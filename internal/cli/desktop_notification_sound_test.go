package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// FEN-1152: a picked sound is copied into ~/.config/fennec/sounds/, survives
// the original being deleted and a restart, and "restore default" clears it.
func TestDesktopCustomNotificationSound(t *testing.T) {
	home := t.TempDir()
	s := windowSettings(home)
	set := func(change map[string]any) (desktopWindowPreferences, error) {
		raw, _ := json.Marshal(change)
		v, err := s.set(context.Background(), raw)
		if err != nil {
			return desktopWindowPreferences{}, err
		}
		return v.(desktopWindowPreferences), nil
	}

	picked := filepath.Join(t.TempDir(), "My Chime.MP3")
	if err := os.WriteFile(picked, []byte("ID3 fake mp3 bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := set(map[string]any{"notification_sound_source": picked})
	if err != nil {
		t.Fatal(err)
	}
	if !desktopSoundCopy.MatchString(got.NotificationSoundFile) || got.NotificationSoundName != "My Chime.MP3" || !got.NotificationSounds {
		t.Fatalf("custom sound not recorded: %+v", got)
	}
	copyPath := filepath.Join(home, ".config/fennec/sounds", got.NotificationSoundFile)
	if b, err := os.ReadFile(copyPath); err != nil || string(b) != "ID3 fake mp3 bytes" {
		t.Fatalf("copy = %q, %v", b, err)
	}
	if err := os.Remove(picked); err != nil {
		t.Fatal(err)
	}
	if again := windowSettings(home).get(); again.NotificationSoundFile != got.NotificationSoundFile || again.NotificationSoundName != got.NotificationSoundName {
		t.Fatalf("custom sound lost across restart: %+v", again)
	}

	// Unsupported, relative or empty files are refused and change nothing.
	bad := filepath.Join(t.TempDir(), "notes.txt")
	empty := filepath.Join(t.TempDir(), "empty.wav")
	_ = os.WriteFile(bad, []byte("text"), 0o600)
	_ = os.WriteFile(empty, nil, 0o600)
	for _, source := range []string{bad, empty, "relative.wav", filepath.Join(home, "missing.wav")} {
		if _, err := set(map[string]any{"notification_sound_source": source}); err == nil {
			t.Fatalf("%s was accepted", source)
		}
	}
	if s.get().NotificationSoundFile != got.NotificationSoundFile {
		t.Fatal("a refused file replaced the custom sound")
	}

	// Restore default: both fields clear and the copy is removed.
	reset, err := set(map[string]any{"notification_sound_source": ""})
	if err != nil {
		t.Fatal(err)
	}
	if reset.NotificationSoundFile != "" || reset.NotificationSoundName != "" {
		t.Fatalf("default not restored: %+v", reset)
	}
	if _, err := os.Stat(copyPath); !os.IsNotExist(err) {
		t.Fatalf("old copy kept: %v", err)
	}

	// A hand-edited file pointing outside the sounds directory is not loaded.
	path := filepath.Join(home, ".config/fennec/desktop-settings.json")
	_ = os.WriteFile(path, []byte(`{"notification_sounds":true,"notification_sound_file":"../herdr-soft-pair.mp3","notification_sound_name":"x","font_size":14,"sidebar_width":252,"rail_default":320}`), 0o600)
	if loaded := windowSettings(home).get(); loaded.NotificationSoundFile != "" || loaded.NotificationSoundName != "" || !loaded.NotificationSounds {
		t.Fatalf("unsafe sound file loaded: %+v", loaded)
	}
}
