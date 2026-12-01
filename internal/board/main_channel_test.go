package board

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMainChannelPendingAndTake(t *testing.T) {
	s := testStore(t)
	c, err := s.Main()
	if err != nil || len(c.Messages) != 0 || c.Next != 1 || c.Working {
		t.Fatalf("empty channel = %+v, %v", c, err)
	}
	if _, err := s.PostMain("shiqimei", "  ", false); err != ErrInvalid {
		t.Fatalf("blank message: %v", err)
	}
	a, _ := s.PostMain("shiqimei", "fix the login bug", false)
	b, _ := s.PostMain("shiqimei", "and the logo", false)
	taken, err := s.TakeMain()
	if err != nil || len(taken) != 2 || taken[0].ID != a.ID || taken[1].ID != b.ID {
		t.Fatalf("take = %+v, %v", taken, err)
	}
	if c, _ = s.Main(); !c.Working || len(c.MainPending()) != 0 {
		t.Fatalf("after take: %+v", c)
	}
	// The agent's own replies never count as the person's pending messages.
	s.PostMain("owner", "On it: FEN-3", true)
	if c, _ = s.Main(); len(c.MainPending()) != 0 {
		t.Fatalf("agent reply pending: %+v", c.MainPending())
	}
	more, _ := s.PostMain("shiqimei", "actually only the logo", false)
	if taken, _ = s.TakeMain(); len(taken) != 1 || taken[0].ID != more.ID {
		t.Fatalf("second take = %+v", taken)
	}
	if err := s.SetMainWorking(false); err != nil {
		t.Fatal(err)
	}
	if c, _ = s.Main(); c.Working || c.Next != 5 {
		t.Fatalf("final = %+v", c)
	}
}

func TestMainChannelKeepsTheLatest(t *testing.T) {
	s := testStore(t)
	for i := 0; i < MainKeep+3; i++ {
		s.PostMain("p", "m", false)
	}
	c, _ := s.Main()
	if len(c.Messages) != MainKeep || c.Messages[0].ID != 4 {
		t.Fatalf("kept %d from %d", len(c.Messages), c.Messages[0].ID)
	}
}

func TestMainChannelWaitWakesOnPost(t *testing.T) {
	s := testStore(t)
	c, _ := s.Main()
	go func() { time.Sleep(50 * time.Millisecond); s.PostMain("p", "hi", false) }()
	start := time.Now()
	got, err := s.WaitMain(context.Background(), c.Stamp(), 5*time.Second)
	if err != nil || len(got.Messages) != 1 || time.Since(start) > 2*time.Second {
		t.Fatalf("wait = %+v, %v after %v", got, err, time.Since(start))
	}
}

func TestMainChannelHTTP(t *testing.T) {
	s := testStore(t)
	h := s.Handler()
	post := httptest.NewRequest("POST", "/v1/main/messages", strings.NewReader(`{"author":"shiqimei","body":"hello"}`))
	post.Host = "board.fennec"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, post)
	if w.Code != http.StatusOK {
		t.Fatalf("post: %d %s", w.Code, w.Body)
	}
	get := httptest.NewRequest("GET", "/v1/main/wait/1-0", nil)
	get.Host = "board.fennec"
	w = httptest.NewRecorder()
	h.ServeHTTP(w, get)
	var c MainChannel
	if json.Unmarshal(w.Body.Bytes(), &c) != nil || len(c.Messages) != 1 || c.Messages[0].Body != "hello" || c.Messages[0].Author != "shiqimei" {
		t.Fatalf("get: %d %s", w.Code, w.Body)
	}
}

// FEN-294: the person can paste images into the main channel. They must be
// on the cloud computer first, and a message may be only images.
func TestMainChannelImages(t *testing.T) {
	s := testStore(t)
	image, err := s.SaveAttachment(attachmentFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.PostMainWith("shiqimei", "", false, []Attachment{{ID: image.ID}})
	if err != nil || len(m.Attachments) != 1 || m.Attachments[0].Width != 384 || m.Attachments[0].Thumbnail == "" {
		t.Fatalf("image message = %+v, %v", m, err)
	}
	if got, err := s.MainAttachment(image.ID); err != nil || got.ID != image.ID {
		t.Fatalf("main attachment = %+v, %v", got, err)
	}
	other := testStore(t)
	if _, err := other.PostMainWith("shiqimei", "look", false, []Attachment{image}); err == nil {
		t.Fatal("an image this computer lacks was accepted")
	}
	if _, err := other.MainAttachment(image.ID); err == nil {
		t.Fatal("found an image the channel does not have")
	}
	if c, _ := s.Main(); len(c.MainPending()) != 1 {
		t.Fatalf("an image-only message does not wake the owner agent: %+v", c)
	}
}
