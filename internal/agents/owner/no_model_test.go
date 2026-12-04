package owner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/telemetry"
)

// FEN-902: a cloud computer whose Magpie has no account the owner can use
// (a Mac without Magpie never gave it one) must not leave the person
// waiting in silence. The owner says once, in the channel, to sign in, keeps
// the message, and answers it by itself once a sign-in arrives.
func TestNoModelPostsOneSignInNoticeAndAnswersAfterSignIn(t *testing.T) {
	previousFirst, previousMax := retryFirst, retryMax
	retryFirst, retryMax = 10*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { retryFirst, retryMax = previousFirst, previousMax })
	store, project := setup(t)
	fake := newFakeMagpie(t)
	none := []string{"kimi/kimi-k3"}
	fake.listing.Store(&none)
	fake.answer = func(request *http.Request, query fakeRequest) map[string]any {
		if query.Messages[len(query.Messages)-1]["role"] == "tool" {
			return textAnswer("done")
		}
		return toolAnswer([2]string{"post", `{"text":"Answered after sign-in"}`})
	}
	store.PostMain(project.ID, "person", "Are you there?", false)
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	magpie := fake.magpie()
	go func() {
		finished <- (Runner{Store: store, Magpie: magpie, Agenda: AgendaConfig{Off: true}}).Run(ctx)
	}()
	defer func() { cancel(); <-finished }()

	notices := func() int {
		channel, _ := store.Main(project.ID)
		n := 0
		for _, m := range channel.Messages {
			if m.Agent && m.Notice == board.MainSignInNotice {
				if m.Body != board.MainSignInText {
					t.Fatalf("notice body %q", m.Body)
				}
				n++
			}
		}
		return n
	}
	waitFor(t, 8*time.Second, func() bool { return notices() == 1 })
	// More checks than the three a failing gateway gets before giving up.
	waitFor(t, 8*time.Second, func() bool { return fake.models.Load() >= 6 })
	channel, _ := store.Main(project.ID)
	if notices() != 1 || len(channel.MainPending()) != 1 || channel.Working || channel.InFlight != nil {
		t.Fatalf("retries repeated the notice or lost the message: %+v", channel)
	}
	if len(fake.calls()) != 0 {
		t.Fatalf("called a model that is not listed: %d", len(fake.calls()))
	}

	// The person signs in: Magpie now lists the owner's model.
	signedIn := []string{ClaudeModel}
	fake.listing.Store(&signedIn)
	waitFor(t, 8*time.Second, func() bool {
		channel, _ := store.Main(project.ID)
		last := channel.Messages[len(channel.Messages)-1]
		return last.Body == "Answered after sign-in" && len(channel.MainPending()) == 0 && channel.InFlight == nil
	})
	if notices() != 1 {
		t.Fatalf("notice repeated after the answer: %d", notices())
	}
	fake.listing.Store(&none)
	magpie.verified.Store(false)
	if _, err := store.PostMain(project.ID, "person", "One more question", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 8*time.Second, func() bool { return notices() == 2 })
	checks := fake.models.Load()
	waitFor(t, 8*time.Second, func() bool { return fake.models.Load() >= checks+4 })
	if notices() != 2 {
		t.Fatalf("new outage repeated the notice: %d", notices())
	}
}

func TestNoModelIsClassified(t *testing.T) {
	err := fmt.Errorf("%w: %w: listed none", errNoModel, ErrNotMagpie)
	if !errors.Is(err, errNoModel) || !errors.Is(err, ErrNotMagpie) || errors.Is(err, errUnavailable) {
		t.Fatalf("classification: %v", err)
	}
	if kind := telemetry.ErrorKind(err); kind != "no_model" {
		t.Fatalf("telemetry kind %q", kind)
	}
}

