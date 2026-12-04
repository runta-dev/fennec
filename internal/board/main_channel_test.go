package board

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMainChannelPendingAndTake(t *testing.T) {
	s := testStore(t)
	c, err := s.Main("p1")
	if err != nil || len(c.Messages) != 0 || c.Next != 1 || c.Working {
		t.Fatalf("empty channel = %+v, %v", c, err)
	}
	if _, err := s.PostMain("p1", "jordanlee", "  ", false); err != ErrInvalid {
		t.Fatalf("blank message: %v", err)
	}
	a, _ := s.PostMain("p1", "jordanlee", "fix the login bug", false)
	b, _ := s.PostMain("p1", "jordanlee", "and the logo", false)
	taken, err := s.TakeMain("p1")
	if err != nil || len(taken) != 2 || taken[0].ID != a.ID || taken[1].ID != b.ID {
		t.Fatalf("take = %+v, %v", taken, err)
	}
	if c, _ = s.Main("p1"); !c.Working || len(c.MainPending()) != 0 {
		t.Fatalf("after take: %+v", c)
	}
	// The agent's own replies never count as the person's pending messages.
	s.PostMain("p1", "owner", "On it: FEN-3", true)
	if c, _ = s.Main("p1"); len(c.MainPending()) != 0 {
		t.Fatalf("agent reply pending: %+v", c.MainPending())
	}
	more, _ := s.PostMain("p1", "jordanlee", "actually only the logo", false)
	if taken, _ = s.TakeMain("p1"); len(taken) != 1 || taken[0].ID != more.ID {
		t.Fatalf("second take = %+v", taken)
	}
	if err := s.SetMainWorking("p1", false); err != nil {
		t.Fatal(err)
	}
	if c, _ = s.Main("p1"); c.Working || c.Next != 5 {
		t.Fatalf("final = %+v", c)
	}
}

func TestMainChannelKeepsTheLatest(t *testing.T) {
	s := testStore(t)
	for i := 0; i < MainKeep+3; i++ {
		s.PostMain("p1", "p", "m", false)
	}
	c, _ := s.Main("p1")
	if len(c.Messages) != MainKeep || c.Messages[0].ID != 4 {
		t.Fatalf("kept %d from %d", len(c.Messages), c.Messages[0].ID)
	}
}

func TestMainChannelWaitWakesOnPost(t *testing.T) {
	s := testStore(t)
	c, _ := s.Main("p1")
	go func() { time.Sleep(50 * time.Millisecond); s.PostMain("p1", "p", "hi", false) }()
	start := time.Now()
	got, err := s.WaitMain(context.Background(), "p1", c.Stamp(), 5*time.Second)
	if err != nil || len(got.Messages) != 1 || time.Since(start) > 2*time.Second {
		t.Fatalf("wait = %+v, %v after %v", got, err, time.Since(start))
	}
}

func TestMainChannelHTTP(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Nebula Run", Key: "NR", Color: "#6b7cff"})
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	// A project that doesn't exist has no channel to post to.
	missing := httptest.NewRequest("POST", "/v1/projects/nope/main/messages", strings.NewReader(`{"body":"hello"}`))
	missing.Host = "board.fennec"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, missing)
	if w.Code == http.StatusOK {
		t.Fatalf("post to a missing project: %d %s", w.Code, w.Body)
	}
	post := httptest.NewRequest("POST", "/v1/projects/"+p.ID+"/main/messages", strings.NewReader(`{"author":"jordanlee","body":"hello"}`))
	post.Host = "board.fennec"
	w = httptest.NewRecorder()
	h.ServeHTTP(w, post)
	if w.Code != http.StatusOK {
		t.Fatalf("post: %d %s", w.Code, w.Body)
	}
	get := httptest.NewRequest("GET", "/v1/projects/"+p.ID+"/main/wait/1-0", nil)
	get.Host = "board.fennec"
	w = httptest.NewRecorder()
	h.ServeHTTP(w, get)
	var c MainChannel
	if json.Unmarshal(w.Body.Bytes(), &c) != nil || len(c.Messages) != 1 || c.Messages[0].Body != "hello" || c.Messages[0].Author != "jordanlee" {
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
	m, err := s.PostMainWith("p1", "jordanlee", "", false, []Attachment{{ID: image.ID}})
	if err != nil || len(m.Attachments) != 1 || m.Attachments[0].Width != 384 || m.Attachments[0].Thumbnail == "" {
		t.Fatalf("image message = %+v, %v", m, err)
	}
	if got, err := s.MainAttachment("p1", image.ID); err != nil || got.ID != image.ID {
		t.Fatalf("main attachment = %+v, %v", got, err)
	}
	other := testStore(t)
	if _, err := other.PostMainWith("p1", "jordanlee", "look", false, []Attachment{image}); err == nil {
		t.Fatal("an image this computer lacks was accepted")
	}
	if _, err := other.MainAttachment("p1", image.ID); err == nil {
		t.Fatal("found an image the channel does not have")
	}
	if c, _ := s.Main("p1"); len(c.MainPending()) != 1 {
		t.Fatalf("an image-only message does not wake the owner agent: %+v", c)
	}
}

