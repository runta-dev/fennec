package board

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNeedsFollowupBackoff(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Other project"})
	if err != nil {
		t.Fatal(err)
	}
	request, err := store.CreateRequest(project.ID, "person", "Choose", "Choose a color")
	if err != nil {
		t.Fatal(err)
	}
	request, err = store.Complete(project.ID, request.Number, request.Session, request.Agent, "Blue or green? I recommend blue.", NeedsYou)
	if err != nil {
		t.Fatal(err)
	}
	since := needsSince(request)
	now := since.Add(NeedsFollowupBase - time.Second)
	store.Now = func() time.Time { return now }
	wake := func(want bool) {
		t.Helper()
		got, err := store.FollowUpNeedsYou(project.ID, "board-patrol", now)
		if err != nil || got != want {
			t.Fatalf("wake = %t, %v; want %t", got, err, want)
		}
	}
	wake(false)
	now = since.Add(NeedsFollowupBase)
	wake(true)
	text, err := store.NeedsYouContext(project.ID, now)
	if err != nil || !strings.Contains(text, "follow-up due: true") {
		t.Fatal(text, err)
	}
	now = now.Add(24 * time.Hour)
	wake(false)
	channel, _ := store.Main(project.ID)
	if len(channel.MainPending()) != 1 || len(channel.Visible().Messages) != 0 {
		t.Fatalf("channel: %+v", channel)
	}
	if _, err := store.TakeMainThrough(project.ID, channel.MainPending()[0].ID, true); err != nil {
		t.Fatal(err)
	}
	text, err = store.NeedsYouContext(project.ID, since.Add(NeedsFollowupBase))
	if err != nil || !strings.Contains(text, "follow-up due: true") {
		t.Fatal(text, err)
	}
	if _, err := store.TakeMain(project.ID); err != nil {
		t.Fatal(err)
	}
	store.SetMainWorking(project.ID, false)
	now = since.Add(3*NeedsFollowupBase - time.Second)
	wake(false)
	now = now.Add(time.Second)
	wake(true)
	if _, err := store.TakeMain(project.ID); err != nil {
		t.Fatal(err)
	}
	store.SetMainWorking(project.ID, false)
	ref := fmt.Sprintf("%s-%d", project.Key, request.Number)
	if _, err := store.PostMain(project.ID, "owner", ref+": Blue or green? I recommend blue.", true); err != nil {
		t.Fatal(err)
	}
	context, err := store.NeedsYouContext(project.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{ref, "Waiting: 1h0m0s", "I recommend blue", "last channel mention:", "thread answer or follow_up", "never invent consent"} {
		if !strings.Contains(context, want) {
			t.Fatalf("missing %q: %s", want, context)
		}
	}
	now = now.Add(4*NeedsFollowupBase - time.Second)
	wake(false)
	now = now.Add(time.Second)
	wake(true)
	if _, err := store.TakeMain(project.ID); err != nil {
		t.Fatal(err)
	}
	store.SetMainWorking(project.ID, false)
	if _, err := store.Change(project.ID, request.Number, Resolved); err != nil {
		t.Fatal(err)
	}
	now = now.Add(48 * time.Hour)
	wake(false)
	channel, _ = store.Main(project.ID)
	if len(channel.NeedsFollowups) != 0 {
		t.Fatal("retained resolved request")
	}
}

func TestNeedsFollowupCoalescesConcurrentScans(t *testing.T) {
	store := testStore(t)
	project, _ := store.CreateProject(Project{Name: "Nebula"})
	for _, title := range []string{"Choose color", "Approve purchase"} {
		request, err := store.CreateRequest(project.ID, "person", title, title)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.Complete(project.ID, request.Number, request.Session, request.Agent, title+"?", NeedsYou); err != nil {
			t.Fatal(err)
		}
	}
	now := store.now().Add(time.Hour)
	store.Now = func() time.Time { return now }
	var group sync.WaitGroup
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, err := store.FollowUpNeedsYou(project.ID, "board-patrol", now); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	channel, _ := store.Main(project.ID)
	if len(channel.MainPending()) != 1 || channel.MainPending()[0].Wake.Count != 2 {
		t.Fatalf("pending: %+v", channel.MainPending())
	}
	if _, err := store.TakeMain(project.ID); err != nil {
		t.Fatal(err)
	}
	store.SetMainWorking(project.ID, false)
	store.SetMainWorking(project.ID, true)
	if fired, err := store.FollowUpNeedsYou(project.ID, "board-patrol", now.Add(48*time.Hour)); fired || err != nil {
		t.Fatal(fired, err)
	}
	store.SetMainWorking(project.ID, false)
	store.PostMain(project.ID, "person", "Blue, and approve the purchase", false)
	if fired, err := store.FollowUpNeedsYou(project.ID, "board-patrol", now.Add(48*time.Hour)); fired || err != nil {
		t.Fatal(fired, err)
	}
}

func TestNeedsFollowupMentionsSurviveHistoryTrimming(t *testing.T) {
	store := testStore(t)
	project, _ := store.CreateProject(Project{Name: "Nebula"})
	request, _ := store.CreateRequest(project.ID, "person", "Choose", "Choose")
	request, _ = store.Complete(project.ID, request.Number, request.Session, request.Agent, "Blue?", NeedsYou)
	now := needsSince(request).Add(time.Minute)
	store.Now = func() time.Time { return now }
	store.FollowUpNeedsYou(project.ID, "board-patrol", now)
	ref := fmt.Sprintf("%s-%d", project.Key, request.Number)
	store.PostMain(project.ID, "owner", ref+"0 is unrelated", true)
	channel, _ := store.Main(project.ID)
	if !channel.NeedsFollowups[ref].LastMention.IsZero() {
		t.Fatal("matched another request")
	}
	store.PostMain(project.ID, "owner", ref+": choose blue?", true)
	_, err := store.changeMain(project.ID, func(channel *MainChannel) error {
		for range MainKeep {
			channel.Messages = append(channel.Messages, MainMessage{ID: channel.Next, Agent: true, Body: "Other update", At: now})
			channel.Next++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	channel, _ = store.Main(project.ID)
	if !channel.NeedsFollowups[ref].LastMention.Equal(now) {
		t.Fatal("lost last channel mention")
	}
	if got := (NeedsFollowup{Attempts: 100}).interval(); got != 24*time.Hour {
		t.Fatal(got)
	}
}

func TestNeedsFollowupNewQuestionAndRecordedAnswer(t *testing.T) {
	store := testStore(t)
	project, _ := store.CreateProject(Project{Name: "Nebula"})
	request, _ := store.CreateRequest(project.ID, "person", "Choose", "Choose")
	if _, err := store.Reconcile(project.ID, request.Number, request.Session, "live"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ask(project.ID, request.Number, request.Session); err != nil {
		t.Fatal(err)
	}
	question := Question{ID: "first", App: "claude-code", Kind: "question", Items: []QuestionItem{{Question: "Which color?", Options: []QuestionOption{{Label: "Blue", Description: "Recommended"}, {Label: "Green"}}}}}
	request, err := store.SetQuestion(project.ID, request.Number, request.Session, question)
	if err != nil {
		t.Fatal(err)
	}
	now := request.Question.At.Add(time.Hour)
	store.Now = func() time.Time { return now }
	if fired, err := store.FollowUpNeedsYou(project.ID, "board-patrol", now); !fired || err != nil {
		t.Fatal(fired, err)
	}
	store.TakeMain(project.ID)
	store.SetMainWorking(project.ID, false)
	text, err := store.NeedsYouContext(project.ID, now)
	if err != nil || !strings.Contains(text, "Blue: Recommended") || !strings.Contains(text, "Green:") {
		t.Fatal(text, err)
	}
	question.ID = "second"
	if _, err := store.SetQuestion(project.ID, request.Number, request.Session, question); err != nil {
		t.Fatal(err)
	}
	if fired, err := store.FollowUpNeedsYou(project.ID, "board-patrol", now); fired || err != nil {
		t.Fatal(fired, err)
	}
	now = now.Add(NeedsFollowupBase)
	if fired, err := store.FollowUpNeedsYou(project.ID, "board-patrol", now); !fired || err != nil {
		t.Fatal(fired, err)
	}
	store.TakeMain(project.ID)
	store.SetMainWorking(project.ID, false)
	if _, err := store.Answer(project.ID, request.Number, Answer{Author: "person", Question: "second", Text: "Blue"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(48 * time.Hour)
	if fired, err := store.FollowUpNeedsYou(project.ID, "board-patrol", now); fired || err != nil {
		t.Fatal(fired, err)
	}
	text, err = store.NeedsYouContext(project.ID, now)
	if err != nil || !strings.Contains(text, "An answer is already recorded") {
		t.Fatal(text, err)
	}
}

func TestNeedsFollowupSurvivesOlderChannelWriters(t *testing.T) {
	store := testStore(t)
	project, _ := store.CreateProject(Project{Name: "Nebula"})
	request, _ := store.CreateRequest(project.ID, "person", "Choose", "Choose")
	request, _ = store.Complete(project.ID, request.Number, request.Session, request.Agent, "Blue?", NeedsYou)
	now := needsSince(request).Add(NeedsFollowupBase)
	store.Now = func() time.Time { return now }
	if fired, err := store.FollowUpNeedsYou(project.ID, "board-patrol", now); !fired || err != nil {
		t.Fatal(fired, err)
	}
	store.TakeMain(project.ID)
	store.SetMainWorking(project.ID, false)
	var oldChannel map[string]any
	if err := readJSON(store.mainPath(project.ID), &oldChannel); err != nil {
		t.Fatal(err)
	}
	delete(oldChannel, "needs_followups")
	if err := writeJSON(store.mainPath(project.ID), oldChannel); err != nil {
		t.Fatal(err)
	}
	channel, err := store.Main(project.ID)
	ref := fmt.Sprintf("%s-%d", project.Key, request.Number)
	if err != nil || channel.NeedsFollowups[ref].Attempts != 1 {
		t.Fatal(channel.NeedsFollowups, err)
	}
	now = now.Add(NeedsFollowupBase)
	if fired, err := store.FollowUpNeedsYou(project.ID, "board-patrol", now); fired || err != nil {
		t.Fatal(fired, err)
	}
	if _, err := store.Change(project.ID, request.Number, Resolved); err != nil {
		t.Fatal(err)
	}
	store.FollowUpNeedsYou(project.ID, "board-patrol", now)
	var states map[string]NeedsFollowup
	if err := readJSON(filepath.Join(store.MainDir(project.ID), "needs-followups.json"), &states); err != nil || len(states) != 0 {
		t.Fatal(states, err)
	}
}