func TestNoModelNoticedUntilModelAvailable(t *testing.T) {
	person := board.MainMessage{Author: "person", Body: "hi"}
	notice := board.MainMessage{Author: "owner", Agent: true, Notice: board.MainSignInNotice, Body: board.MainSignInText}
	reply := board.MainMessage{Author: "owner", Agent: true, Body: "hello"}
	event := board.MainMessage{Author: "owner", Agent: true, System: true, Body: "Agenda updated"}
	for name, c := range map[string]struct {
		messages []board.MainMessage
		want     bool
	}{
		"none":                 {[]board.MainMessage{person}, false},
		"noticed":              {[]board.MainMessage{person, notice, person}, true},
		"noticed then event":   {[]board.MainMessage{notice, event, person}, true},
		"replied after notice": {[]board.MainMessage{notice, reply, person}, true},
		"notice after a reply": {[]board.MainMessage{reply, person, notice}, true},
	} {
		if got := noModelNoticed(board.MainChannel{Messages: c.messages}); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
	for _, noticed := range []bool{false, true} {
		if got := noModelNoticed(board.MainChannel{SignInNoticed: &noticed, Messages: []board.MainMessage{notice, reply}}); got != noticed {
			t.Errorf("persisted state %v: got %v", noticed, got)
		}
		if got := noModelNoticed(board.MainChannel{SignInNoticed: &noticed}); got != noticed {
			t.Errorf("trimmed history with persisted state %v: got %v", noticed, got)
		}
	}
}

func TestNoModelNewProjectAndRestartDoNotPostNotices(t *testing.T) {
	previousFirst, previousMax := retryFirst, retryMax
	retryFirst, retryMax = 10*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { retryFirst, retryMax = previousFirst, previousMax })
	store, empty := setup(t)
	automatic, err := store.CreateProject(board.Project{Name: "Automatic", Key: "AUTO"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.WakeOwner(automatic.ID, board.OwnerWake{Kind: "onboard"}, "Project created"); err != nil {
		t.Fatal(err)
	}
	human, err := store.CreateProject(board.Project{Name: "Human", Key: "HUM"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PostMain(human.ID, "person", "Are you there?", false); err != nil {
		t.Fatal(err)
	}
	for restart := 0; restart < 2; restart++ {
		fake := newFakeMagpie(t)
		none := []string{"kimi/kimi-k3"}
		fake.listing.Store(&none)
		ctx, cancel := context.WithCancel(context.Background())
		finished := make(chan error, 1)
		go func() {
			finished <- (Runner{Store: store, Magpie: fake.magpie(), Agenda: AgendaConfig{Off: true}}).Run(ctx)
		}()
		func() {
			defer func() { cancel(); <-finished }()
			waitFor(t, 8*time.Second, func() bool { return fake.models.Load() >= 8 })
			for project, want := range map[string]int{empty.ID: 0, automatic.ID: 0, human.ID: 1} {
				channel, err := store.Main(project)
				if err != nil {
					t.Fatal(err)
				}
				count := 0
				for _, message := range channel.Messages {
					if message.Notice == board.MainSignInNotice {
						count++
					}
				}
				if count != want {
					t.Fatalf("restart %d, project %s: got %d notices, want %d", restart, project, count, want)
				}
			}
		}()
	}
}

func TestNoModelNoticeResetsOnlyOnAvailability(t *testing.T) {
	store, project := setup(t)
	post := func(body string, agent bool) {
		t.Helper()
		if _, err := store.PostMain(project.ID, "person", body, agent); err != nil {
			t.Fatal(err)
		}
	}
	post("First question", false)
	runner := Runner{Store: store}
	runner.noteNoModel(project.ID, nil)
	if _, err := store.PostMainReply(project.ID, board.MainReply{Text: "Automatic reply"}); err != nil {
		t.Fatal(err)
	}
	post("Another question", false)
	for attempt := 0; attempt < 3; attempt++ {
		(Runner{Store: store}).noteNoModel(project.ID, nil)
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(channel.Messages) != 4 {
		t.Fatalf("repeated notice without model recovery: %+v", channel.Messages)
	}
	if err := store.SetMainModelAvailable(project.ID); err != nil {
		t.Fatal(err)
	}
	runner.noteNoModel(project.ID, nil)
	runner.noteNoModel(project.ID, nil)
	channel, err = store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(channel.Messages) != 5 || channel.Messages[4].Notice != board.MainSignInNotice {
		t.Fatalf("new outage should get exactly one notice: %+v", channel.Messages)
	}
}
