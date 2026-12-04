package threadscheduler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	r "fennec/internal/runtime"
)

// FEN-332: runs are given out when a request is filed. With no Launcher (as
// here), the scheduler of the run's own computer picks a starting run up.

func startingRequest(t *testing.T, store board.Store) (board.Project, board.Request) {
	t.Helper()
	p, err := store.CreateProject(board.Project{Name: "Start", Workers: []board.Worker{{Agent: "claude", On: true}}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := store.CreateRequest(p.ID, "me", "Build", "Do it")
	if err != nil {
		t.Fatal(err)
	}
	if !r.Starting() || r.Status != board.Working || r.Session == "" || r.Runs[0].ID != r.Session {
		t.Fatalf("created request is not starting: %+v", r)
	}
	return p, r
}

func lastRunState(t *testing.T, store board.Store, p board.Project, n int) (board.Request, string) {
	t.Helper()
	r, err := store.Request(p.ID, n)
	if err != nil {
		t.Fatal(err)
	}
	return r, r.Runs[len(r.Runs)-1].State
}

func TestStepStartsACreatedRequestOnce(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "cloud", RunID: board.RunIDs("calm-fox")}
	p, r := startingRequest(t, store)
	e := &executorFixture{}
	s := Scheduler{Store: store, Executor: e}
	step(t, s)
	got, state := lastRunState(t, store, p, r.Number)
	if e.starts != 1 || got.Status != board.Working || state != "running" || got.Session != "calm-fox" {
		t.Fatal(e.starts, got.Status, state, got.Session)
	}
	step(t, s)
	step(t, s)
	if e.starts != 1 {
		t.Fatal("started twice", e.starts)
	}
}

func TestStepSkipsARunWhoseStartLockIsHeld(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "cloud"}
	p, r := startingRequest(t, store)
	release, err := store.TryStartLock(r.Session)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.TryStartLock(r.Session); err != board.ErrStarting {
		t.Fatal("start lock taken twice", err)
	}
	e := &executorFixture{}
	s := Scheduler{Store: store, Executor: e}
	step(t, s)
	if got, _ := store.Request(p.ID, r.Number); e.starts != 0 || !got.Starting() {
		t.Fatal("started a run someone else is starting", e.starts, got.Status)
	}
	release()
	step(t, s)
	step(t, s)
	if got, state := lastRunState(t, store, p, r.Number); e.starts != 1 || state != "running" {
		t.Fatal(e.starts, got.Status, state)
	}
}

func TestMacStartsItsRunsOnlyAsPrimaryAndInTime(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "local"}
	store.SetRouting(board.Routing{Locations: map[string]string{"claude": "local"}})
	store.SetPrimary(false)
	p, r := startingRequest(t, store)
	if r.RunLocation != "local" {
		t.Fatal(r.RunLocation)
	}
	e := &executorFixture{}
	s := Scheduler{Store: store, Executor: e}
	step(t, s)
	if got, _ := store.Request(p.ID, r.Number); e.starts != 0 || !got.Starting() {
		t.Fatal("a Mac that is not primary started a run", e.starts)
	}
	store.SetPrimary(true)
	step(t, s)
	if _, state := lastRunState(t, store, p, r.Number); e.starts != 1 || state != "running" {
		t.Fatal(e.starts, state)
	}

	// A run that reached the Mac after StartWithin is the cloud's to fail.
	late, err := store.CreateRequest(p.ID, "me", "Late", "")
	if err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return time.Now().Add(StartWithin + time.Minute) }
	step(t, s)
	if got, _ := store.Request(p.ID, late.Number); e.starts != 1 || !got.Starting() {
		t.Fatal("the Mac started a run older than StartWithin", e.starts, got.Status)
	}
}

func TestCloudFailsAMacRunNotStartedInTime(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "local"}
	store.SetRouting(board.Routing{Locations: map[string]string{"claude": "local"}})
	p, r := startingRequest(t, store)
	store.Role = "cloud"
	if r.RunLocation != "local" {
		t.Fatal(r.RunLocation)
	}
	e := &executorFixture{}
	s := Scheduler{Store: store, Executor: e}
	step(t, s)
	if got, _ := store.Request(p.ID, r.Number); !got.Starting() {
		t.Fatal("failed a Mac run before StartWithin", got.Status)
	}
	s.Now = func() time.Time { return time.Now().Add(StartWithin + time.Second) }
	step(t, s)
	got, state := lastRunState(t, store, p, r.Number)
	if got.Status != board.Failed || state != "not_started" || e.starts != 0 {
		t.Fatal(got.Status, state, e.starts)
	}
	// The person can retry it.
	if _, err := store.Retry(p.ID, r.Number); err != nil {
		t.Fatal(err)
	}
}

