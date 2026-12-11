package render

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"

	"fennec/internal/wrapped"
)

// CheckOutputDir refuses a folder inside a git work tree unless git ignores
// it, so generated cards are never committed by accident.
func CheckOutputDir(dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for root := filepath.Dir(abs); ; root = filepath.Dir(root) {
		if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
			rel, _ := filepath.Rel(root, abs)
			cmd := exec.Command("git", "-C", root, "check-ignore", "-q", "--no-index", filepath.ToSlash(rel)+"/")
			if cmd.Run() != nil {
				return fmt.Errorf("refusing to write %s: it is inside a git repository and not ignored; add it to .gitignore or pick a folder outside the repository", dir)
			}
			return nil
		}
		if root == filepath.Dir(root) {
			return nil
		}
	}
}

// cardPNGs reads every card's card-N.png from dir by card ID, so the story
// page can embed one image per card for Save image and Save all.
// A card whose PNG cannot be read is left out.
func cardPNGs(r wrapped.Report, dir string) map[string][]byte {
	out := map[string][]byte{}
	for i, c := range r.Cards {
		if p, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("card-%d.png", i+1))); err == nil && len(p) > 0 {
			out[c.ID] = p
		}
	}
	return out
}

// personaCard is the persona card's 1-based place, or 0.
func personaCard(r wrapped.Report) int {
	for i, c := range r.Cards {
		if c.ID == "persona" {
			return i + 1
		}
	}
	return 0
}

// Write puts index.html and, when chrome is set, card-1.png .. card-N.png, one per card
// into dir. An existing dir/music.mp3 is used as is. Notes go to log.
func Write(r wrapped.Report, dir, chrome, name string, log io.Writer) error {
	return write(r, dir, chrome, name, log, false)
}

// WriteDesktop is Write for the desktop app: the skip rows on the notes card
// end with wrapped.SkipDesktopHint instead of the terminal's rerun line.
func WriteDesktop(r wrapped.Report, dir, chrome, name string, log io.Writer) error {
	return write(r, dir, chrome, name, log, true)
}

func write(r wrapped.Report, dir, chrome, name string, log io.Writer, desktop bool) error {
	if err := CheckOutputDir(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	track := filepath.Join(dir, "music.mp3")
	_, err := os.Stat(track)
	hasMusic := err == nil
	if !hasMusic {
		fmt.Fprintf(log, "no music: put a looping track at %s to add sound\n", track)
	}
	pngs := chrome != ""
	lede := ""
	if !pngs {
		fmt.Fprintln(log, "no local Chrome found: writing the HTML only. Pass --chrome <path> to make the PNG cards.")
	}
	if pngs && Cards(r) > 0 {
		pages := make([][]byte, Cards(r))
		for n := 1; n <= Cards(r); n++ {
			page, err := CardOpts(r, n, Options{Name: name, Desktop: desktop})
			if err != nil {
				return err
			}
			pages[n-1] = page
		}
		browser, err := startChrome(chrome)
		if err != nil {
			fmt.Fprintf(log, "PNG cards skipped: %v\n", err)
			pngs = false
		} else {
			defer browser.Close()
			for n, page := range pages {
				png := filepath.Join(dir, fmt.Sprintf("card-%d.png", n+1))
				if err := browser.Screenshot(page, png); err != nil {
					fmt.Fprintf(log, "PNG cards skipped: %v\n", err)
					pngs = false
					break
				}
				if r.Cards[n].ID == "persona" {
					lede = browser.measureLede()
				}
				fmt.Fprintf(log, "wrote %s\n", png)
			}
		}
	}
	opt := Options{PNG: pngs, Music: hasMusic, Name: name, Desktop: desktop, PersonaLede: lede}
	if pngs {
		opt.CardPNGs = cardPNGs(r, dir)
	}
	if n := personaCard(r); pngs && n > 0 {
		opt.SharePNG = opt.CardPNGs[r.Cards[n-1].ID]
	}
	deck, err := Deck(r, opt)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), deck, 0600); err != nil {
		return err
	}
	fmt.Fprintf(log, "wrote %s\n", filepath.Join(dir, "index.html"))
	return nil
}

// RefreshStory updates the final inline script in a cached Wrapped deck.
// The embedded card PNGs and the report that produced them stay on this device.
func RefreshStory(path string) error {
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	name := filepath.Base(path)
	page, err := dir.ReadFile(name)
	if err != nil {
		return err
	}
	const opening = "<script>"
	const closing = "</script>"
	start := bytes.LastIndex(page, []byte(opening))
	end := bytes.LastIndex(page, []byte(closing))
	if start < 0 || end < start+len(opening) || !bytes.Contains(page[:start], []byte(`<body class="story">`)) {
		return fmt.Errorf("unrecognized Year with Agents page")
	}
	start += len(opening)
	js, err := assets.ReadFile("assets/story.js")
	if err != nil {
		return err
	}
	head := upgradeDesktopSkipHint(page[:start])
	if bytes.Equal(head, page[:start]) && bytes.Equal(page[start:end], js) {
		return nil
	}
	tempName := ".wrapped-page-" + rand.Text()
	tmp, err := dir.OpenFile(tempName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(tempName)
	_, err = io.Copy(tmp, io.MultiReader(bytes.NewReader(head), bytes.NewReader(js), bytes.NewReader(page[end:])))
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return dir.Rename(tempName, name)
}

// upgradeDesktopSkipHint replaces CLI rerun hints in a cached page when the
// desktop app reopens it, so a CLI-written or older page never tells an app
// user to run the CLI. The notes card's embedded picture was drawn with that
// hint, so its Save image button (and its place in Save all) is dropped too.
func upgradeDesktopSkipHint(head []byte) []byte {
	desktop := []byte(`<div class="nskip-rerun">` + wrapped.SkipDesktopHint + `</div>`)
	changed := false
	for _, cli := range [][]byte{
		[]byte(`<div class="nskip-rerun">Then rerun <code>` + wrapped.SkipRerunCommand + `</code></div>`),
		[]byte(`<div class="nskip-rerun">Then rerun <code>fen wrapped</code></div>`),
	} {
		if bytes.Contains(head, cli) {
			head = bytes.ReplaceAll(head, cli, desktop)
			changed = true
		}
	}
	if !changed {
		return head
	}
	from := bytes.Index(head, []byte(`<section class="card cn"`))
	if from < 0 {
		return head
	}
	to := bytes.Index(head[from:], []byte(`</section>`))
	if to < 0 {
		return head
	}
	card := notesSaveImage.ReplaceAll(head[from:from+to], nil)
	return append(append(append([]byte{}, head[:from]...), card...), head[from+to:]...)
}

var notesSaveImage = regexp.MustCompile(`<button type="button" class="sv" data-png="[^"]*" data-file="[^"]*"[^>]*>.*?</button>`)
