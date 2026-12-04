package threadscheduler

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/board"
)

// FEN-711: a script hands files it fetched into its state folder to the
// owner agent with a fire. They are stored in the board and put on the
// wake (so the agent sees images and can post them by ID); a file it could
// not fetch, or one outside its state folder, is named with the reason.
func TestScriptFireCarriesAttachments(t *testing.T) {
	s, p, _ := watcherBoard(t)
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	var pngData bytes.Buffer
	png.Encode(&pngData, img)
	src := filepath.Join(t.TempDir(), "shot.png")
	os.WriteFile(src, pngData.Bytes(), 0600)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	os.WriteFile(outside, []byte("not yours"), 0600)

	w := script(t, s, p.ID, board.Watcher{Name: "dm", Title: "DM", Watch: board.WatchSource{Run: `set -e
d="$FENNEC_TRIGGER_STATE/attachments/1"; mkdir -p "$d"
cp '` + src + `' "$d/01-shot.png"; printf 'hello' > "$d/02-notes.txt"
echo '{"fire":"Discord DM from Guanlan: [4 attachment(s)]","key":"m1","attachments":[` +
		`{"path":"'"$d"'/01-shot.png","name":"Screenshot 10.36.png","media_type":"image/png"},` +
		`{"path":"'"$d"'/02-notes.txt","name":"notes.txt","media_type":"text/plain"},` +
		`{"path":"` + outside + `","name":"secret.txt"},` +
		`{"name":"movie.mov","media_type":"video/quicktime","size":31457280,"skipped":"larger than the 8 MB limit"}]}'`}})
	if res, err := runOnce(t, w); err != nil || res.Items != 1 {
		t.Fatalf("run %+v %v", res, err)
	}
	wakes := quietWakes(t, s, p.ID)
	if len(wakes) != 1 {
		t.Fatalf("wakes %+v", wakes)
	}
	m := wakes[0]
	if len(m.Attachments) != 2 {
		t.Fatalf("attachments %+v", m.Attachments)
	}
	shot, notes := m.Attachments[0], m.Attachments[1]
	if !shot.IsImage() || shot.MediaType != "image/png" || shot.Name != "Screenshot 10.36.png" || shot.Width != 4 || !s.HasAttachment(shot) {
		t.Fatalf("image %+v", shot)
	}
	if data, _ := os.ReadFile(s.AttachmentPath(shot)); !bytes.Equal(data, pngData.Bytes()) {
		t.Fatal("the image was not kept byte for byte")
	}
	if notes.IsImage() || notes.Name != "notes.txt" || notes.MediaType != "text/plain" || !s.HasAttachment(notes) {
		t.Fatalf("file %+v", notes)
	}
	for _, want := range []string{
		"- image " + shot.ID + ": Screenshot 10.36.png (image/png",
		"- file " + notes.ID + ": notes.txt (text/plain, 5 B)",
		"- not attached: secret.txt: not in the trigger's state folder",
		"- not attached: movie.mov (video/quicktime, 30.0 MB): larger than the 8 MB limit",
		"never run them",
	} {
		if !strings.Contains(m.Body, want) {
			t.Errorf("wake lacks %q:\n%s", want, m.Body)
		}
	}
	// The owner agent can post them by ID.
	if a, err := s.MainAttachment(p.ID, shot.ID); err != nil || a.ID != shot.ID {
		t.Fatalf("MainAttachment %+v %v", a, err)
	}
}

func TestInsideDir(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "a"), 0700)
	os.WriteFile(filepath.Join(dir, "a", "f"), []byte("x"), 0600)
	other := filepath.Join(t.TempDir(), "g")
	os.WriteFile(other, []byte("x"), 0600)
	os.Symlink(other, filepath.Join(dir, "a", "link"))
	if _, err := insideDir(dir, filepath.Join(dir, "a", "f")); err != nil {
		t.Fatal(err)
	}
	if _, err := insideDir(dir, "a/f"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{other, filepath.Join(dir, "a", "link"), filepath.Join(dir, "a"), filepath.Join(dir, "..", filepath.Base(filepath.Dir(other)), "g")} {
		if _, err := insideDir(dir, bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
