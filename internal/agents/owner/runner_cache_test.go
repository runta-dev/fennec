package owner

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/board"
)

type countingMainBoard struct {
	Board
	mainCalls atomic.Int64
}

func (c *countingMainBoard) Main(project string) (board.MainChannel, error) {
	c.mainCalls.Add(1)
	return c.Board.Main(project)
}

func TestRunnerSkipsMainWhenChannelAndStampUnchanged(t *testing.T) {
	s := board.Store{Home: t.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(board.Project{Name: "IdleSkip", Key: "IS"})
	if err != nil {
		t.Fatal(err)
	}
	// Seed an already-handled channel so the project appears in MainProjects
	// without pending work.
	if _, err := s.PostMain(p.ID, "owner", "hello", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NoteMainEvents(p.ID); err != nil {
		t.Fatal(err)
	}

	counted := &countingMainBoard{Board: s}
	f := newFakeMagpie(t)
	r := Runner{
		Store:  counted,
		Magpie: f.magpie(),
		Agenda: AgendaConfig{Off: true},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- r.Run(ctx)
	}()

	// Wait for startup and initial loop iteration to settle.
	time.Sleep(200 * time.Millisecond)
	before := counted.mainCalls.Load()

	// Sleep across multiple mainPoll (1s) ticks while completely idle.
	time.Sleep(2300 * time.Millisecond)
	after := counted.mainCalls.Load()

	cancel()
	<-done

	if delta := after - before; delta > 1 {
		t.Fatalf("Runner.Run called Store.Main %d times while channel and stamp were unchanged (before=%d after=%d)", delta, before, after)
	}
}
