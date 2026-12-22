package threadrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"fennec/internal/board"
	r "fennec/internal/runtime"
)

// sentText runs CloudExecutor.Start against a herdr fake listing terminals and
// returns the text it typed.
func sentText(t *testing.T, store board.Store, p board.Project, request board.Request, terminals string) string {
	t.Helper()
	var listing struct {
		Terminals []r.LocalTerminal `json:"terminals"`
	}
	if err := json.Unmarshal([]byte(terminals), &listing); err != nil {
		t.Fatal(err)
	}
	for index := range listing.Terminals {
		listing.Terminals[index].Labels["fennec.project"] = p.ID
		listing.Terminals[index].Labels["fennec.request"] = fmt.Sprint(request.Number)
	}
	raw, err := json.Marshal(listing)
	if err != nil {
		t.Fatal(err)
	}
	terminals = string(raw)
	text := ""
	backend := &r.LocalRuntime{Home: store.Home, Run: func(context.Context, ...string) ([]byte, error) { t.Fatal("launched a new session"); return nil, nil }}
	backend.Query = func(_ context.Context, method string, args any) (json.RawMessage, error) {
		switch method {
		case "terminal.list":
			return json.RawMessage(terminals), nil
		case "terminal.label":
			return json.RawMessage(`{}`), nil
		case "terminal.send":
			text = args.(map[string]any)["text"].(string)
			return json.RawMessage(`{}`), nil
		}
		t.Fatal(method)
		return nil, nil
	}
	if err := (CloudExecutor{Runtime: backend, Store: store}).Start(context.Background(), p, request, board.RunPrompts(p, request, "fen")); err != nil {
		t.Fatal(err)
	}
	return text
}

func TestContinuedFollowUpSendsOnlyTheNewMessage(t *testing.T) {
	store := board.Store{Home: t.TempDir(), RunID: board.RunIDs("calm-fox", "green-leaf")}
	p, _ := store.CreateProject(board.Project{Name: "Thread"})
	request, _ := store.CreateRequest(p.ID, "me", "Question", "Original long request")
	store.Complete(p.ID, request.Number, "calm-fox", "claude", "Long agent reply", board.NeedsYou)
	request, err := store.FollowUp(p.ID, request.Number, "me", "\u53d1\u65b0\u7684 testflight", nil)
	if err != nil || request.Session != "green-leaf" {
		t.Fatal(request, err)
	}
	text := sentText(t, store, p, request, `{"terminals":[{"address":"t1","state":"live","labels":{"fennec.session":"calm-fox","fennec.agent":"claude"}}]}`)
	if !strings.Contains(text, "\u53d1\u65b0\u7684 testflight") || !strings.Contains(text, " reply resolved|you|failed") || strings.Contains(text, "green-leaf") {
		t.Fatalf("%q", text)
	}
	for _, old := range []string{"Original long request", "Long agent reply", "Project knowledge"} {
		if strings.Contains(text, old) {
			t.Fatalf("resent %q: %q", old, text)
		}
	}
}

func TestOwnFreshTerminalGetsTheFullPrompt(t *testing.T) {
	store := board.Store{Home: t.TempDir(), RunID: board.RunIDs("calm-fox", "green-leaf")}
	p, _ := store.CreateProject(board.Project{Name: "Thread"})
	request, _ := store.CreateRequest(p.ID, "me", "Question", "Original long request")
	store.Complete(p.ID, request.Number, "calm-fox", "claude", "Long agent reply", board.NeedsYou)
	request, err := store.FollowUp(p.ID, request.Number, "me", "More", nil)
	if err != nil || request.Session != "green-leaf" {
		t.Fatal(request, err)
	}
	// Only this run's own terminal is live (launched fresh by an earlier
	// attempt of the same run): it holds none of the thread.
	text := sentText(t, store, p, request, `{"terminals":[{"address":"t2","state":"live","labels":{"fennec.session":"green-leaf","fennec.agent":"claude"}}]}`)
	if !strings.Contains(text, "Original long request") || !strings.Contains(text, "Project knowledge") {
		t.Fatalf("%q", text)
	}
}

// FEN-933: a short follow-up fits on the command line, but the full thread
// needed after a failed resume has to be pasted into the fresh terminal.
func TestResumeFallbackPastesLongThreadOnce(t *testing.T) {
	for _, tc := range []struct {
		name       string
		pending    bool
		loseReply  bool
		wantSends  int
		wantMarker string
	}{
		{"confirmed", false, false, 1, "done"},
		{"lost reply", false, true, 1, "pending"},
		{"already pending", true, false, 0, "pending"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store := board.Store{Home: t.TempDir()}
			p, err := store.CreateProject(board.Project{Name: "Thread"})
			if err != nil {
				t.Fatal(err)
			}
			first, err := store.CreateRequestWith(p.ID, "me", "Question", "Ask", nil, board.Choice{Agent: "codex"})
			if err != nil {
				t.Fatal(err)
			}
			backend := fakeBackend(store.Home)
			executor := CloudExecutor{Runtime: backend, Store: store}
			if err := executor.Start(ctx, p, first, board.Prompt{Full: "Ask"}); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Complete(p.ID, first.Number, first.Session, "codex", "Reply", board.Resolved); err != nil {
				t.Fatal(err)
			}
			req, err := store.FollowUp(p.ID, first.Number, "me", "More", nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.pending {
				if err := beginDelivery(store, req.Session); err != nil {
					t.Fatal(err)
				}
			}
			prompt := board.Prompt{Full: strings.Repeat("x", r.MaxLaunchPrompt+1), FollowUp: "More"}
			sends := 0
			backend.Query = func(_ context.Context, method string, params any) (json.RawMessage, error) {
				switch method {
				case "terminal.list":
					if !backend.Launched(req.Session) {
						return json.RawMessage(`{"terminals":[]}`), nil
					}
					terminal := r.LocalTerminal{Address: "t2", State: "live", Labels: map[string]string{
						"fennec.project": p.ID, "fennec.request": fmt.Sprint(req.Number),
						"fennec.agent": req.Agent, "fennec.session": req.Session,
					}}
					return json.Marshal(map[string]any{"terminals": []r.LocalTerminal{terminal}})
				case "terminal.label":
					return json.RawMessage(`{}`), nil
				case "terminal.send":
					sends++
					if strings.TrimSpace(params.(map[string]any)["text"].(string)) != prompt.Full {
						t.Fatal("fresh terminal did not receive the full prompt")
					}
					if tc.loseReply {
						return nil, errors.New("lost reply")
					}
					return json.RawMessage(`{"started":true}`), nil
				default:
					t.Fatalf("unexpected %s", method)
					return nil, nil
				}
			}
			for i := 0; i < 2; i++ {
				err := executor.Start(ctx, p, req, prompt)
				if tc.wantMarker == "pending" {
					if !errors.Is(err, ErrInputUnconfirmed) || strings.Contains(err.Error(), "image") {
						t.Fatalf("expected unconfirmed text input, got %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(deliveryMarker(store, req.Session))
				if err != nil || string(data) != tc.wantMarker || sends != tc.wantSends {
					t.Fatalf("attempt %d: sends=%d marker=%q err=%v", i+1, sends, data, err)
				}
			}
		})
	}
}
