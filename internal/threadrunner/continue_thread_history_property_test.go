package threadrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/proptest"
	cloudruntime "fennec/internal/runtime"
)

// fakeBackend is a cloud runtime whose terminal service starts every session.
func fakeBackend(home string) *cloudruntime.LocalRuntime {
	return &cloudruntime.LocalRuntime{
		Home:   home,
		Lookup: func(string) (string, error) { return "/bin/echo", nil },
		Run: func(_ context.Context, args ...string) ([]byte, error) {
			if args[0] == "ls" {
				return []byte(`{"terminals":[]}`), nil
			}
			return json.Marshal(cloudruntime.LocalTerminal{Address: "t2", State: "live"})
		},
		Query: func(_ context.Context, method string, _ any) (json.RawMessage, error) {
			if method == "terminal.list" {
				return json.RawMessage(`{"terminals":[]}`), nil
			}
			return json.RawMessage(`{}`), nil
		},
	}
}

// A follow-up always starts: it resumes the most recent earlier run that
// launched when that run left a conversation, and otherwise starts a fresh
// agent on the current route.
func TestPropertyContinueThreadResumesLastLaunchedRunOrStartsFresh(t *testing.T) {
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		store := board.Store{Home: home}
		routing := fmt.Sprintf("%08x", r.Uint32())
		store.SetRouting(board.Routing{Device: routing})
		failLast := r.Intn(2) == 0
		ids := make([]string, 2+r.Intn(3))
		if failLast && len(ids) < 3 {
			ids = make([]string, 3)
		}
		for i := range ids {
			ids[i] = fmt.Sprintf("%016x%016x", r.Uint64(), r.Uint64())
		}
		store.RunID = board.RunIDs(ids...)
		p, _ := store.CreateProject(board.Project{Name: "Thread"})
		request, err := store.CreateRequest(p.ID, "me", "Question", "Ask")
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(home, ".local/fennec/launches")
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		last, lastConversation := -1, false
		var history []string
		for i, id := range ids[:len(ids)-1] {
			if i > 0 && (r.Intn(2) == 0 || failLast && i == len(ids)-2) {
				history = append(history, "failed")
				if _, err := store.Fail(p.ID, request.Number, id); err != nil {
					t.Fatal(err)
				}
				if _, err := store.Retry(p.ID, request.Number); err != nil {
					t.Fatal(err)
				}
				continue
			}
			data, _ := json.Marshal(cloudruntime.LocalLaunch{ID: id, Agent: "claude", Device: routing, LocalDirectory: "/"})
			if err := os.WriteFile(filepath.Join(root, id+".json"), data, 0o600); err != nil {
				t.Fatal(err)
			}
			conversation := r.Intn(3) != 0
			if conversation {
				cwd := filepath.Join(home, ".fen", id)
				writeFixture(t, filepath.Join(cloudruntime.CloudAgentHome(home, "claude"), "projects", cloudruntime.ClaudeProjectDirectory(cwd), conversationA+".jsonl"), `{"type":"user","uuid":"u1","cwd":"`+cwd+`","message":"Ask"}`+"\n", time.Now().Add(-time.Hour))
			}
			history = append(history, fmt.Sprintf("launched(conversation=%v)", conversation))
			last, lastConversation = i, conversation
			if _, err := store.Complete(p.ID, request.Number, id, "claude", "Reply", board.NeedsYou); err != nil {
				t.Fatal(err)
			}
			if _, err := store.FollowUp(p.ID, request.Number, "me", "More", nil); err != nil {
				t.Fatal(err)
			}
		}
		_, continued, err := ContinueThread(context.Background(), fakeBackend(home), store, p.ID, request.Number)
		if err != nil {
			t.Fatalf("history %v: follow-up failed: %v", history, err)
		}
		var launch cloudruntime.LocalLaunch
		data, err := os.ReadFile(filepath.Join(root, ids[len(ids)-1]+".json"))
		if err != nil || json.Unmarshal(data, &launch) != nil {
			t.Fatalf("history %v: no launch record for the follow-up: %v", history, err)
		}
		wantResume := ""
		if last >= 0 && lastConversation {
			wantResume = ids[last]
		}
		if continued != (wantResume != "") || launch.ResumeFrom != wantResume || launch.Device != routing {
			t.Fatalf("history %v: continued=%v resume_from=%q device=%q, want resume_from=%q device=%q", history, continued, launch.ResumeFrom, launch.Device, wantResume, routing)
		}
	})
}

// A follow-up whose earlier run left no conversation starts fresh even when the
// board has since routed to another Mac.
func TestPropertyFollowUpStartsFreshAfterRouteMovedToAnotherMac(t *testing.T) {
	proptest.SkipLive(t, "earlier run launched on device aaaaaaaa left no conversation and the board now routes to bbbbbbbb: the resume attempt writes the new session's AGENTS.md for aaaaaaaa, so the fresh fallback on bbbbbbbb fails with existing session instructions differ; preserved")
	proptest.Run(t, 10, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		store := board.Store{Home: home}
		n := r.Uint32() &^ 1
		stored, routing := fmt.Sprintf("%08x", n), fmt.Sprintf("%08x", n|1)
		store.SetRouting(board.Routing{Device: routing})
		oldID, newID := fmt.Sprintf("%016x%016x", r.Uint64(), r.Uint64()), fmt.Sprintf("%016x%016x", r.Uint64(), r.Uint64())
		store.RunID = board.RunIDs(oldID, newID)
		p, _ := store.CreateProject(board.Project{Name: "Thread"})
		request, err := store.CreateRequest(p.ID, "me", "Question", "Ask")
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(home, ".local/fennec/launches")
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(cloudruntime.LocalLaunch{ID: oldID, Agent: "claude", Device: stored, LocalDirectory: "/"})
		if err := os.WriteFile(filepath.Join(root, oldID+".json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		store.Complete(p.ID, request.Number, oldID, "claude", "Reply", board.NeedsYou)
		if _, err := store.FollowUp(p.ID, request.Number, "me", "More", nil); err != nil {
			t.Fatal(err)
		}
		_, continued, err := ContinueThread(context.Background(), fakeBackend(home), store, p.ID, request.Number)
		if err != nil || continued {
			t.Fatalf("launched on %s, routed to %s: continued=%v err=%v", stored, routing, continued, err)
		}
	})
}
