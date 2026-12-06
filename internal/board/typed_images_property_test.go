package board

import (
	"bytes"
	"image"
	"image/png"
	"math/rand"
	"slices"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// Each message typed into a session joins the thread once when it has text or
// storable images, carrying those images; an unstorable image is dropped and
// its text still joins.
func TestPropertyTypedImagesJoinTheThread(t *testing.T) {
	var pictures [][]byte
	for _, step := range []int{7, 13} {
		picture := image.NewNRGBA(image.Rect(0, 0, 8, 8))
		for i := range picture.Pix {
			picture.Pix[i] = uint8(i * step)
		}
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, picture); err != nil {
			t.Fatal(err)
		}
		pictures = append(pictures, encoded.Bytes())
	}
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		store, project, req := runningRequest(t)
		var pasted []Attachment
		for _, data := range pictures {
			a, err := store.ImportImage(data)
			if err != nil {
				t.Fatal(err)
			}
			pasted = append(pasted, a)
		}
		type want struct {
			body   string
			images int
		}
		var typed []Typed
		var expect []want
		base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
		for i := 0; i < 1+r.Intn(5); i++ {
			entry := Typed{At: base.Add(time.Duration(i) * time.Minute)}
			if r.Intn(2) == 0 {
				entry.Body = proptest.Word(r, 10)
			}
			valid, distinct := true, map[string]bool{}
			for j := 0; j < r.Intn(3); j++ {
				if r.Intn(4) == 0 {
					entry.Images = append(entry.Images, Attachment{ID: "missing"})
					valid = false
				} else {
					picked := pasted[r.Intn(len(pasted))]
					entry.Images = append(entry.Images, picked)
					distinct[picked.ID] = true
				}
			}
			typed = append(typed, entry)
			switch {
			case len(entry.Images) > 0 && valid:
				expect = append(expect, want{entry.Body, len(distinct)})
			case entry.Body != "":
				expect = append(expect, want{entry.Body, 0})
			}
		}
		for round := 0; round < 2; round++ {
			if _, _, err := store.TypedInSession(project.ID, req.Number, req.Session, typed); err != nil {
				t.Fatal(err)
			}
		}
		got, err := store.Request(project.ID, req.Number)
		if err != nil {
			t.Fatal(err)
		}
		var joined []want
		for _, m := range got.Messages {
			if m.InSession {
				joined = append(joined, want{m.Body, len(m.Attachments)})
			}
		}
		if !slices.Equal(joined, expect) {
			t.Fatalf("joined %+v, want %+v", joined, expect)
		}
	})
}