// FEN-298: every project has its own channel; a post in one never wakes
// another's owner agent.
func TestMainChannelPerProject(t *testing.T) {
	s := testStore(t)
	s.PostMain("p1", "jordanlee", "fix the login bug", false)
	s.PostMain("p2", "jordanlee", "new blog post", false)
	s.PostMain("p2", "jordanlee", "and a photo", false)
	if taken, _ := s.TakeMain("p1"); len(taken) != 1 || taken[0].Body != "fix the login bug" {
		t.Fatalf("p1 took %+v", taken)
	}
	if c, _ := s.Main("p2"); len(c.MainPending()) != 2 || c.Working {
		t.Fatalf("p2 after p1's take: %+v", c)
	}
	if got, _ := s.MainProjects(); strings.Join(got, ",") != "p1,p2" {
		t.Fatalf("projects with a channel: %v", got)
	}
	for _, bad := range []string{"", "../x", "Main", "a/b"} {
		if _, err := s.PostMain(bad, "p", "hi", false); err != ErrInvalid {
			t.Fatalf("project %q: %v", bad, err)
		}
	}
}

// FEN-298: the board-wide channel of before moves to the project it talked
// about most, once.
func TestMainChannelMigrates(t *testing.T) {
	s := testStore(t)
	a, _ := s.CreateProject(Project{Name: "Alpha", Key: "AL", Color: "#6b7cff"})
	b, _ := s.CreateProject(Project{Name: "Beta", Key: "BE", Color: "#6b7cff"})
	old := MainChannel{Messages: []MainMessage{{ID: 1, Author: "p", Body: "how is BE-3 doing?"}, {ID: 2, Agent: true, Body: "BE-3 is working; AL-1 done"}, {ID: 3, Body: "and BE-4"}}, Next: 4, Handled: 3, Working: true}
	if err := writeJSON(s.legacyMainPath(), old); err != nil {
		t.Fatal(err)
	}
	moved, err := s.MigrateMain()
	if err != nil || moved != b.ID {
		t.Fatalf("moved to %q, %v (alpha %s)", moved, err, a.ID)
	}
	c, _ := s.Main(b.ID)
	if len(c.Messages) != 3 || c.Next != 4 || c.Working || len(c.MainPending()) != 0 {
		t.Fatalf("migrated = %+v", c)
	}
	if moved, err = s.MigrateMain(); err != nil || moved != "" {
		t.Fatalf("second migration: %q, %v", moved, err)
	}
}

// FEN-318: the head's preview is the newest message from the person or the
// owner agent, never a thread event.
func TestMainHeadPreview(t *testing.T) {
	c := MainChannel{Messages: []MainMessage{
		{ID: 1, Body: "hello"},
		{ID: 2, Agent: true, Body: "Done.\n\nFEN-3 is  in review"},
		{ID: 3, System: true, Body: "FEN-3 → review"},
	}}
	h := c.Head()
	if h.Agent != 2 || h.Preview != "Done.\n\nFEN-3 is  in review" {
		t.Fatalf("head = %+v", h)
	}
	long := MainChannel{Messages: []MainMessage{{ID: 1, Body: strings.Repeat("é", 300)}}}
	if got := []rune(long.Head().Preview); len(got) != headPreviewRunes {
		t.Fatalf("preview runes = %d", len(got))
	}
	if (MainChannel{}).Head().Preview != "" {
		t.Fatal("empty channel has a preview")
	}
}

func TestTakeMainThroughLeavesLaterPending(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "cloud"}
	p, _ := s.CreateProject(Project{Name: "Nebula Run", Key: "NR", Color: "#6b7cff"})
	a, _ := s.PostMain(p.ID, "jordanlee", "one", false)
	s.PostMain(p.ID, "jordanlee", "two", false)
	taken, err := s.TakeMainThrough(p.ID, a.ID, true)
	if err != nil || len(taken) != 1 || taken[0].Body != "one" {
		t.Fatalf("taken %+v %v", taken, err)
	}
	c, _ := s.Main(p.ID)
	if pending := c.MainPending(); len(pending) != 1 || pending[0].Body != "two" || !c.Working {
		t.Fatalf("pending %+v working %v", pending, c.Working)
	}
}

