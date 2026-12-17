package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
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

func TestRetitleKeepsTitleKeptRequest(t *testing.T) {
	keptSession := strings.Repeat("aa", 16)
	normalSession := strings.Repeat("bb", 16)
	s := Store{Home: t.TempDir(), RunID: RunIDs(keptSession, normalSession)}
	p, err := s.CreateProject(Project{Name: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	kept, err := s.CreateRequestWith(p.ID, "me", "agent-eval MVP (runta-mcp)", "Run the eval", nil, Choice{TitleKept: true})
	if err != nil {
		t.Fatal(err)
	}
	normal, err := s.CreateRequest(p.ID, "me", "agent-eval MVP (runta-mcp)", "Run the eval")
	if err != nil {
		t.Fatal(err)
	}
	path := s.requestPath(p.ID, kept.Number)
	beforeStat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	beforeData, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Retitle(p.ID, kept.Number, keptSession, "Agent Eval Mvp"); err != nil {
		t.Fatal(err)
	}
	afterStat, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	afterData, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(beforeStat, afterStat) || !beforeStat.ModTime().Equal(afterStat.ModTime()) || !bytes.Equal(beforeData, afterData) {
		t.Fatal("title_kept request file was modified")
	}
	if got, _ := s.Request(p.ID, kept.Number); got.Title != "agent-eval MVP (runta-mcp)" || !got.TitleKept {
		t.Fatalf("kept = %+v", got)
	}
	if err = s.Retitle(p.ID, normal.Number, normalSession, "Agent Eval Mvp"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Request(p.ID, normal.Number); got.Title != "Agent Eval Mvp" || got.TitleKept {
		t.Fatalf("normal = %+v", got)
	}
}

func TestCreateRequestHTTPTitleKept(t *testing.T) {
	s := Store{Home: t.TempDir()}
	p, err := s.CreateProject(Project{Name: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	post := httptest.NewRecorder()
	s.Handler().ServeHTTP(post, httptest.NewRequest(http.MethodPost, "http://board.fennec/v1/projects/"+p.ID+"/requests", strings.NewReader(`{"author":"me","title":"agent-eval MVP (runta-mcp)","body":"Run eval","title_kept":true}`)))
	if post.Code != http.StatusOK {
		t.Fatalf("POST kept: %d %s", post.Code, post.Body.String())
	}
	var created Request
	if err := json.Unmarshal(post.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !created.TitleKept || created.Title != "agent-eval MVP (runta-mcp)" {
		t.Fatalf("created = %+v", created)
	}
	get := httptest.NewRecorder()
	s.Handler().ServeHTTP(get, httptest.NewRequest(http.MethodGet, "http://board.fennec/v1/projects/"+p.ID+"/requests/"+strconv.Itoa(created.Number), nil))
	if get.Code != http.StatusOK {
		t.Fatalf("GET kept: %d %s", get.Code, get.Body.String())
	}
	var got Request
	if err := json.Unmarshal(get.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.TitleKept || got.Title != "agent-eval MVP (runta-mcp)" {
		t.Fatalf("got = %+v", got)
	}
	plain := httptest.NewRecorder()
	s.Handler().ServeHTTP(plain, httptest.NewRequest(http.MethodPost, "http://board.fennec/v1/projects/"+p.ID+"/requests", strings.NewReader(`{"author":"me","title":"Plain","body":"Run eval"}`)))
	if plain.Code != http.StatusOK || strings.Contains(plain.Body.String(), `"title_kept"`) {
		t.Fatalf("POST plain: %d %s", plain.Code, plain.Body.String())
	}
}
