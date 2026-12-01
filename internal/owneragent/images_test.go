package owneragent

import (
	"bytes"
	"encoding/json"
	"image"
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
	m, err := s.PostMainWith("shiqimei", "this button is broken", false, []board.Attachment{{ID: shot.ID}})
	if err != nil {
		t.Fatal(err)
	}
	r := Runner{Store: s}
	blocks, ok := r.content(r.firstPrompt([]board.MainMessage{m}), []board.MainMessage{m}).([]map[string]any)
	if !ok || len(blocks) != 3 || blocks[2]["type"] != "image" || !strings.Contains(blocks[0]["text"].(string), "[image "+shot.ID) {
		t.Fatalf("content = %v", blocks)
	}
	if source := blocks[2]["source"].(map[string]any); source["media_type"] != shot.MediaType || source["data"] == "" {
		t.Fatalf("image block = %v", source)
	}
	if plain := r.content("hi", nil); plain != "hi" {
		t.Fatalf("text-only content = %v", plain)
	}
	tools := Tools{Store: s, Author: "shiqimei"}
	if _, err := tools.Call("thread", json.RawMessage(`{"action":"create","project":"nr","title":"Fix the button","body":"See the image.","images":["`+shot.ID+`"]}`)); err != nil {
		t.Fatal(err)
	}
	list, _ := s.Requests(p.ID)
	req, _ := s.Request(p.ID, list[0].Number)
	if got := board.RequestAttachments(req); len(got) != 1 || got[0].ID != shot.ID {
		t.Fatalf("thread images = %+v", got)
	}
	if _, err := tools.Call("thread", json.RawMessage(`{"action":"create","project":"nr","title":"x","body":"y","images":["nope"]}`)); err == nil {
		t.Fatal("an unknown image was accepted")
	}
}
