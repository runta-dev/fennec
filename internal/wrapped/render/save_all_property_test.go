package render

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// Save all images embeds exactly the cards whose PNG was exported, never just
// the persona card, each with its own bytes, in card order, under unique
// file names that sort in card order.
func TestPropertySaveAllEmbedsEveryExportedCard(t *testing.T) {
	r := report(t)
	proptest.Run(t, 10, func(t *testing.T, rnd *rand.Rand) {
		dir := t.TempDir()
		want := map[string][]byte{}
		for i, c := range r.Cards {
			switch rnd.Intn(5) {
			case 0:
				continue
			case 1:
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("card-%d.png", i+1)), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				continue
			}
			p := []byte(fmt.Sprintf("\x89PNG-%d-%s-%d", i+1, c.ID, rnd.Int63()))
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("card-%d.png", i+1)), p, 0o600); err != nil {
				t.Fatal(err)
			}
			want[c.ID] = p
		}
		pngs := cardPNGs(r, dir)
		deck, err := Deck(r, Options{PNG: true, CardPNGs: pngs, SharePNG: pngs["persona"]})
		if err != nil {
			t.Fatal(err)
		}
		files := saveButtons(t, string(deck))
		if len(files) != len(want) {
			t.Fatalf("page embeds %d images, want %d exported cards", len(files), len(want))
		}
		next := 0
		for _, c := range r.Cards {
			p, ok := want[c.ID]
			if !ok {
				continue
			}
			f := files[next]
			if !bytes.Equal(f.Data, p) {
				t.Fatalf("card %s embedded as %q with %d bytes", c.ID, f.Name, len(f.Data))
			}
			if next > 0 && f.Name <= files[next-1].Name {
				t.Fatalf("card %s saved as %q after %q", c.ID, f.Name, files[next-1].Name)
			}
			next++
		}
	})
}
