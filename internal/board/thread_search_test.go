package board

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSearchThreads(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Nebula Run", Key: "NR"})
	if err != nil {
		t.Fatal(err)
	}
	other, _ := s.CreateProject(Project{Name: "Blog", Key: "BL"})
	a, _ := s.CreateRequest(p.ID, "jordanlee", "Mark done button visibility", "The button shows under every message.")
	b, _ := s.CreateRequest(p.ID, "jordanlee", "Channel history files", "Provide day files for the owner agent.")
	c, _ := s.CreateRequest(p.ID, "jordanlee", "Dark theme", "Use the new palette.")
	s.CreateRequest(other.ID, "jordanlee", "Mark done in the blog", "Not this project's.")
	if _, err := s.Reply(p.ID, b.Number, "claude", "claude", "Done: the history now has a Mark done note, see 5f0309a."); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Change(p.ID, b.Number, Resolved); err != nil {
		t.Fatal(err)
	}

	hits, total, err := s.SearchThreads(p.ID, ThreadQuery{Text: "  MARK   done "})
	if err != nil || total != 2 || len(hits) != 2 {
		t.Fatalf("search = %+v, %d, %v", hits, total, err)
	}
	// The title match ranks first, though the other was updated later.
	if hits[0].Number != a.Number || hits[1].Number != b.Number {
		t.Fatalf("order %d, %d", hits[0].Number, hits[1].Number)
	}
	if hits[1].Field != "message #2 by claude" || !strings.Contains(hits[1].Snippet, "Mark done note") || hits[1].Status != Resolved {
		t.Fatalf("hit %+v", hits[1])
	}
	// Every word must appear, in any field.
	if _, total, _ := s.SearchThreads(p.ID, ThreadQuery{Text: "palette dark"}); total != 1 {
		t.Fatalf("palette dark: %d", total)
	}
	if _, total, _ := s.SearchThreads(p.ID, ThreadQuery{Text: "palette history"}); total != 0 {
		t.Fatalf("palette history: %d", total)
	}

	// Status filters, with the names people use.
	done, _ := ThreadStatuses([]string{"done"})
	if hits, _, _ := s.SearchThreads(p.ID, ThreadQuery{Text: "mark", Statuses: done}); len(hits) != 1 || hits[0].Number != b.Number {
		t.Fatalf("done: %+v", hits)
	}
	open, _ := ThreadStatuses([]string{"open"})
	if hits, total, _ := s.SearchThreads(p.ID, ThreadQuery{Statuses: open}); total != 2 || hits[0].Number != c.Number {
		t.Fatalf("open list: %+v", hits)
	}
	if _, err := ThreadStatuses([]string{"sleeping"}); err == nil {
		t.Fatal("unknown status accepted")
	}

	// An empty query lists, newest update first, with paging.
	hits, total, _ = s.SearchThreads(p.ID, ThreadQuery{Limit: 2})
	if total != 3 || len(hits) != 2 || hits[0].Number != b.Number {
		t.Fatalf("list %+v %d", hits, total)
	}
	if hits[0].Field != "latest" || !strings.Contains(hits[0].Snippet, "5f0309a") {
		t.Fatalf("list snippet %+v", hits[0])
	}
	if hits, _, _ := s.SearchThreads(p.ID, ThreadQuery{Offset: 2, Limit: 2}); len(hits) != 1 || hits[0].Number != a.Number {
		t.Fatalf("page 2 %+v", hits)
	}

	// Time range on Updated, or Created.
	rb, _ := s.Request(p.ID, b.Number)
	if hits, _, _ := s.SearchThreads(p.ID, ThreadQuery{Since: rb.Updated}); len(hits) != 1 || hits[0].Number != b.Number {
		t.Fatalf("since %+v", hits)
	}
	rc, _ := s.Request(p.ID, c.Number)
	if hits, _, _ := s.SearchThreads(p.ID, ThreadQuery{Until: rc.Created, ByCreated: true}); len(hits) != 2 {
		t.Fatalf("until created %+v", hits)
	}

	// A change by anyone is seen: the cache keys on the file.
	if _, err := s.FollowUp(p.ID, c.Number, "jordanlee", "Also the sidebar uses zircon blue.", nil); err != nil {
		t.Fatal(err)
	}
	if hits, _, _ := s.SearchThreads(p.ID, ThreadQuery{Text: "zircon"}); len(hits) != 1 || hits[0].Number != c.Number {
		t.Fatalf("after follow-up %+v", hits)
	}
	// Unknown projects and other ids are refused.
	if _, _, err := s.SearchThreads("../x", ThreadQuery{}); err == nil {
		t.Fatal("bad project id accepted")
	}
}

func TestSearchThreadsSnippet(t *testing.T) {
	long := strings.Repeat("前面的话。", 60) + "需要支持搜索 thread 的功能" + strings.Repeat("后面的话。", 60)
	f := newField("request", long)
	got := snippetAt(f, strings.Index(f.lower, "搜索"))
	if !strings.Contains(got, "支持搜索 thread") || !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") {
		t.Fatalf("snippet %q", got)
	}
}

// TestSearchThreadsCost: a search over a large project stays well under a
// second (FEN-350). 1,000 threads of 30 messages (~30 MB of request files).
func TestSearchThreadsCost(t *testing.T) {
	s := testStore(t)
	p, _ := s.CreateProject(Project{Name: "Big", Key: "BG"})
	dir := filepath.Join(s.projectDir(p.ID), "requests")
	os.MkdirAll(dir, 0o755)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	words := strings.Repeat("the agent changed some code and pushed it to main, then installed the build. ", 12)
	for n := 1; n <= 1000; n++ {
		r := Request{Number: n, Title: fmt.Sprintf("Thread %d", n), Status: Resolved, Author: "p", Created: at, Updated: at.Add(time.Duration(n) * time.Minute)}
		for m := 1; m <= 30; m++ {
			body := words
			if n == 777 && m == 30 {
				body += " Mark done needle"
			}
			r.Messages = append(r.Messages, Message{ID: m, Author: "claude", Agent: "claude", Body: body, At: at})
		}
		data, _ := json.Marshal(r)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%d.json", n)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	hits, _, err := s.SearchThreads(p.ID, ThreadQuery{Text: "mark done needle"})
	cold := time.Since(start)
	if err != nil || len(hits) != 1 || hits[0].Number != 777 {
		t.Fatalf("%+v %v", hits, err)
	}
	start = time.Now()
	hits, _, _ = s.SearchThreads(p.ID, ThreadQuery{Text: "mark done needle"})
	warm := time.Since(start)
	if len(hits) != 1 {
		t.Fatal(hits)
	}
	t.Logf("1000 threads: cold %v, warm %v", cold, warm)
	if warm > 300*time.Millisecond {
		t.Fatalf("warm search took %v", warm)
	}
}
