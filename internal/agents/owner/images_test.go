package owner

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"fennec/internal/board"
)

// FEN-294: the owner agent sees the images the person pastes and can hand
// them to the threads it files.
func TestOwnerAgentGetsImages(t *testing.T) {
	s, p := setup(t)
	var data bytes.Buffer
	png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 40, 30)))
	shot, err := s.SaveAttachment(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.PostMainWith(p.ID, "jordanlee", "this button is broken", false, []board.Attachment{{ID: shot.ID}})
	if err != nil {
		t.Fatal(err)
	}
	r := Runner{Store: s}
	blocks := r.content(r.firstPrompt(p.ID, []board.MainMessage{m}), []board.MainMessage{m})
	if len(blocks) != 3 || blocks[2]["type"] != "image_url" || !strings.Contains(blocks[0]["text"].(string), "[image "+shot.ID) {
		t.Fatalf("content = %v", blocks)
	}
	if url := blocks[2]["image_url"].(map[string]any)["url"].(string); !strings.HasPrefix(url, "data:"+shot.MediaType+";base64,") || len(url) < 40 {
		t.Fatalf("image part = %v", blocks[2])
	}
	if plain := r.content("hi", nil); len(plain) != 1 || plain[0]["text"] != "hi" {
		t.Fatalf("text-only content = %v", plain)
	}
	tools := Tools{Store: s, Author: "jordanlee", Project: p.ID}
	if _, err := tools.Call("thread", json.RawMessage(`{"action":"create","title":"Fix the button","body":"See the image.","images":["`+shot.ID+`"]}`)); err != nil {
		t.Fatal(err)
	}
	list, _ := s.Requests(p.ID)
	req, _ := s.Request(p.ID, list[0].Number)
	if got := board.RequestAttachments(req); len(got) != 1 || got[0].ID != shot.ID {
		t.Fatalf("thread images = %+v", got)
	}
	if _, err := tools.Call("thread", json.RawMessage(`{"action":"create","title":"x","body":"y","images":["nope"]}`)); err == nil {
		t.Fatal("an unknown image was accepted")
	}
}

// FEN-579: PNG, JPEG, WebP and HEIC attachments are all delivered to the model
// as inline PNG or JPEG image_url blocks, never dropped as opaque binary files.
func TestOwnerImageFormatsNormalizedToPNGOrJPEG(t *testing.T) {
	s, p := setup(t)
	r := Runner{Store: s}

	sample := image.NewNRGBA(image.Rect(0, 0, 24, 18))
	for y := 0; y < 18; y++ {
		for x := 0; x < 24; x++ {
			sample.Set(x, y, color.NRGBA{R: uint8(x * 10), G: uint8(y * 12), B: 180, A: 255})
		}
	}
	var pngBuf, jpgBuf bytes.Buffer
	if err := png.Encode(&pngBuf, sample); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpgBuf, sample, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}

	pngAtt, err := s.SaveAttachment(pngBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	jpgAtt, err := s.SaveAttachment(jpgBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	webpAtt, err := s.ImportImage(pngBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if webpAtt.MediaType != "image/webp" {
		t.Fatalf("ImportImage media type = %q, want image/webp", webpAtt.MediaType)
	}

	// Minimal ISO BMFF ftyp header for a HEIC image; stub external converter so
	// the test runs identically on machines without libheif-examples installed.
	heicBytes := []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p',
		'h', 'e', 'i', 'c', 0x00, 0x00, 0x00, 0x00,
		'm', 'i', 'f', '1', 'h', 'e', 'i', 'c',
	}
	heicAtt, err := s.SaveFile("photo.heic", "", heicBytes)
	if err != nil {
		t.Fatal(err)
	}
	if heicAtt.MediaType != "image/heic" {
		t.Fatalf("HEIC media type = %q, want image/heic", heicAtt.MediaType)
	}
	origConvert := convertExternalImage
	convertExternalImage = func(path string, data []byte) ([]byte, error) {
		return pngBuf.Bytes(), nil
	}
	t.Cleanup(func() { convertExternalImage = origConvert })

	for _, tc := range []struct {
		name     string
		att      board.Attachment
		wantMIME string
	}{
		{"png", pngAtt, "image/png"},
		{"jpeg", jpgAtt, "image/jpeg"},
		{"webp", webpAtt, "image/png"},
		{"heic", heicAtt, "image/png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := board.MainMessage{ID: 1, Author: "jordanlee", Body: "check screenshot", Attachments: []board.Attachment{tc.att}}
			blocks := r.content(r.firstPrompt(p.ID, []board.MainMessage{msg}), []board.MainMessage{msg})
			if len(blocks) != 3 || blocks[2]["type"] != "image_url" {
				t.Fatalf("blocks = %#v, want inline image_url", blocks)
			}
			rawURL, _ := blocks[2]["image_url"].(map[string]any)["url"].(string)
			prefix := "data:" + tc.wantMIME + ";base64,"
			if !strings.HasPrefix(rawURL, prefix) {
				t.Fatalf("url prefix = %q, want %q", rawURL[:min(len(rawURL), 40)], prefix)
			}
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(rawURL, prefix))
			if err != nil {
				t.Fatalf("base64 decode: %v", err)
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(decoded))
			if err != nil || cfg.Width != 24 || cfg.Height != 18 {
				t.Fatalf("decoded image = %dx%d (err=%v), want 24x18", cfg.Width, cfg.Height, err)
			}
		})
	}
}
