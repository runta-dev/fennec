package owner

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestExplicitFinishPreservesResultsAndRecovery(t *testing.T) {
	for _, test := range []struct {
		name  string
		tools [][2]string
		calls int
	}{
		{"final post", [][2]string{{"post", `{"text":"Done"}`}, {"finish", `{}`}}, 1},
		{"legacy post", [][2]string{{"post", `{"text":"Done"}`}}, 2},
		{"failed action", [][2]string{{"post", `{}`}, {"finish", `{}`}}, 2},
		{"partial post", [][2]string{{"post", `{"text":"Done","review":["NR-999"]}`}, {"finish", `{}`}}, 2},
		{"not last", [][2]string{{"finish", `{}`}, {"post", `{"text":"Done"}`}}, 2},
		{"unread results", [][2]string{{"knowledge", `{"action":"list"}`}, {"finish", `{}`}}, 2},
		{"invalid finish", [][2]string{{"finish", `{"unknown":true}`}}, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, project := setup(t)
			gateway := newFakeMagpie(t)
			gateway.answer = func(_ *http.Request, request fakeRequest) map[string]any {
				response := textAnswer("Recovered")
				if len(gateway.calls()) == 1 {
					response = toolAnswer(test.tools...)
				}
				response["usage"] = map[string]any{"prompt_tokens": 1000, "completion_tokens": 50}
				return response
			}
			active := &run{magpie: gateway.magpie(), model: ClaudeModel, now: time.Now,
				tools:    Tools{Store: store, Project: project.ID, Author: "test"},
				messages: []chatMessage{{Role: "user", Content: "Complete the work"}}}
			if result := active.turn(context.Background(), nil); result.err != nil {
				t.Fatal(result.err)
			}
			if len(gateway.calls()) != test.calls {
				t.Fatalf("calls=%d, want %d", len(gateway.calls()), test.calls)
			}
			if test.calls == 1 {
				if active.context <= 1050 || len(active.messages) != 4 || active.messages[3].Role != "tool" {
					t.Fatal("pending tool results missing from reusable transcript/context estimate")
				}
				active.add([]map[string]any{{"type": "text", "text": "Continue"}})
				if result := active.turn(context.Background(), nil); result.err != nil {
					t.Fatal(result.err)
				}
				if len(gateway.calls()) != 2 || !strings.Contains(gateway.calls()[1].lastText(), "Continue") {
					t.Fatal("finished conversation cannot continue")
				}
			}
		})
	}
}

