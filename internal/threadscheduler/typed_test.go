package threadscheduler

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/chatlog"
	"fennec/internal/transcript"
)

// fakeLog hands out the items appended to it once a session's cursor exists,
// like chatlog.Reader.Since: the first look only places the cursor.
type fakeLog struct {
	items map[string][]transcript.Item
	reads int
}

func (l *fakeLog) Since(_ string, session string, c chatlog.Cursor) ([]transcript.Item, chatlog.Cursor, error) {
	l.reads++
	if c.Path == "" {
		return nil, chatlog.Cursor{Path: "log", Offset: int64(len(l.items[session]))}, nil
	}
	all := l.items[session]
	return all[c.Offset:], chatlog.Cursor{Path: "log", Offset: int64(len(all))}, nil
}

func (l *fakeLog) add(session string, items ...transcript.Item) {
	if l.items == nil {
		l.items = map[string][]transcript.Item{}
	}
	l.items[session] = append(l.items[session], items...)
}

func typedFixture(t *testing.T) (board.Store, board.Project, board.Request, *steerExecutor, *fakeLog, Scheduler) {
	t.Helper()
	store := board.Store{Home: t.TempDir(), Role: "local"}
	p, _ := store.CreateProject(board.Project{Name: "Thread", Workers: []board.Worker{{Agent: "claude", On: true}}})
	store.SetPrimary(true) // the Mac starts its own runs while it is the cloud's peer
	request, _ := store.CreateRequest(p.ID, "me", "Question", "Start")
	e := &steerExecutor{}
	log := &fakeLog{}
	s := Scheduler{Store: store, Executor: e, Command: "fen", Typed: &TypedMirror{Log: log, Dir: t.TempDir(), WorkingPoll: time.Nanosecond}}
	step(t, s)
	request, _ = store.Request(p.ID, request.Number)
	if request.Status != board.Working {
		t.Fatal(request.Status)
	}
	// The run prompt is in the log before the mirror first looks.
	log.add(request.Session, transcript.Item{Kind: "user", Text: board.RunPrompt(p, request, "fen"), Time: time.Now().UnixMilli()})
	e.sessions = []Session{{ID: request.Session, State: "live", Status: "working", Address: "t1", StatusAt: time.UnixMilli(1)}}
	step(t, s)
	return store, p, request, e, log, s
}

// FEN-279: a follow-up typed in the TUI after the agent handed the request
// back joins the thread, and the request runs again in the same session;
// the agent's next reply (same run token) reports back without a new run.
func TestTypedInSessionAfterReviewJoinsThreadAndRunsAgain(t *testing.T) {
	store, p, request, e, log, s := typedFixture(t)
	if _, err := store.Complete(p.ID, request.Number, request.Session, "claude", "Done", board.Resolved); err != nil {
		t.Fatal(err)
	}
	log.add(request.Session,
		transcript.Item{Kind: "agent", Text: "Done"},
		transcript.Item{Kind: "user", Text: "also handle the empty case", Time: time.Now().UnixMilli()})
	e.sessions[0].Status, e.sessions[0].StatusAt = "working", time.UnixMilli(2)
	step(t, s)
	step(t, s)
	got, _ := store.Request(p.ID, request.Number)
	if got.Status != board.Working {
		t.Fatal(got.Status)
	}
	last := got.Messages[len(got.Messages)-1]
	if !last.InSession || last.Body != "also handle the empty case" || last.Author != "me" || last.Agent != "" {
		t.Fatalf("%+v", last)
	}
	run := got.Runs[len(got.Runs)-1]
	if run.State != "running" || run.Session != request.Session || len(run.InputUIDs) != 1 || run.InputUIDs[0] != last.UID {
		t.Fatalf("%+v", run)
	}
	if got.HasPendingFollowUp() || len(e.sent) != 0 || e.starts != 1 {
		t.Fatal("typed again or started another run", e.sent, e.starts)
	}
	n := len(got.Messages)
	if _, err := store.Complete(p.ID, request.Number, request.Session, "claude", "Handled", board.Resolved); err != nil {
		t.Fatal(err)
	}
	e.sessions[0].Status, e.sessions[0].StatusAt = "done", time.UnixMilli(3)
	step(t, s)
	got, _ = store.Request(p.ID, request.Number)
	if got.Status != board.Review || len(got.Messages) != n+1 {
		t.Fatal(got.Status, len(got.Messages))
	}
}

