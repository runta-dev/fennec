package preview

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestOggPlaybackUsesCachedPCM(t *testing.T) {
	data, err := os.ReadFile("testdata/ear-perk.ogg")
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "ear-perk.ogg")
	if err = os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	path, err := AudioPlaybackPath(source, filepath.Dir(source))
	if err != nil {
		t.Fatal(err)
	}
	wav, err := os.ReadFile(path)
	if err != nil || len(wav) <= 44 {
		t.Fatalf("missing PCM: %v", err)
	}
	if string(wav[:4]) != "RIFF" || string(wav[8:16]) != "WAVEfmt " || binary.LittleEndian.Uint16(wav[20:]) != 1 || binary.LittleEndian.Uint16(wav[34:]) != 16 {
		t.Fatal("invalid WAV format")
	}
	if int(binary.LittleEndian.Uint32(wav[40:])) != len(wav)-44 {
		t.Fatal("wrong WAV size")
	}
	channels := binary.LittleEndian.Uint16(wav[22:])
	rate := binary.LittleEndian.Uint32(wav[24:])
	duration := float64(len(wav)-44) / float64(rate*uint32(channels)*2)
	if duration < 0.50 || duration > 0.54 {
		t.Fatalf("duration changed: %f", duration)
	}
	if again, err := AudioPlaybackPath(source, filepath.Dir(source)); err != nil || again != path {
		t.Fatalf("cache miss: %q %v", again, err)
	}
	if original, err := os.ReadFile(source); err != nil || string(original) != string(data) {
		t.Fatal("changed original", err)
	}
	if err = os.WriteFile(source, []byte("invalid Ogg"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = AudioPlaybackPath(source, filepath.Dir(source)); err == nil {
		t.Fatal("accepted invalid Ogg")
	}
}
