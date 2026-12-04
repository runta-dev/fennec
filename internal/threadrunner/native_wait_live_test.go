package threadrunner

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/chatlog"
	cloudruntime "fennec/internal/runtime"
)

type isolatedWaitExecutor struct {
	CloudExecutor
	session string
}

func (executor isolatedWaitExecutor) List(ctx context.Context) ([]Session, error) {
	all, err := executor.CloudExecutor.List(ctx)
	var sessions []Session
	for _, session := range all {
		if session.ID == executor.session {
			sessions = append(sessions, session)
		}
	}
	return sessions, err
}

func TestLiveKimiBackgroundWaitReport(t *testing.T) {
	binary := os.Getenv("FENNEC_NATIVE_WAIT_BINARY")
	if binary == "" {
		t.Skip("requires an explicit live Kimi dispatch and built thread binary")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	store := board.Store{Home: t.TempDir(), Role: "cloud"}
	if err := store.SetRouting(board.Routing{Device: "fe777ace", Locations: map[string]string{"kimi": "cloud"}}); err != nil {
		t.Fatal(err)
	}
	modelCheck := board.ModelCheck
	board.ModelCheck = func(_ string, agent, model string) error { return modelCheck(home, agent, model) }
	defer func() { board.ModelCheck = modelCheck }()
	project, err := store.CreateProject(board.Project{Name: "Native wait acceptance", Workers: []board.Worker{{Agent: "kimi", On: true}}})
	if err != nil {
		t.Fatal(err)
	}
	body := "This is a narrowly scoped FEN-777 acceptance test. Do not inspect repositories, edit files, or delegate. Start exactly one Bash background task with run_in_background=true, command `sleep 20; printf FEN777_BACKGROUND_OK`, and timeout 60 seconds. Then end your turn while it is running. When its automatic completion notification arrives, use the supplied thread reply command with outcome resolved and body FEN777_BACKGROUND_OK. You must actually send that report via the command. Do not report before the background task finishes."
	model := os.Getenv("FENNEC_NATIVE_WAIT_MODEL")
	if model == "" {
		model = "magpie/kimi-code/k3.1-pro"
	}
	request, err := store.CreateRequestWith(project.ID, "test", "Kimi background completion report", body, nil, board.Choice{Agent: "kimi", Model: model, Location: "cloud"})
	if err != nil {
		t.Fatal(err)
	}
	executor := isolatedWaitExecutor{CloudExecutor{Runtime: cloudruntime.NewLocalRuntime(home), Store: store}, request.Session}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	defer func() {
		listed, _ := executor.List(context.Background())
		for _, session := range listed {
			if session.State == "live" {
				_ = executor.End(context.Background(), session.Address)
			}
		}
	}()
	command := "env HOME=" + chatlog.ShellQuote(store.Home) + " " + chatlog.ShellQuote(binary) + " thread"
	if err := executor.Start(ctx, project, request, board.RunPrompts(project, request, command)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Reconcile(project.ID, request.Number, request.Session, "live"); err != nil {
		t.Fatal(err)
	}
	previous := StallAfter
	StallAfter = 2 * time.Second
	defer func() { StallAfter = previous }()
	reader := chatlog.Local()
	scheduler := Runner{Store: store, Executor: executor, Waits: reader, OnError: func(err error) { t.Log(err) }}
	sawPending := false
	for ctx.Err() == nil {
		listed, err := executor.List(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, session := range listed {
			if stopped(session.Status) && time.Since(session.StatusAt) > StallAfter {
				pending, err := reader.Pending(session.Address, session.ID, request.Runs[0].Started)
				if until, _ := pending.Until(); err == nil && time.Now().Before(until) {
					sawPending = true
				}
			}
		}
		if err := scheduler.Step(ctx); err != nil {
			t.Fatal(err)
		}
		got, err := store.Request(project.ID, request.Number)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != board.Working {
			data, _ := json.Marshal(got)
			t.Logf("native request: %s", data)
			if !sawPending || got.Status != board.Review || !strings.Contains(got.Messages[len(got.Messages)-1].Body, "FEN777_BACKGROUND_OK") {
				t.Fatalf("pending=%v, status=%s, failure=%s", sawPending, got.Status, got.Failure)
			}
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	t.Fatal(ctx.Err())
}
