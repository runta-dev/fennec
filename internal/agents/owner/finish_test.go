package owner

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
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
