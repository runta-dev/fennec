package owner

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestCanceledRunReleasesMessagesAndRestartAnswers(t *testing.T) {
	s, project := setup(t)
	s.PostMain(project.ID, "person", "Please handle this", false)
	fake := newFakeMagpie(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	fake.answer = func(request *http.Request, query fakeRequest) map[string]any {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return textAnswer("interrupted")
		}
		if query.Messages[len(query.Messages)-1]["role"] == "tool" {
			return textAnswer("done")
		}
		return toolAnswer([2]string{"post", `{"text":"Recovered reply"}`})
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	runner := Runner{Store: s, Magpie: fake.magpie(), Agenda: AgendaConfig{Off: true}}
	go func() { finished <- runner.Run(ctx) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("model never started")
	}
	cancel()
	close(release)
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runner did not stop")
	}
	channel, _ := s.Main(project.ID)
	if len(channel.Messages) != 1 || len(channel.MainPending()) != 1 || channel.Working || channel.InFlight != nil {
		t.Fatalf("canceled work lost or posted: %+v", channel)
	}
	ctx, cancel = context.WithCancel(context.Background())
	go func() { finished <- runner.Run(ctx) }()
	waitFor(t, 5*time.Second, func() bool {
		channel, _ := s.Main(project.ID)
		return len(channel.Messages) == 2 && channel.InFlight == nil
	})
	cancel()
	<-finished
	channel, _ = s.Main(project.ID)
	for _, message := range channel.Messages[1:] {
		if message.Body != "Recovered reply" {
			t.Fatalf("unexpected reply: %+v", message)
		}
	}
}

func TestFailureNoticeDoesNotExposeDiagnostics(t *testing.T) {
	for _, failure := range []error{context.Canceled, fmt.Errorf("wrapped: %w", context.Canceled), errors.New("secret provider exception"), context.DeadlineExceeded} {
		t.Run(failure.Error(), func(t *testing.T) {
			s, project := setup(t)
			runner := Runner{Store: s}
			runner.fail(project.ID, 1, "", failure)
			channel, _ := s.Main(project.ID)
			if errors.Is(failure, context.Canceled) {
				if len(channel.Messages) != 0 {
					t.Fatal("cancellation posted")
				}
			} else if len(channel.Messages) != 1 || channel.Messages[0].Body != board.MainFailedText || channel.Messages[0].Notice != "reply_failed" {
				t.Fatalf("unsafe notice: %+v", channel.Messages)
			}
		})
	}
}

func TestRestartRecoversDurableClaim(t *testing.T) {
	s, project := setup(t)
	message, _ := s.PostMain(project.ID, "person", "Recover after a crash", false)
	s.TakeMainThrough(project.ID, message.ID, true)
	channel, _ := s.Main(project.ID)
	if channel.InFlight == nil || *channel.InFlight != 0 {
		t.Fatal("claim not persisted")
	}
	fake := newFakeMagpie(t)
	fake.answer = func(request *http.Request, query fakeRequest) map[string]any {
		if query.Messages[len(query.Messages)-1]["role"] == "tool" {
			return textAnswer("done")
		}
		return toolAnswer([2]string{"post", `{"text":"Recovered after crash"}`})
	}
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	go func() {
		finished <- (Runner{Store: s, Magpie: fake.magpie(), Agenda: AgendaConfig{Off: true}}).Run(ctx)
	}()
	waitFor(t, 5*time.Second, func() bool {
		channel, _ := s.Main(project.ID)
		return len(channel.Messages) == 2 && channel.InFlight == nil
	})
	cancel()
	<-finished
}

func TestNewInputSupersedesWithoutFailureNotice(t *testing.T) {
	s, project := setup(t)
	fake := newFakeMagpie(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	fake.answer = func(request *http.Request, query fakeRequest) map[string]any {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return textAnswer("superseded")
		}
		if query.Messages[len(query.Messages)-1]["role"] == "tool" {
			return textAnswer("done")
		}
		return toolAnswer([2]string{"post", `{"text":"Used the updated request"}`})
	}
	s.PostMain(project.ID, "person", "First request", false)
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	go func() {
		finished <- (Runner{Store: s, Magpie: fake.magpie(), Agenda: AgendaConfig{Off: true}}).Run(ctx)
	}()
	t.Cleanup(func() { cancel(); close(release); <-finished })
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("model never started")
	}
	s.PostMain(project.ID, "person", "Updated request", false)
	waitFor(t, 5*time.Second, func() bool {
		channel, _ := s.Main(project.ID)
		return len(channel.Messages) == 3 && channel.InFlight == nil
	})
	channel, _ := s.Main(project.ID)
	if channel.Messages[2].Body != "Used the updated request" || len(channel.MainPending()) != 0 {
		t.Fatalf("superseded turn: %+v", channel)
	}
}

func TestCanceledToolCannotPost(t *testing.T) {
	s, project := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	turn := run{tools: Tools{Store: s, Project: project.ID}}
	if _, err := turn.call(ctx, "post", `{"text":"Too late"}`); !errors.Is(err, context.Canceled) {
		t.Fatalf("call: %v", err)
	}
	channel, _ := s.Main(project.ID)
	if len(channel.Messages) != 0 || turn.acted {
		t.Fatal("canceled tool changed the board")
	}
}

func TestRecoveryPromptIncludesAlreadyPostedReply(t *testing.T) {
	s, project := setup(t)
	message, _ := s.PostMain(project.ID, "person", "Check the build", false)
	s.TakeMainThrough(project.ID, message.ID, true)
	s.PostMainReply(project.ID, board.MainReply{Text: "The build check is already dispatched.", Seen: message.ID})
	channel, _ := s.Main(project.ID)
	if channel.InFlight == nil || channel.Working {
		t.Fatalf("reply lost unfinished claim: %+v", channel)
	}
	s.ReleaseMain(project.ID, *channel.InFlight, channel.Handled)
	channel, _ = s.Main(project.ID)
	prompt := (Runner{Store: s}).firstPromptIn(project.ID, channel, channel.MainPending())
	if !strings.Contains(prompt, "The build check is already dispatched.") || !strings.Contains(prompt, "Do not repost these replies or repeat completed actions") {
		t.Fatalf("recovery missed prior work: %s", prompt)
	}
}
