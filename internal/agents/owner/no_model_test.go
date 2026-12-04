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
	go func() {
		finished <- (Runner{Store: store, Magpie: fake.magpie(), Agenda: AgendaConfig{Off: true}}).Run(ctx)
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

func TestNoModelNoticedUntilTheNextReply(t *testing.T) {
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
		"replied after notice": {[]board.MainMessage{notice, reply, person}, false},
		"notice after a reply": {[]board.MainMessage{reply, person, notice}, true},
	} {
		if got := noModelNoticed(c.messages); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}
