package owner

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"

	"fennec/internal/board"
)

// FEN-330: a thread the owner agent files keeps the person's own words and
// images from the channel, separate from the body it wrote for the agent.
func TestThreadKeepsThePersonsWords(t *testing.T) {
	s, p := setup(t)
	var data bytes.Buffer
	png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 40, 30)))
	shot, err := s.SaveAttachment(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	earlier, _ := s.PostMain(p.ID, "jordanlee", "la carte ne dit pas ce qui a été demandé", false)
	first, _ := s.PostMainWith(p.ID, "jordanlee", "la fenêtre non plus", false, []board.Attachment{{ID: shot.ID}})
	s.PostMain(p.ID, "owner", "Filed.", true)
	given := []int{first.ID}
	tools := Tools{Store: s, Author: "jordanlee", Project: p.ID, Given: &given}

	if _, err := tools.Call("thread", json.RawMessage(`{"action":"create","title":"Fenêtre : la demande d’origine","body":"Show the original request in the thread modal."}`)); err != nil {
		t.Fatal(err)
	}
	item := byTitle(t, s, p.ID, "Fenêtre : la demande d’origine")
	r, _ := s.Request(p.ID, item.Number)
	o := r.Origin
	if o == nil || o.Body != "la fenêtre non plus" || o.Author != "jordanlee" || o.Channel != "main" || len(o.Messages) != 1 || o.Messages[0] != first.ID {
		t.Fatalf("origin = %+v", o)
	}
	if len(o.Attachments) != 1 || o.Attachments[0].ID != shot.ID {
		t.Fatalf("origin images = %+v", o.Attachments)
	}
	if r.Messages[0].Body != "Show the original request in the thread modal." || len(r.Messages[0].Attachments) != 0 {
		t.Fatalf("the agent's body changed: %+v", r.Messages[0])
	}
	if got := board.RequestAttachments(r); len(got) != 1 {
		t.Fatalf("origin images don't replicate: %+v", got)
	}
	if !strings.Contains(board.Thread(board.Project{Key: p.Key}, r), "la fenêtre non plus") {
		t.Fatal("the working agent isn't shown the person's words")
	}
	if item.Snippet != "la fenêtre non plus" || item.Origin != nil {
		t.Fatalf("list item: snippet %q, origin %+v", item.Snippet, item.Origin)
	}

	// Named messages win over the run's, in the order given.
	if _, err := tools.Call("thread", json.RawMessage(`{"action":"create","title":"Deux choses","body":"b","request_messages":[`+itoa(earlier.ID)+`,`+itoa(first.ID)+`]}`)); err != nil {
		t.Fatal(err)
	}
	r, _ = s.Request(p.ID, byTitle(t, s, p.ID, "Deux choses").Number)
	if r.Origin == nil || r.Origin.Body != "la carte ne dit pas ce qui a été demandé\n\nla fenêtre non plus" {
		t.Fatalf("named origin = %+v", r.Origin)
	}
	// The owner agent's own message is not the person's.
	if _, err := tools.Call("thread", json.RawMessage(`{"action":"create","title":"x","body":"y","request_messages":[`+itoa(first.ID+1)+`]}`)); err == nil {
		t.Fatal("an owner agent message was taken as the person's words")
	}
	// Without any person's message (a run started by thread events), the
	// thread is filed without an origin.
	none := []int{}
	tools.Given = &none
	if _, err := tools.Call("thread", json.RawMessage(`{"action":"create","title":"No words","body":"y"}`)); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Request(p.ID, byTitle(t, s, p.ID, "No words").Number); r.Origin != nil {
		t.Fatalf("origin without a message = %+v", r.Origin)
	}
}

// FEN-330: the owner agent sees each of the person's messages' ids.
func TestPromptNamesMessageIDs(t *testing.T) {
	s, p := setup(t)
	m, _ := s.PostMain(p.ID, "jordanlee", "hello", false)
	text := Runner{Store: s}.firstPrompt(p.ID, []board.MainMessage{m})
	if !strings.Contains(text, "jordanlee #"+itoa(m.ID)+":") {
		t.Fatalf("prompt = %s", text)
	}
}

func byTitle(t *testing.T, s board.Store, project, title string) board.Summary {
	t.Helper()
	list, _ := s.Requests(project)
	for _, r := range list {
		if r.Title == title {
			return r
		}
	}
	t.Fatalf("no thread %q", title)
	return board.Summary{}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }
