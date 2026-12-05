package owner

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// FEN-1040: filing a thread and answering about it take one model call: the
// post names the new thread as {{created}}.
func TestPostNamesThreadFiledInItsBatch(t *testing.T) {
	for _, test := range []struct {
		name  string
		tools [][2]string
		calls int
		want  string // in the channel's reply; "" for no reply
	}{
		{"created", [][2]string{
			{"thread", `{"action":"create","title":"Sidebar scroll","body":"Keep the sidebar's scroll position."}`},
			{"post", `{"text":"Filed {{created}}."}`}, {"finish", `{}`}}, 1, "Filed %s-1."},
		{"second", [][2]string{
			{"thread", `{"action":"create","title":"One","body":"First."}`},
			{"thread", `{"action":"create","title":"Two","body":"Second."}`},
			{"post", `{"text":"{{created}} and {{ created:2 }}"}`}, {"finish", `{}`}}, 1, ""},
		{"no thread", [][2]string{{"post", `{"text":"Filed {{created}}."}`}, {"finish", `{}`}}, 2, ""},
		{"failed before", [][2]string{
			{"thread", `{"action":"create","title":"","body":""}`},
			{"post", `{"text":"Done."}`}, {"finish", `{}`}}, 2, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, project := setup(t)
			gateway := newFakeMagpie(t)
			gateway.answer = func(_ *http.Request, _ fakeRequest) map[string]any {
				if len(gateway.calls()) == 1 {
					return toolAnswer(test.tools...)
				}
				return textAnswer("Recovered")
			}
			active := &run{magpie: gateway.magpie(), model: ClaudeModel, now: time.Now,
				tools:    Tools{Store: store, Project: project.ID, Author: "test"},
				messages: []chatMessage{{Role: "user", Content: "File it"}}}
			if result := active.turn(context.Background(), nil); result.err != nil {
				t.Fatal(result.err)
			}
			if len(gateway.calls()) != test.calls {
				t.Fatalf("calls=%d, want %d", len(gateway.calls()), test.calls)
			}
			c, err := store.Main(project.ID)
			if err != nil {
				t.Fatal(err)
			}
			var replies []string
			for _, m := range c.Messages {
				if m.Agent {
					replies = append(replies, m.Body)
				}
			}
			switch {
			case test.want != "":
				if want := fmt.Sprintf(test.want, project.Key); len(replies) != 1 || replies[0] != want {
					t.Fatalf("replies=%q, want %q", replies, want)
				}
			case test.name == "second":
				if want := fmt.Sprintf("%s-1 and %s-2", project.Key, project.Key); len(replies) != 1 || replies[0] != want {
					t.Fatalf("replies=%q, want %q", replies, want)
				}
			default:
				if len(replies) != 0 {
					t.Fatalf("post was sent: %q", replies)
				}
				results := gateway.calls()[1].toolResults()
				if !strings.Contains(strings.Join(results, "\n"), "not posted") {
					t.Fatalf("no refusal in %q", results)
				}
			}
		})
	}
}

// FEN-1040: consecutive lookups run at once, and their results keep the
// calls' order.
func TestConsecutiveLookupsKeepOrder(t *testing.T) {
	store, project := setup(t)
	gateway := newFakeMagpie(t)
	gateway.answer = func(_ *http.Request, _ fakeRequest) map[string]any {
		if len(gateway.calls()) == 1 {
			return toolAnswer(
				[2]string{"thread_list", `{}`},
				[2]string{"thread_read", `{"ref":"NOPE-1"}`},
				[2]string{"thread_search", `{"query":"sidebar"}`},
				[2]string{"thread", `{"action":"create","title":"Sidebar","body":"Keep scroll."}`},
				[2]string{"thread_search", `{"query":"sidebar"}`},
			)
		}
		return textAnswer("Done")
	}
	active := &run{magpie: gateway.magpie(), model: ClaudeModel, now: time.Now,
		tools:    Tools{Store: store, Project: project.ID, Author: "test"},
		messages: []chatMessage{{Role: "user", Content: "Look"}}}
	if result := active.turn(context.Background(), nil); result.err != nil {
		t.Fatal(result.err)
	}
	results := gateway.calls()[1].toolResults()
	if len(results) != 5 {
		t.Fatalf("results=%q", results)
	}
	if !strings.HasPrefix(results[1], "Error:") || strings.HasPrefix(results[0], "Error:") || strings.HasPrefix(results[2], "Error:") {
		t.Fatalf("results out of order: %q", results)
	}
	if strings.Contains(results[2], "Sidebar") || !strings.Contains(results[4], "Sidebar") {
		t.Fatalf("a lookup after the create ran before it: %q", results)
	}
}

// toolResults are the request's trailing tool results, in order.
func (q fakeRequest) toolResults() []string {
	var out []string
	for i := len(q.Messages) - 1; i >= 0 && q.Messages[i]["role"] == "tool"; i-- {
		text, _ := q.Messages[i]["content"].(string)
		out = append([]string{text}, out...)
	}
	return out
}