func TestProjectStampMovesWithRequests(t *testing.T) {
	s := Store{Home: t.TempDir(), Role: "cloud"}
	p, _ := s.CreateProject(Project{Name: "Nebula Run", Key: "NR", Color: "#6b7cff"})
	before := s.ProjectStamp(p.ID)
	if s.ProjectStamp(p.ID) != before {
		t.Fatal("stamp moved with no change")
	}
	if _, err := s.CreateRequest(p.ID, "jordanlee", "Post", "Write it."); err != nil {
		t.Fatal(err)
	}
	if s.ProjectStamp(p.ID) == before {
		t.Fatal("stamp did not move when a request was filed")
	}
}

// FEN-322: a client that keeps a channel it read asks only for what is
// newer than its last message, and the stamp still describes the whole
// channel.
func TestMainChannelAfter(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Delta", Key: "DE", Color: "#6b7cff"})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"one", "two", "three"} {
		if _, err := s.PostMain(p.ID, "jordanlee", body, false); err != nil {
			t.Fatal(err)
		}
	}
	h := s.Handler()
	get := func(path string) (int, MainChannel) {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "board.fennec"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var c MainChannel
		_ = json.Unmarshal(w.Body.Bytes(), &c)
		return w.Code, c
	}
	code, c := get("/v1/projects/" + p.ID + "/main/after/2")
	if code != http.StatusOK || len(c.Messages) != 1 || c.Messages[0].Body != "three" || c.Next != 4 {
		t.Fatalf("after 2: %d %+v", code, c)
	}
	if _, c = get("/v1/projects/" + p.ID + "/main/after/3"); len(c.Messages) != 0 || c.Messages == nil || c.Stamp() != "4-0" {
		t.Fatalf("after 3: %+v", c)
	}
	if _, c = get("/v1/projects/" + p.ID + "/main/after/0"); len(c.Messages) != 3 {
		t.Fatalf("after 0: %+v", c)
	}
	// The wait answers at once when the stamp is old, with only the delta.
	if _, c = get("/v1/projects/" + p.ID + "/main/wait/3-0/after/2"); len(c.Messages) != 1 || c.Messages[0].ID != 3 {
		t.Fatalf("wait after 2: %+v", c)
	}
	if code, _ = get("/v1/projects/" + p.ID + "/main/after/x"); code == http.StatusOK {
		t.Fatalf("after x: %d", code)
	}
}

// FEN-358: the channel opens on its last page and reads earlier pages as
// the person scrolls up; "older" says whether more history is left.
func TestMainChannelPage(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Pages", Key: "PG", Color: "#6b7cff"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		if _, err := s.PostMain(p.ID, "jordanlee", strconv.Itoa(i), false); err != nil {
			t.Fatal(err)
		}
	}
	h := s.Handler()
	get := func(path string) (int, MainChannel) {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "board.fennec"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var c MainChannel
		_ = json.Unmarshal(w.Body.Bytes(), &c)
		return w.Code, c
	}
	ids := func(c MainChannel) (out []int) {
		for _, m := range c.Messages {
			out = append(out, m.ID)
		}
		return out
	}
	code, c := get("/v1/projects/" + p.ID + "/main/last/2")
	if code != http.StatusOK || fmt.Sprint(ids(c)) != "[4 5]" || !c.Older || c.Stamp() != "6-0" {
		t.Fatalf("last 2: %d %+v", code, c)
	}
	if _, c = get("/v1/projects/" + p.ID + "/main/before/4/last/2"); fmt.Sprint(ids(c)) != "[2 3]" || !c.Older {
		t.Fatalf("before 4: %+v", c)
	}
	if _, c = get("/v1/projects/" + p.ID + "/main/before/2/last/2"); fmt.Sprint(ids(c)) != "[1]" || c.Older {
		t.Fatalf("before 2: %+v", c)
	}
	if _, c = get("/v1/projects/" + p.ID + "/main/before/1/last/2"); len(c.Messages) != 0 || c.Messages == nil || c.Older {
		t.Fatalf("before 1: %+v", c)
	}
	if _, c = get("/v1/projects/" + p.ID + "/main/last/50"); len(c.Messages) != 5 || c.Older {
		t.Fatalf("last 50: %+v", c)
	}
	for _, bad := range []string{"/main/last/0", "/main/last/x", "/main/before/x/last/2"} {
		if code, _ = get("/v1/projects/" + p.ID + bad); code == http.StatusOK {
			t.Fatalf("%s: %d", bad, code)
		}
	}
	// The stored channel never carries the page flag.
	stored, _ := s.Main(p.ID)
	if stored.Older {
		t.Fatal("stored older")
	}
}