func TestStartRunFailsWithoutItsImages(t *testing.T) {
	mac := board.Store{Home: t.TempDir(), Role: "local"}
	cloud := board.Store{Home: t.TempDir(), Role: "cloud"}
	mac.SetRouting(board.Routing{Locations: map[string]string{"claude": "cloud"}})
	var data bytes.Buffer
	png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	attachment, err := mac.SaveAttachment(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	p, err := mac.CreateProject(board.Project{Name: "Images"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := mac.CreateRequestWithAttachments(p.ID, "me", "Look", "", []board.Attachment{attachment})
	if err != nil {
		t.Fatal(err)
	}
	syncStores(t, mac, cloud)
	r, err = cloud.Request(p.ID, r.Number)
	if err != nil || !r.Starting() || r.RunLocation != "cloud" {
		t.Fatal(r, err)
	}
	if cloud.AttachmentsReady(r) {
		t.Skip("the sync carried the image; this fixture cannot make it missing")
	}
	e := &executorFixture{}
	if err := StartRun(context.Background(), cloud, e, "fen", p, r); err != nil {
		t.Fatal(err)
	}
	got, state := lastRunState(t, cloud, p, r.Number)
	if e.starts != 0 || got.Status != board.Failed || got.Failure != MissingImagesFailure || state != "not_started" {
		t.Fatal(e.starts, got.Status, got.Failure, state)
	}
}

func TestStartFailureIsShortOneLineAndRedacted(t *testing.T) {
	long := errors.New("launch: " + strings.Repeat("é", 400))
	got := StartFailure(long)
	if n := len([]rune(strings.TrimPrefix(got, "The session could not start: "))); n != StartFailureLimit+1 || !strings.HasSuffix(got, "…") {
		t.Fatal(n, got)
	}
	got = StartFailure(errors.New("resume failed\nOPENAI_API_KEY=abc123 Bearer abcdefghijklmnop\n\tat x"))
	if strings.ContainsAny(got, "\n\t") || strings.Contains(got, "abc123") || strings.Contains(got, "abcdefghijklmnop") {
		t.Fatal(got)
	}
	if want := "The session could not start: resume failed OPENAI_API_KEY=[REDACTED] Bearer [REDACTED] at x"; got != want {
		t.Fatal(got)
	}
	if got := StartFailure(errors.New(" \n ")); got != "The session could not start" {
		t.Fatal(got)
	}
}

type failingStart struct {
	executorFixture
	err error
}

func (e *failingStart) Start(context.Context, board.Project, board.Request, board.Prompt) error {
	return e.err
}

func TestStartRunRecordsWhyTheSessionDidNotStart(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "cloud", RunID: board.RunIDs("calm-fox", "blue-bird")}
	p, r := startingRequest(t, store)
	e := &failingStart{err: errors.New("resume cursor session: no conversation\nfound")}
	if err := StartRun(context.Background(), store, e, "fen", p, r); err != nil {
		t.Fatal(err)
	}
	got, state := lastRunState(t, store, p, r.Number)
	if got.Status != board.Unknown || state != "unknown" || got.Failure != "The session could not start: resume cursor session: no conversation found" {
		t.Fatal(got.Status, state, got.Failure)
	}
	// Still never auto-replayed: only an explicit retry after the session is
	// confirmed gone starts again.
	if _, err := store.Continue(p.ID, r.Number, "me", ""); !errors.Is(err, board.ErrConflict) {
		t.Fatal(err)
	}
}

func TestUnconfirmedInputKeepsTheGenericFailure(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "cloud", RunID: board.RunIDs("calm-fox")}
	p, r := startingRequest(t, store)
	if err := startFailed(store, p.ID, r.Number, r.Session, fmt.Errorf("typing: %w", ErrInputUnconfirmed)); err != nil {
		t.Fatal(err)
	}
	got, state := lastRunState(t, store, p, r.Number)
	if got.Status != board.Unknown || got.Failure != board.UnconfirmedFailure || state != "input_unknown" {
		t.Fatal(got.Status, got.Failure, state)
	}
}

func TestUnsubmittedReasonIsWhatFollowsTheSentinel(t *testing.T) {
	for _, test := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("typing: %w", ErrInputUnconfirmed), ""},
		{fmt.Errorf("%w: still queued in the agent's follow-ups", ErrInputUnconfirmed), "still queued in the agent's follow-ups"},
		{fmt.Errorf("%w: %v", ErrInputUnconfirmed, fmt.Errorf("%w: [Pasted text #1 +36 lines]\nis visible", ErrInputUnconfirmed)), "[Pasted text #1 +36 lines] is visible"},
	} {
		if got := unsubmittedReason(test.err); got != test.want {
			t.Errorf("%v: got %q, want %q", test.err, got, test.want)
		}
	}
}

// A session whose run already ended refuses input as "finished"; the request
// must say to start a new session, not leak the runtime's refusal.
func TestFinishedSessionRefusalSaysToStartANewSession(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "cloud", RunID: board.RunIDs("calm-fox")}
	p, req := startingRequest(t, store)
	if err := startFailed(store, p.ID, req.Number, req.Session, fmt.Errorf("%w: %w", ErrInputUnconfirmed, r.HerdrRefusal("finished"))); err != nil {
		t.Fatal(err)
	}
	got, _ := lastRunState(t, store, p, req.Number)
	if want := board.NotSubmittedPrefix + board.SessionFinishedFailure; got.Failure != want {
		t.Fatalf("failure %q, want %q", got.Failure, want)
	}
	if got := unsubmittedReason(fmt.Errorf("%w: %w", ErrInputUnconfirmed, r.HerdrRefusal("blocked"))); got != "Herdr refused input: blocked" {
		t.Fatalf("other refusals changed: %q", got)
	}
}