// FEN-579: a parked finish tool call is flushed before Claude Code's 120s MCP
// timeout so subsequent turns (including WebP images) arrive as normal user
// messages with inline PNG image_url blocks rather than background MCP task
// notifications that strip images to disk.
func TestFinishFlushesBeforeTimeoutAndDeliversNextImageInline(t *testing.T) {
	s, p := setup(t)
	f := newFakeMagpie(t)
	flushed := make(chan struct{}, 1)
	var mu sync.Mutex
	callNum := 0
	var sessions []string
	f.answer = func(httpReq *http.Request, req fakeRequest) map[string]any {
		mu.Lock()
		callNum++
		n := callNum
		sessions = append(sessions, httpReq.Header.Get("X-Magpie-Session"))
		mu.Unlock()
		switch n {
		case 1:
			resp := toolAnswer([2]string{"post", `{"text":"First reply"}`}, [2]string{"finish", `{}`})
			resp["usage"] = map[string]any{"prompt_tokens": 1000, "completion_tokens": 50}
			return resp
		case 2:
			// Flush call: ends with tool result for finish and no new user message.
			select {
			case flushed <- struct{}{}:
			default:
			}
			resp := textAnswer("Done.")
			resp["usage"] = map[string]any{"prompt_tokens": 1050, "completion_tokens": 10}
			return resp
		default:
			resp := textAnswer("Saw the screenshot.")
			resp["usage"] = map[string]any{"prompt_tokens": 1200, "completion_tokens": 20}
			return resp
		}
	}

	now := time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC)
	r := Runner{
		Store:            s,
		Magpie:           f.magpie(),
		sessions:         newSessionStore(),
		boards:           &boardCache{},
		clock:            func() time.Time { return now },
		Agenda:           AgendaConfig{Off: true},
		FinishFlushAfter: 40 * time.Millisecond,
		FinishReuseLimit: 105 * time.Second,
	}
	t.Cleanup(r.sessions.stopAll)

	if _, err := s.PostMain(p.ID, "jordanlee", "first message", false); err != nil {
		t.Fatal(err)
	}
	c, _ := s.Main(p.ID)
	if err := r.answer(context.Background(), p.ID, c, now); err != nil {
		t.Fatal(err)
	}

	select {
	case <-flushed:
	case <-time.After(3 * time.Second):
		t.Fatal("pending finish was not flushed before MCP timeout")
	}
	// Wait briefly for restoreAfterFlush to put the settled session back.
	deadline := time.Now().Add(2 * time.Second)
	for {
		r.sessions.mu.Lock()
		kept := r.sessions.byProject[p.ID]
		ready := kept != nil && !kept.pendingFinish
		r.sessions.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("flushed session was not restored as settled")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Send a WebP screenshot 3 minutes later: it should reuse the settled
	// session and send the image as an inline PNG data URL in a normal user
	// message (after the assistant's "Done.", not after a dangling tool call).
	now = now.Add(3 * time.Minute)
	var pngBuf bytes.Buffer
	png.Encode(&pngBuf, image.NewNRGBA(image.Rect(0, 0, 32, 24)))
	webpShot, err := s.ImportImage(pngBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PostMainWith(p.ID, "jordanlee", "why no reminder", false, []board.Attachment{{ID: webpShot.ID}}); err != nil {
		t.Fatal(err)
	}
	c, _ = s.Main(p.ID)
	if err := r.answer(context.Background(), p.ID, c, now); err != nil {
		t.Fatal(err)
	}

	calls := f.calls()
	if len(calls) != 3 {
		t.Fatalf("calls = %d, want 3 (initial finish, pre-timeout flush, next turn)", len(calls))
	}
	// The 3rd call must reuse the same session and follow an assistant turn.
	mu.Lock()
	s0, s2 := sessions[0], sessions[2]
	mu.Unlock()
	if s0 == "" || s0 != s2 {
		t.Fatalf("session changed after flush: %q vs %q", s0, s2)
	}
	msgs := calls[2].Messages
	if len(msgs) < 2 || msgs[len(msgs)-2]["role"] != "assistant" || msgs[len(msgs)-1]["role"] != "user" {
		t.Fatalf("unexpected message roles around next turn: %+v", msgs)
	}
	parts, _ := msgs[len(msgs)-1]["content"].([]any)
	foundPNG := false
	for _, raw := range parts {
		if part, _ := raw.(map[string]any); part["type"] == "image_url" {
			if url, _ := part["image_url"].(map[string]any)["url"].(string); strings.HasPrefix(url, "data:image/png;base64,") {
				foundPNG = true
			}
		}
	}
	if !foundPNG {
		t.Fatalf("next turn did not carry WebP screenshot converted to inline PNG: %#v", parts)
	}
}

// FEN-579 defense-in-depth: if a parked finish session somehow reaches the
// reuse limit without being flushed, never reuse it (avoiding a backgrounded
// MCP task notification).
func TestStalePendingFinishStartsFresh(t *testing.T) {
	s, p := setup(t)
	f := newFakeMagpie(t)
	callNum := 0
	var sessions []string
	f.answer = func(httpReq *http.Request, req fakeRequest) map[string]any {
		callNum++
		sessions = append(sessions, httpReq.Header.Get("X-Magpie-Session"))
		if callNum == 1 {
			resp := toolAnswer([2]string{"post", `{"text":"First"}`}, [2]string{"finish", `{}`})
			resp["usage"] = map[string]any{"prompt_tokens": 1000, "completion_tokens": 50}
			return resp
		}
		resp := textAnswer("Fresh reply")
		resp["usage"] = map[string]any{"prompt_tokens": 1000, "completion_tokens": 20}
		return resp
	}

	now := time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC)
	r := Runner{
		Store:            s,
		Magpie:           f.magpie(),
		sessions:         newSessionStore(),
		boards:           &boardCache{},
		clock:            func() time.Time { return now },
		Agenda:           AgendaConfig{Off: true},
		FinishFlushAfter: -1, // disable timer to test the reuse-limit guard
		FinishReuseLimit: 105 * time.Second,
	}

	if _, err := s.PostMain(p.ID, "jordanlee", "first", false); err != nil {
		t.Fatal(err)
	}
	c, _ := s.Main(p.ID)
	if err := r.answer(context.Background(), p.ID, c, now); err != nil {
		t.Fatal(err)
	}

	// Advance past the 105s guard without flushing.
	now = now.Add(2 * time.Minute)
	if _, err := s.PostMain(p.ID, "jordanlee", "second after 2m", false); err != nil {
		t.Fatal(err)
	}
	c, _ = s.Main(p.ID)
	if err := r.answer(context.Background(), p.ID, c, now); err != nil {
		t.Fatal(err)
	}

	calls := f.calls()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	if len(sessions) != 2 || sessions[0] == sessions[1] {
		t.Fatalf("stale pending finish session %v was reused after 2m", sessions)
	}
}