// FEN-376: the bare reads carry each image's ID and size but not its
// thumbnail, which /main/thumbnails/{ids} serves for the messages named;
// the plain reads still carry it, for clients that predate it.
func TestMainChannelBareAndThumbnails(t *testing.T) {
	s := testStore(t)
	one, err := s.SaveAttachment(attachmentFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PostMain("p1", "jordanlee", "text only", false); err != nil {
		t.Fatal(err)
	}
	m, err := s.PostMainWith("p1", "jordanlee", "look", false, []Attachment{{ID: one.ID}})
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	get := func(path string) (int, []byte) {
		r := httptest.NewRequest("GET", "/v1/projects/p1"+path, nil)
		r.Host = "board.fennec"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.Bytes()
	}
	channel := func(path string) MainChannel {
		code, body := get(path)
		var c MainChannel
		if code != http.StatusOK || json.Unmarshal(body, &c) != nil {
			t.Fatalf("%s: %d %s", path, code, body)
		}
		return c
	}
	image := func(c MainChannel) Attachment {
		for _, m := range c.Messages {
			if len(m.Attachments) > 0 {
				return m.Attachments[0]
			}
		}
		t.Fatalf("no image in %+v", c)
		return Attachment{}
	}
	for _, path := range []string{"/main", "/main/last/30", "/main/after/1", "/main/wait/1-0/after/1", "/main/wait/1-0", "/main/before/99/last/30"} {
		if a := image(channel(path)); a.Thumbnail == "" {
			t.Fatalf("%s lost the thumbnail", path)
		}
		bare := image(channel("/main/bare" + strings.TrimPrefix(path, "/main")))
		if bare.Thumbnail != "" || bare.ID != one.ID || bare.Width != one.Width || bare.Height != one.Height {
			t.Fatalf("bare %s: %+v", path, bare)
		}
	}
	if c := channel("/main/bare/last/1"); len(c.Messages) != 1 || !c.Older || c.Stamp() != "3-0" {
		t.Fatalf("bare page: %+v", c)
	}
	if stored, _ := s.Main("p1"); image(stored).Thumbnail != "" {
		t.Fatal("stored channel contains thumbnail bytes")
	}
	code, body := get(fmt.Sprintf("/main/thumbnails/1.%d.99", m.ID))
	var got struct{ Thumbnails map[string]string }
	if code != http.StatusOK || json.Unmarshal(body, &got) != nil || len(got.Thumbnails) != 1 || !strings.HasPrefix(got.Thumbnails[one.ID], "data:image/jpeg;base64,") {
		t.Fatalf("thumbnails: %d %s", code, body)
	}
	for _, bad := range []string{"/main/thumbnails/x", "/main/thumbnails/0", "/main/thumbnails/1..2", "/main/thumbnails/" + strings.Repeat("1.", MainThumbnailsMax) + "1"} {
		if code, _ := get(bad); code != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, code)
		}
	}
	if code, _ := get("/main/bare/last/0"); code == http.StatusOK {
		t.Fatal("bare page accepted limit 0")
	}
}

