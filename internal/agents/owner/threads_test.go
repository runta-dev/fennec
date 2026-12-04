package owner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	pngenc "image/png"
	"os"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestThreadLookupTools(t *testing.T) {
	s, p := setup(t)
	tools := Tools{Store: s, Author: "jordanlee", Project: p.ID}
	var png bytes.Buffer
	pngenc.Encode(&png, image.NewNRGBA(image.Rect(0, 0, 40, 30)))
	shot, err := s.SaveAttachment(png.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	origin := &board.Origin{Author: "jordanlee", Body: "Mark done 按钮只应该出现在验收消息下面", Channel: board.OriginChannel, Messages: []int{7},
		Attachments: []board.Attachment{shot}, At: time.Now()}
	a, err := s.CreateRequestFrom(p.ID, "jordanlee", "Mark done button visibility", "Show Mark done only under review replies.", nil, board.Choice{}, origin)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.CreateRequest(p.ID, "jordanlee", "Dark theme", "Use the new palette.")
	if _, err := s.Reply(p.ID, a.Number, "claude", "claude", "Pushed 01a2a08: Mark done is only under the reply that reports the review.\nInstalled 0.3.12011413-dev."); err != nil {
		t.Fatal(err)
	}
	other, _ := s.CreateProject(board.Project{Name: "Blog", Key: "BL", Color: "#6b7cff"})
	theirs, _ := s.CreateRequest(other.ID, "jordanlee", "Mark done for posts", "Not this project's.")

	call := func(name, args string) string {
		t.Helper()
		out, err := tools.Lookup(name, json.RawMessage(args))
		if err != nil {
			t.Fatalf("%s %s: %v", name, args, err)
		}
		return out
	}
	refA, refB := fmt.Sprintf("NR-%d", a.Number), fmt.Sprintf("NR-%d", b.Number)

	out := call("thread_search", `{"query":"mark done"}`)
	if !strings.Contains(out, refA+" [needs you] Mark done button visibility") || strings.Contains(out, "BL-") || strings.Contains(out, refB) {
		t.Fatalf("search:\n%s", out)
	}
	if out := call("thread_search", `{"query":"0.3.12011413"}`); !strings.Contains(out, refA) || !strings.Contains(out, "message #2 by claude: ") {
		t.Fatalf("search in the agent's report:\n%s", out)
	}
	if out := call("thread_search", `{"query":"验收消息"}`); !strings.Contains(out, refA) || !strings.Contains(out, "request:") {
		t.Fatalf("search in the person's words:\n%s", out)
	}
	if out := call("thread_search", `{"query":"mark done","status":["done"]}`); !strings.Contains(out, "no threads match") {
		t.Fatalf("status filter:\n%s", out)
	}
	if out := call("thread_search", `{"query":"palette","since":"2000-01-01","until":"2999-12-31"}`); !strings.Contains(out, refB) {
		t.Fatalf("time range:\n%s", out)
	}
	if out := call("thread_search", `{"query":"palette","until":"2000-01-01"}`); !strings.Contains(out, "no threads match") {
		t.Fatalf("until:\n%s", out)
	}
	for _, bad := range []string{`{"query":""}`, `{"query":"x","status":["asleep"]}`, `{"query":"x","since":"yesterday"}`} {
		if _, err := tools.Lookup("thread_search", json.RawMessage(bad)); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}

	out = call("thread_list", `{"limit":1}`)
	if !strings.HasPrefix(out, refA+" ") || !strings.Contains(out, "(1–1 of 2; next page with offset 1)") {
		t.Fatalf("list:\n%s", out)
	}
	if out := call("thread_list", `{"offset":1,"limit":1}`); !strings.HasPrefix(out, refB+" ") || !strings.Contains(out, "(2–2 of 2)") {
		t.Fatalf("list page 2:\n%s", out)
	}
	if out := call("thread_list", `{"status":["open"]}`); !strings.Contains(out, refA) || !strings.Contains(out, refB) {
		t.Fatalf("open:\n%s", out)
	}

	out = call("thread_read", `{"ref":"`+strings.ToLower(refA)+`"}`)
	for _, want := range []string{
		refA + ": Mark done button visibility",
		"Status: needs you",
		"## The person's request (jordanlee,",
		"  Mark done 按钮只应该出现在验收消息下面",
		"[image " + shot.ID + ", 40×30]",
		"#1 jordanlee, the request written for the agent",
		"#2 claude, the agent's report",
		"  Installed 0.3.12011413-dev.",
		"## Status history",
		"now needs you",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("thread_read lacks %q:\n%s", want, out)
		}
	}
	if out := call("thread_read", `{"ref":"`+refA+`","offset":2,"limit":1}`); !strings.HasPrefix(out, "2: Status: needs you (updated ") || !strings.Contains(out, "read on with offset 3") {
		t.Fatalf("paged read:\n%s", out)
	}
	// Another project's thread belongs to its own owner agent.
	if _, err := tools.Lookup("thread_read", json.RawMessage(fmt.Sprintf(`{"ref":"BL-%d"}`, theirs.Number))); err == nil || !strings.Contains(err.Error(), "own owner agent") {
		t.Fatalf("other project's thread: %v", err)
	}
	if _, err := tools.Lookup("thread_read", json.RawMessage(`{"ref":"NR-999"}`)); err == nil {
		t.Fatal("missing thread read")
	}
}

