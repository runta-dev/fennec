package render

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type saveFile struct {
	Name string
	Data []byte
}

// saveButtons reads the story page's stage the way Save all images does:
// every Save image button that holds a PNG, in card order, with its file
// name.
func saveButtons(t *testing.T, deck string) []saveFile {
	t.Helper()
	stage := deck[:strings.Index(deck, `<div id="start"`)]
	var out []saveFile
	for _, m := range regexp.MustCompile(`class="sv" data-png="data:image/png;base64,([^"]+)" data-file="([^"]+)"`).FindAllStringSubmatch(stage, -1) {
		data, err := base64.StdEncoding.DecodeString(m[1])
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, saveFile{m[2], data})
	}
	return out
}

// buildZip runs the page's own zip() from story.js under node and returns
// the archive it builds, or skips when node is not installed.
func buildZip(t *testing.T, files []saveFile) []byte {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed: cannot run the page's zip builder")
	}
	js, err := os.ReadFile("assets/story.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	from, to := strings.Index(src, "var crcT=null;"), strings.Index(src, "[].forEach.call(document.querySelectorAll('.sa')")
	if from < 0 || to < from {
		t.Fatal("story.js zip builder not found")
	}
	type entry struct {
		Name string `json:"name"`
		Data string `json:"data"`
	}
	var in []entry
	for _, f := range files {
		in = append(in, entry{f.Name, base64.StdEncoding.EncodeToString(f.Data)})
	}
	input, _ := json.Marshal(in)
	run := src[from:to] + `
const files = JSON.parse(require('fs').readFileSync(0, 'utf8')).map(f => ({name: f.name, data: new Uint8Array(Buffer.from(f.data, 'base64'))}));
zip(files).arrayBuffer().then(b => process.stdout.write(Buffer.from(b)));
`
	cmd := exec.Command(node, "-e", run)
	cmd.Stdin = bytes.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node: %v: %s", err, stderr.String())
	}
	return stdout.Bytes()
}

// Save all images must hold every card's own image under its own name:
// Write embeds one PNG per card (it used to embed only the persona card's,
// so the zip had one image), and the page's zip builder keeps them all.
func TestSaveAllZipHasEveryCard(t *testing.T) {
	script, _ := makeFakeChromeScript(t, "fake-chrome")
	t.Setenv("FENNEC_FAKE_CHROME_FAIL", "")
	r := report(t)
	cards := Cards(r)
	if cards < 5 {
		t.Fatalf("expected a multi-card report, got %d cards", cards)
	}
	outDir := filepath.Join(t.TempDir(), "out")
	if err := Write(r, outDir, script, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	deck, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	files := saveButtons(t, string(deck))
	if len(files) != cards {
		t.Fatalf("page embeds %d card images, want one per card (%d)", len(files), cards)
	}
	var want []string
	for _, c := range r.Cards {
		want = append(want, fmt.Sprintf("wrapped-%d-%s.png", r.Year, c.ID))
	}
	archive := buildZip(t, files)
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	if len(zr.File) != cards {
		t.Fatalf("zip has %d entries, want %d", len(zr.File), cards)
	}
	seen := map[string]bool{}
	for i, f := range zr.File {
		if f.Name != want[i] || seen[f.Name] {
			t.Errorf("entry %d is %q, want %q (each name once)", i, f.Name, want[i])
		}
		seen[f.Name] = true
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(rc) // also checks the CRC
		rc.Close()
		if err != nil || len(data) == 0 || !bytes.Equal(data, files[i].Data) {
			t.Errorf("entry %q: %d bytes, err %v", f.Name, len(data), err)
		}
	}
}

// Every card's PNG is read back under its own card ID, and a missing or
// empty file leaves that card out instead of shifting the others.
func TestCardPNGsByCardID(t *testing.T) {
	r := report(t)
	dir := t.TempDir()
	for i := range r.Cards {
		if i == 1 {
			continue
		}
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("card-%d.png", i+1)), []byte(fmt.Sprintf("png-%d", i+1)), 0600)
	}
	got := cardPNGs(r, dir)
	if len(got) != len(r.Cards)-1 {
		t.Fatalf("got %d images, want %d", len(got), len(r.Cards)-1)
	}
	for i, c := range r.Cards {
		if i == 1 {
			if _, ok := got[c.ID]; ok {
				t.Errorf("card %s has no file but has an image", c.ID)
			}
			continue
		}
		if string(got[c.ID]) != fmt.Sprintf("png-%d", i+1) {
			t.Errorf("card %s got %q", c.ID, got[c.ID])
		}
	}
}
