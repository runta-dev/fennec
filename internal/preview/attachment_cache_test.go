package preview

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestAttachmentCacheVerifiesAndReusesContent(t *testing.T) {
	data := []byte("audio payload")
	digest := sha256.Sum256(data)
	id := hex.EncodeToString(digest[:])
	root := t.TempDir()
	calls := 0
	fetch := func() ([]byte, error) { calls++; return data, nil }
	first, err := CachedAttachment(root, id, "../clip.wav", int64(len(data)), fetch)
	if err != nil || filepath.Dir(first) != root || filepath.Ext(first) != ".wav" {
		t.Fatalf("%q %v", first, err)
	}
	second, err := CachedAttachment(root, id, "clip.wav", int64(len(data)), fetch)
	if err != nil || first != second || calls != 1 {
		t.Fatalf("warm cache fetched: %q %v %d", second, err, calls)
	}
	if err = os.WriteFile(first, []byte("wrong payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = CachedAttachment(root, id, "clip.wav", int64(len(data)), fetch); err != nil || calls != 2 {
		t.Fatalf("did not repair: %v %d", err, calls)
	}
	if _, err = CachedAttachment(t.TempDir(), id, "clip.wav", int64(len(data)), func() ([]byte, error) { return []byte("wrong payload"), nil }); err == nil {
		t.Fatal("accepted wrong digest")
	}
	pruneAttachments(root, first, 0)
	if _, err = os.Stat(first); err != nil {
		t.Fatal("evicted active file", err)
	}
	pruneAttachments(root, "", 0)
	if _, err = os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("did not evict", err)
	}
}

func TestAttachmentCacheFEN796WAVs(t *testing.T) {
	paths, err := filepath.Glob("../../docs/design/fen-796-notification-sounds/*.wav")
	if err != nil || len(paths) != 6 {
		t.Fatalf("six original WAV fixtures required: %v %v", paths, err)
	}
	root := t.TempDir()
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(data) < 44 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
			t.Fatal("not a WAV", path)
		}
		digest := sha256.Sum256(data)
		id := hex.EncodeToString(digest[:])
		calls := 0
		for range 2 {
			local, err := CachedAttachment(root, id, filepath.Base(path), int64(len(data)), func() ([]byte, error) { calls++; return data, nil })
			if err != nil {
				t.Fatal(err)
			}
			cached, err := os.ReadFile(local)
			if err != nil || sha256.Sum256(cached) != digest {
				t.Fatal("WAV bytes changed", path, err)
			}
		}
		if calls != 1 {
			t.Fatal("warm WAV fetched again", path)
		}
	}
}
