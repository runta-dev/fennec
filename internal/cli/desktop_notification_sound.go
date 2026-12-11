package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// FEN-1152: Settings › Custom sound. The person picks an audio file; the
// daemon copies it into ~/.config/fennec/sounds/ and records the copy in
// desktop-settings.json (notification_sound_file, with the picked file's name
// for display). Desktop and the menu bar play that copy, and fall back to the
// bundled fennec-task-done when it is missing or cannot be decoded. Only this
// setting chooses a custom sound: the old desktop-sounds.json message/done
// paths (one still named Herdr's sound on the owner's Mac) are ignored.

// desktopSoundMaxBytes bounds a custom sound; notification sounds are short.
const desktopSoundMaxBytes = 20 << 20

// desktopSoundExtensions are the types AVAudioPlayer and NSSound play.
var desktopSoundExtensions = map[string]bool{".mp3": true, ".wav": true, ".m4a": true, ".aiff": true, ".aif": true}

// desktopSoundCopy names a copy: content hash plus the original extension.
var desktopSoundCopy = regexp.MustCompile(`^custom-[0-9a-f]{16}\.(mp3|wav|m4a|aiff|aif)$`)

var errDesktopSound = errors.New("unsupported sound file")

func desktopSoundsDir(settingsPath string) string {
	return filepath.Join(filepath.Dir(settingsPath), "sounds")
}

// validDesktopSound reports whether a saved file/name pair is one this daemon
// would have written: both empty (the default sound) or a copy name plus a
// display name.
func validDesktopSound(file, name string) bool {
	if file == "" {
		return name == ""
	}
	return desktopSoundCopy.MatchString(file) && name != "" && len(name) <= 255 && utf8.ValidString(name) && !strings.ContainsAny(name, "/\x00")
}

// importDesktopSound copies source into dir and returns the copy's file name
// and the display name. The copy is written to a temporary file and renamed,
// so a player never reads a partial file.
func importDesktopSound(dir, source string) (file, name string, err error) {
	if !filepath.IsAbs(source) {
		return "", "", errDesktopSound
	}
	ext := strings.ToLower(filepath.Ext(source))
	if !desktopSoundExtensions[ext] {
		return "", "", errDesktopSound
	}
	in, err := os.Open(source)
	if err != nil {
		return "", "", err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return "", "", err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > desktopSoundMaxBytes {
		return "", "", errDesktopSound
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	tmp, err := os.CreateTemp(dir, ".import-*")
	if err != nil {
		return "", "", err
	}
	defer os.Remove(tmp.Name())
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(in, desktopSoundMaxBytes+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", "", err
	}
	if n == 0 || n > desktopSoundMaxBytes {
		return "", "", errDesktopSound
	}
	file = "custom-" + hex.EncodeToString(hash.Sum(nil))[:16] + ext
	if err := os.Rename(tmp.Name(), filepath.Join(dir, file)); err != nil {
		return "", "", err
	}
	name = filepath.Base(source)
	if len(name) > 255 || !utf8.ValidString(name) {
		name = "custom" + ext
	}
	return file, name, nil
}

// pruneDesktopSounds removes copies other than keep (empty keeps none).
func pruneDesktopSounds(dir, keep string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Name() != keep && (desktopSoundCopy.MatchString(e.Name()) || strings.HasPrefix(e.Name(), ".import-")) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