func TestVisibleMainPageAndAfterMatchFullFilter(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "VisiblePage", Key: "VP", Color: "#6b7cff"})
	if err != nil {
		t.Fatal(err)
	}
	routineReq, err := s.CreateRequest(p.ID, "owner", "Routine check", "body")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRequestTrigger(p.ID, routineReq.Number, "patrol"); err != nil {
		t.Fatal(err)
	}
	normalReq, err := s.CreateRequest(p.ID, "jordanlee", "Normal task", "body")
	if err != nil {
		t.Fatal(err)
	}
	otherReq, err := s.CreateRequest(p.ID, "jordanlee", "Interleaved task", "body")
	if err != nil {
		t.Fatal(err)
	}
	raw := MainChannel{
		Next: 15,
		Messages: []MainMessage{
			{ID: 1, Author: "jordanlee", Body: "first"},
			{ID: 2, Author: MainEventAuthor, System: true, Quiet: true, Body: "quiet wake"},
			{ID: 3, Author: MainEventAuthor, System: true, Event: &MainEvent{Number: routineReq.Number, Status: "working"}},
			{ID: 4, Author: MainEventAuthor, System: true, Event: &MainEvent{Number: normalReq.Number, Status: "failed"}},
			{ID: 5, Author: MainEventAuthor, System: true, Event: &MainEvent{Number: otherReq.Number, Status: "review"}},
			{ID: 6, Author: MainEventAuthor, System: true, Event: &MainEvent{Number: normalReq.Number, Status: "working"}},
			{ID: 7, Author: "owner", Agent: true, Body: "reply 1"},
			{ID: 8, Author: MainEventAuthor, System: true, Event: &MainEvent{Number: routineReq.Number, Status: "resolved"}},
			{ID: 9, Author: MainEventAuthor, System: true, Event: &MainEvent{Number: normalReq.Number, Status: "failed"}},
			{ID: 10, Author: MainEventAuthor, System: true, Event: &MainEvent{Number: otherReq.Number, Status: "review"}},
			{ID: 11, Author: MainEventAuthor, System: true, Event: &MainEvent{Number: normalReq.Number, Status: "resolved"}},
			{ID: 12, Author: "jordanlee", Body: "latest"},
			{ID: 13, Author: "owner", Agent: true, Body: "latest reply"},
		},
	}
	for _, limit := range []int{1, 2, 3, 4, 5, 6, 10, 30} {
		want := s.VisibleMain(p.ID, raw).Page(0, limit)
		got := s.VisibleMainPage(p.ID, raw, 0, limit)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("limit=%d mismatch:\ngot:  %+v\nwant: %+v", limit, got, want)
		}
	}
	for _, after := range []int{0, 4, 5, 6, 9, 10, 11, 13} {
		want := s.VisibleMain(p.ID, raw).After(after)
		got := s.VisibleMainAfter(p.ID, raw, after)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("after=%d mismatch:\ngot:  %+v\nwant: %+v", after, got, want)
		}
	}
}

func TestMainHeadNotify(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Fennec", Key: "FN", Color: "#6b7cff"})
	if err != nil {
		t.Fatal(err)
	}
	silent, err := s.PostMainReply(p.ID, MainReply{Text: "Routine progress."})
	if err != nil {
		t.Fatal(err)
	}
	if silent.Notify {
		t.Fatal("default reply should be silent")
	}
	c, _ := s.Main(p.ID)
	if h := c.Head(); h.Agent != silent.ID || h.Notify != 0 {
		t.Fatalf("after silent reply: head = %+v", h)
	}
	loud, err := s.PostMainReply(p.ID, MainReply{Text: "Need your decision.", Notify: true})
	if err != nil {
		t.Fatal(err)
	}
	if !loud.Notify {
		t.Fatal("notify reply should set Notify=true")
	}
	c, _ = s.Main(p.ID)
	if h := c.Head(); h.Agent != loud.ID || h.Notify != loud.ID {
		t.Fatalf("after notify reply: head = %+v", h)
	}
	// A subsequent silent reply advances Agent without changing Notify.
	silent2, err := s.PostMainReply(p.ID, MainReply{Text: "Agenda updated.", Notify: false})
	if err != nil {
		t.Fatal(err)
	}
	c, _ = s.Main(p.ID)
	if h := c.Head(); h.Agent != silent2.ID || h.Notify != loud.ID {
		t.Fatalf("after second silent reply: head = %+v", h)
	}
}

// FEN-665: a bare read's thread events carry only what a channel row draws;
// the agent's final reply, failure, reason and question stay in the stored
// channel (Headlines must not write through the shared event).
func TestMainChannelHeadlinesDropEventDetail(t *testing.T) {
	full := &MainEvent{Ref: "FEN-1", Number: 1, Status: Review, Title: "Fix it", Agent: "claude", State: "asking", Trigger: "nightly",
		Summary: strings.Repeat("done ", 1000), Failure: "exit 1", Reason: "duplicate", Question: &Question{Text: "Which?"}}
	c := MainChannel{Messages: []MainMessage{{ID: 1, Author: "jordanlee", Body: "hi"}, {ID: 2, Author: MainEventAuthor, System: true, Event: full}}}
	got := c.Headlines()
	e := got.Messages[1].Event
	if e.Summary != "" || e.Failure != "" || e.Reason != "" || e.Question != nil {
		t.Fatalf("headline kept detail: %+v", e)
	}
	if e.Ref != "FEN-1" || e.Number != 1 || e.Status != Review || e.Title != "Fix it" || e.State != "asking" || e.Trigger != "nightly" {
		t.Fatalf("headline lost a row field: %+v", e)
	}
	if full.Summary == "" || full.Question == nil || c.Messages[1].Event != full || got.Messages[0].Body != "hi" {
		t.Fatal("Headlines changed the channel it was given")
	}
}
