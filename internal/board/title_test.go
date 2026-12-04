package board

import (
	"errors"
	"strings"
	"testing"
)

func TestSessionTitle(t *testing.T) {
	session := strings.Repeat("ab", 16)
	for _, c := range []struct{ in, want string }{
		{"Fennec menubar Get Started card", "Fennec menubar Get Started card"},
		{"✳ Fix login", "Fix login"},
		{"⠙ Fix login | " + session, "Fix login"},
		{"修复暗色主题 · " + session, "修复暗色主题"},
		{"Fix login | abababab…", "Fix login"},
		{"THI-5 队列线程标题同步", "队列线程标题同步"},
		{"thi-5: Sync titles", "Sync titles"},
		{"THI-50 is another request", "THI-50 is another request"},
		{"[O3·KR1] Fix login", "Fix login"},
		{"[O2.KR1]: Sync titles", "Sync titles"},
		{"THI-5 [O4·KR1] Fix login", "Fix login"},
		{"[O4·KR1] THI-5 Fix login", "Fix login"},
		{"O1·KR2: Fix login", "Fix login"},
		{"[O3·KR1]", ""},
		{"Fix OKR rendering in Roadmap", "Fix OKR rendering in Roadmap"},
		{"(draft) plan", "(draft) plan"},
		{"", ""},
		{"✳ Claude Code", ""},
		{"codex", ""},
		{session, ""},
		{"THI-5", ""},
		{"~/.fen/" + session, ""},
		{"fennec-thread", ""},
		{"Fix\x1b login", "Fix login"},
		{strings.Repeat("长", 300), strings.Repeat("长", maxTitle)},
	} {
		if got := SessionTitle(c.in, session, "THI-5"); got != c.want {
			t.Errorf("SessionTitle(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRetitleFollowsOnlyTheWorkingSession(t *testing.T) {
	session := strings.Repeat("cd", 16)
	s := Store{Home: t.TempDir(), RunID: RunIDs(session)}
	p, _ := s.CreateProject(Project{Name: "Work"})
	text := "Sync the thread title with the session\nand keep this as the body"
	r, err := s.CreateRequest(p.ID, "me", "Sync the thread title with the session", text)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Retitle(p.ID, r.Number, "ababababababababababababababababab"[:32], "Early"); !errors.Is(err, ErrConflict) {
		t.Fatal("a session that is not the request's run must not retitle it", err)
	}
	if r.Session != session {
		t.Fatal(r.Session)
	}
	updated := r.Updated
	if err = s.Retitle(p.ID, r.Number, strings.Repeat("ef", 16), "Other"); !errors.Is(err, ErrConflict) {
		t.Fatal("another session must not retitle the request", err)
	}
	if err = s.Retitle(p.ID, r.Number, session, "Thread title sync"); err != nil {
		t.Fatal(err)
	}
	if err = s.Retitle(p.ID, r.Number, session, "bad\ntitle"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	r, _ = s.Request(p.ID, r.Number)
	if r.Title != "Thread title sync" || r.Messages[0].Body != text || !r.Updated.Equal(updated) {
		t.Fatal(r.Title, r.Messages[0].Body, r.Updated, updated)
	}
}

// FEN-330: a thread the owner agent filed keeps its title (written in the
// person's language) when the agent names its session.
func TestRetitleKeepsTheOwnerAgentsTitle(t *testing.T) {
	session := strings.Repeat("cd", 16)
	s := Store{Home: t.TempDir(), RunID: RunIDs(session)}
	p, _ := s.CreateProject(Project{Name: "Work"})
	r, err := s.CreateRequestFrom(p.ID, "me", "Carte : la demande d’origine", "Show the request on the card.", nil, Choice{},
		&Origin{Author: "me", Body: "la carte ne dit pas ce qui a été demandé", Channel: OriginChannel, Messages: []int{3}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Retitle(p.ID, r.Number, session, "card original request"); err != nil {
		t.Fatal(err)
	}
	if r, _ = s.Request(p.ID, r.Number); r.Title != "Carte : la demande d’origine" {
		t.Fatalf("title = %q", r.Title)
	}
	list, _ := s.Requests(p.ID)
	if len(list) != 1 || list[0].Snippet != "la carte ne dit pas ce qui a été demandé" || list[0].Origin != nil {
		t.Fatalf("list = %+v", list)
	}
}

// FEN-330: without an origin the list's snippet is the first message, and
// nothing when that is only the title.
func TestSnippetFallsBackToTheFirstMessage(t *testing.T) {
	s := Store{Home: t.TempDir()}
	p, _ := s.CreateProject(Project{Name: "Work"})
	s.CreateRequest(p.ID, "me", "Fix login", "Fix login\n\nIt   fails on Safari.")
	s.CreateRequest(p.ID, "me", "Only a title", "")
	list, _ := s.Requests(p.ID)
	got := map[string]string{}
	for _, r := range list {
		got[r.Title] = r.Snippet
	}
	if got["Fix login"] != "It fails on Safari." || got["Only a title"] != "" {
		t.Fatalf("snippets = %v", got)
	}
}

// FEN-908: leading OKR/KR labels are stripped from thread titles while keeping
// legitimate mentions of OKR in the title text.
func TestStripOKRPrefixAndCreateRequest(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"[O3·KR1] Fix login", "Fix login"},
		{"[O4·KR1]Fix login", "Fix login"},
		{"[O1-KR2] [O2·KR1] Fix login", "Fix login"},
		{"O2·KR1: Fix login", "Fix login"},
		{"O2.KR1 - Fix login", "Fix login"},
		{"[O3·KR1]", ""},
		{"Fix OKR rendering", "Fix OKR rendering"},
	} {
		if got := StripOKRPrefix(c.in); got != c.want {
			t.Errorf("StripOKRPrefix(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	s := Store{Home: t.TempDir()}
	p, _ := s.CreateProject(Project{Name: "Work"})
	r, err := s.CreateRequest(p.ID, "me", "[O2·KR1] Fix Apple native login", "Investigate 403 at device_key.")
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != "Fix Apple native login" {
		t.Fatalf("title = %q, want %q", r.Title, "Fix Apple native login")
	}
	kept, err := s.CreateRequest(p.ID, "me", "Fix OKR rendering", "Keep Roadmap OKR labels intact.")
	if err != nil {
		t.Fatal(err)
	}
	if kept.Title != "Fix OKR rendering" {
		t.Fatalf("title = %q, want %q", kept.Title, "Fix OKR rendering")
	}
}