// A message typed while the agent works belongs to the turn in progress.
func TestTypedInSessionWhileWorkingJoinsCurrentRun(t *testing.T) {
	store, p, request, e, log, s := typedFixture(t)
	log.add(request.Session, transcript.Item{Kind: "user", Text: "use the staging db", Time: time.Now().UnixMilli()})
	step(t, s)
	got, _ := store.Request(p.ID, request.Number)
	if got.Status != board.Working || len(got.Runs) != 1 {
		t.Fatal(got.Status, len(got.Runs))
	}
	last := got.Messages[len(got.Messages)-1]
	if !last.InSession || last.Body != "use the staging db" || got.Runs[0].InputUIDs[len(got.Runs[0].InputUIDs)-1] != last.UID {
		t.Fatalf("%+v %+v", last, got.Runs[0])
	}
	if len(e.sent) != 0 {
		t.Fatal("typed back into the session", e.sent)
	}
	// Reading the same log again adds nothing.
	got2, wrote, err := store.TypedInSession(p.ID, request.Number, request.Session, []board.Typed{{Body: last.Body, At: last.At}})
	if err != nil || wrote || len(got2.Messages) != len(got.Messages) {
		t.Fatal(wrote, err)
	}
}

// What Fennec itself types into a session is not mirrored back.
func TestFennecInputIsNotMirrored(t *testing.T) {
	store, p, request, _, log, s := typedFixture(t)
	reply, _ := store.FollowUp(p.ID, request.Number, "me", "How is it going?", nil)
	now := time.Now().UnixMilli()
	log.add(request.Session,
		transcript.Item{Kind: "user", Text: board.SteerPrompt(p, reply, reply.PendingFollowUps(), "fen"), Time: now},
		transcript.Item{Kind: "user", Text: "How is it going?", Time: now},
		transcript.Item{Kind: "user", Text: "<fennec-event type=\"mac-online\">\nMac is back online.\n</fennec-event>", Time: now})
	before, _ := store.Request(p.ID, request.Number)
	step(t, s)
	got, _ := store.Request(p.ID, request.Number)
	for _, m := range got.Messages[len(before.Messages):] {
		if m.InSession {
			t.Fatalf("mirrored Fennec input: %q", m.Body)
		}
	}
}

// An idle session whose status did not change is not read again.
func TestTypedMirrorReadsOnlyOnStatusChange(t *testing.T) {
	_, _, _, e, log, s := typedFixture(t)
	s.Typed.WorkingPoll = time.Hour
	e.sessions[0].Status = "idle"
	reads := log.reads
	step(t, s)
	step(t, s)
	if log.reads != reads {
		t.Fatal("read an unchanged session", log.reads-reads)
	}
	e.sessions[0].StatusAt = time.UnixMilli(9)
	step(t, s)
	if log.reads != reads+1 {
		t.Fatal("missed a status change", log.reads-reads)
	}
}

func pngDataURL(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

// FEN-279: images pasted into the TUI join the thread as attachments, also
// when the message has no text at all.
func TestTypedInSessionKeepsImages(t *testing.T) {
	store, p, request, _, log, s := typedFixture(t)
	now := time.Now().UnixMilli()
	log.add(request.Session,
		transcript.Item{Kind: "user", Images: []string{pngDataURL(t, 40, 30)}, Time: now},
		transcript.Item{Kind: "user", Text: "this one is broken", Images: []string{pngDataURL(t, 20, 20), "data:image/png;base64,bm90IGFuIGltYWdl"}, Time: now + 1})
	before, _ := store.Request(p.ID, request.Number)
	step(t, s)
	got, _ := store.Request(p.ID, request.Number)
	added := got.Messages[len(before.Messages):]
	if len(added) != 2 {
		t.Fatalf("%+v", added)
	}
	only, both := added[0], added[1]
	if !only.InSession || only.Body != "" || len(only.Attachments) != 1 || only.Attachments[0].Width != 40 || !store.HasAttachment(only.Attachments[0]) {
		t.Fatalf("image-only message: %+v", only)
	}
	if both.Body != "this one is broken" || len(both.Attachments) != 1 || both.Attachments[0].Width != 20 {
		t.Fatalf("text and images: %+v", both)
	}
	if got.HasPendingFollowUp() {
		t.Fatal("pasted images would be typed in again")
	}
}