// TestThreadReadLong: a long thread says in its header where the newest
// message starts, and that line number is right.
func TestThreadReadLong(t *testing.T) {
	s, p := setup(t)
	r, _ := s.CreateRequest(p.ID, "jordanlee", "Long one", strings.Repeat("line\n", 150))
	for i := 0; i < 3; i++ {
		s.FollowUp(p.ID, r.Number, "jordanlee", fmt.Sprintf("more %d\n%s", i, strings.Repeat("x\n", 20)), nil)
	}
	tools := Tools{Store: s, Author: "jordanlee", Project: p.ID}
	out, err := tools.Lookup("thread_read", json.RawMessage(fmt.Sprintf(`{"ref":"NR-%d","limit":6}`, r.Number)))
	if err != nil {
		t.Fatal(err)
	}
	var at int
	if i := strings.Index(out, "starts at line "); i < 0 {
		t.Fatalf("no hint:\n%s", out)
	} else {
		fmt.Sscanf(out[i+len("starts at line "):], "%d", &at)
	}
	got, _ := tools.Lookup("thread_read", json.RawMessage(fmt.Sprintf(`{"ref":"NR-%d","offset":%d,"limit":1}`, r.Number, at)))
	if !strings.HasPrefix(got, fmt.Sprintf("%d: ### #4 jordanlee, follow-up", at)) {
		t.Fatalf("line %d is %q", at, got)
	}
}

func TestThreadLatestKeepsRequestReportAndSubsequentMessages(t *testing.T) {
	project := board.Project{Key: "NR"}
	request := board.Request{Number: 1, Title: "Long investigation", Status: "review", Messages: []board.Message{
		{ID: 1, Body: "Original acceptance criteria"},
		{ID: 2, Agent: "codex", Body: strings.Repeat("Old investigation\n", 500)},
		{ID: 3, Body: "Earlier correction"},
		{ID: 4, Agent: "codex", Body: strings.Repeat("Latest report\n", 450)},
		{ID: 5, Body: "Latest correction"},
	}}
	latest := strings.Join(threadLatestLines(project, request), "\n")
	full := strings.Join(threadLines(project, request), "\n")
	for _, text := range []string{"Original acceptance criteria", "Latest correction", "view=full"} {
		if !strings.Contains(latest, strings.TrimRight(text, "\n")) {
			t.Fatalf("latest view lost %q", text)
		}
	}
	if strings.Count(latest, "Latest report") != 450 {
		t.Fatal("latest report truncated")
	}
	if strings.Contains(latest, "Old investigation") || strings.Contains(latest, "Earlier correction") || strings.Contains(latest, "## Status history") {
		t.Fatal("latest view includes superseded history")
	}
	if !strings.Contains(full, "Old investigation") || !strings.Contains(full, "Earlier correction") || !strings.Contains(full, "## Status history") {
		t.Fatal("full chronology changed")
	}
	if request.Messages[1].ID != 2 || len(request.Messages) != 5 {
		t.Fatal("rendering mutated the request")
	}
}

// TestLookupIsNotActing: the lookup tools reach the model, and calling one
// doesn't count as acting (that would post a fallback reply).
func TestLookupIsNotActing(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range ownerTools {
		names[tool["function"].(map[string]any)["name"].(string)] = true
	}
	for _, n := range []string{"thread_search", "thread_list", "thread_read", "thread", "post", "history_grep"} {
		if !names[n] {
			t.Fatalf("model lacks %s", n)
		}
	}
	s, p := setup(t)
	r, _ := s.CreateRequest(p.ID, "jordanlee", "Something", "Do it.")
	a := &run{tools: Tools{Store: s, Author: "jordanlee", Project: p.ID}}
	out, err := a.call(context.Background(), "thread_list", "")
	if err != nil || !strings.Contains(out, fmt.Sprintf("NR-%d [working] Something", r.Number)) || a.acted {
		t.Fatalf("thread_list = %q, %v, acted %v", out, err, a.acted)
	}
}

// TestLiveOwnerThreads runs a real owner agent (FENNEC_LIVE_OWNER=1, real
// Magpie) on a board whose answer is only in an old done thread: past the
// board in its prompt (five newest done) and past its one-line summary, so
// it has to look the thread up.
func TestLiveOwnerThreads(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_OWNER") == "" {
		t.Skip("set FENNEC_LIVE_OWNER=1 to run against the real Magpie")
	}
	s, p := setup(t)
	old, _ := s.CreateRequest(p.ID, "jordanlee", "Mark done button visibility", "Mark done shows under every message that mentions a thread.")
	s.Reply(p.ID, old.Number, "claude", "claude", strings.Repeat("Changed the channel bubbles so the button reads structured data. ", 4)+
		"Pushed as commit c0ffee42 and installed build 0.3.12011413-dev.")
	s.Change(p.ID, old.Number, board.Resolved)
	for i := 0; i < 7; i++ {
		r, _ := s.CreateRequest(p.ID, "jordanlee", fmt.Sprintf("Unrelated chore %d", i), "Tidy something.")
		s.Change(p.ID, r.Number, board.Resolved)
	}
	r := Runner{Store: s, Agenda: AgendaConfig{Off: true}} // no work session writing past the test
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runOwner(t, ctx, r)
	s.PostMain(p.ID, "jordanlee", "之前那个 Mark done 按钮的 thread 最后提交的 commit 是哪个？", false)
	waitFor(t, 4*time.Minute, func() bool {
		c, _ := s.Main(p.ID)
		return !c.Working && len(c.MainPending()) == 0 && c.Messages[len(c.Messages)-1].Agent
	})
	c, _ := s.Main(p.ID)
	answer := c.Messages[len(c.Messages)-1].Body
	t.Logf("answer: %s", answer)
	if !strings.Contains(answer, "c0ffee42") {
		t.Fatalf("the agent did not find the commit: %q", answer)
	}
	if list, _ := s.Requests(p.ID); len(list) != 8 {
		t.Fatalf("it filed a thread instead of looking one up: %d threads", len(list))
	}
}
