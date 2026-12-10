package cli

import (
	"context"
	"errors"
	"fennec/internal/setup"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestPreinstallAgentIDs(t *testing.T) {
	if got := preinstallAgentIDs([]string{"claude", "agy", "codex", "pi"}); !reflect.DeepEqual(got, []string{"codex", "claude"}) {
		t.Fatalf("got %v, want [codex claude]", got)
	}
	if got := preinstallAgentIDs([]string{"agy", "cursor", "grok"}); len(got) != 0 {
		t.Fatalf("got %v, want empty", got)
	}
	if got := preinstallAgentIDs([]string{"claude", "cursor"}); !reflect.DeepEqual(got, []string{"claude"}) {
		t.Fatalf("got %v, want [claude]", got)
	}
}

func TestEarlyPreinstallRunsNodeThenPriorityAgents(t *testing.T) {
	nodeDone := make(chan struct{})
	var mu sync.Mutex
	installed := map[string]bool{}
	var orderErr error

	p := startEarlyPreinstall(
		context.Background(),
		[]string{"claude", "codex", "agy"},
		func(ctx context.Context) error {
			close(nodeDone)
			return nil
		},
		func(ctx context.Context, a setup.Agent) error {
			select {
			case <-nodeDone:
			default:
				mu.Lock()
				orderErr = errors.New("agent installed before node finished")
				mu.Unlock()
			}
			mu.Lock()
			installed[a.ID] = true
			mu.Unlock()
			return nil
		},
	)
	defer p.wait()

	if err := p.waitNode(context.Background()); err != nil {
		t.Fatalf("waitNode: %v", err)
	}
	for _, id := range []string{"codex", "claude"} {
		handled, err := p.waitAgent(context.Background(), id)
		if !handled || err != nil {
			t.Fatalf("waitAgent(%s) = (%v, %v), want (true, nil)", id, handled, err)
		}
	}
	if handled, err := p.waitAgent(context.Background(), "agy"); handled || err != nil {
		t.Fatalf("waitAgent(agy) = (%v, %v), want (false, nil)", handled, err)
	}
	if orderErr != nil {
		t.Fatal(orderErr)
	}
	if !installed["codex"] || !installed["claude"] || installed["agy"] {
		t.Fatalf("unexpected installed set: %v", installed)
	}
}

func TestEarlyPreinstallNodeFailureSkipsAgents(t *testing.T) {
	boom := errors.New("node download failed")
	agentCalled := false
	p := startEarlyPreinstall(
		context.Background(),
		[]string{"codex", "claude"},
		func(ctx context.Context) error { return boom },
		func(ctx context.Context, a setup.Agent) error {
			agentCalled = true
			return nil
		},
	)
	defer p.wait()

	if err := p.waitNode(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("waitNode = %v, want %v", err, boom)
	}
	if handled, err := p.waitAgent(context.Background(), "codex"); !handled || !errors.Is(err, boom) {
		t.Fatalf("waitAgent(codex) = (%v, %v), want (true, %v)", handled, err, boom)
	}
	if agentCalled {
		t.Fatal("installAgent was called after node failure")
	}
}

func TestEarlyPreinstallCancelReturnsPromptly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	p := startEarlyPreinstall(
		ctx,
		[]string{"codex"},
		func(stepCtx context.Context) error {
			close(started)
			<-stepCtx.Done()
			return stepCtx.Err()
		},
		func(ctx context.Context, a setup.Agent) error { return nil },
	)
	<-started
	cancel()
	done := make(chan struct{})
	go func() {
		p.wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("preinstall did not exit after cancellation")
	}
}

func TestEarlyPreinstallStartRemainingSkipsNodeWaitForVendorAgents(t *testing.T) {
	nodeRelease := make(chan struct{})
	cursorDone := make(chan struct{})
	opencodeStarted := make(chan struct{})

	p := startEarlyPreinstall(
		context.Background(),
		[]string{"codex", "cursor", "opencode"},
		func(ctx context.Context) error {
			<-nodeRelease
			return nil
		},
		func(ctx context.Context, a setup.Agent) error {
			if a.ID == "cursor" {
				close(cursorDone)
			}
			if a.ID == "opencode" {
				close(opencodeStarted)
			}
			return nil
		},
	)
	defer p.wait()

	p.startRemaining(context.Background(), []string{"cursor", "opencode"})

	select {
	case <-cursorDone:
	case <-time.After(time.Second):
		t.Fatal("vendor agent cursor waited for node instead of starting immediately")
	}
	select {
	case <-opencodeStarted:
		t.Fatal("npm agent opencode started before node finished")
	case <-time.After(20 * time.Millisecond):
	}

	close(nodeRelease)
	if handled, err := p.waitAgent(context.Background(), "opencode"); !handled || err != nil {
		t.Fatalf("waitAgent(opencode) = (%v, %v), want (true, nil)", handled, err)
	}
	if handled, err := p.waitAgent(context.Background(), "cursor"); !handled || err != nil {
		t.Fatalf("waitAgent(cursor) = (%v, %v), want (true, nil)", handled, err)
	}
}
