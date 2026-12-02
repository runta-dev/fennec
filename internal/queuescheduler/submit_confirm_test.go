package queuescheduler

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"fennec/internal/board"
	r "fennec/internal/runtime"
)

// fakeAgent models a herdr-core terminal whose agent swallows the first
// `drops` Enters after a paste, as Claude Code does while starting up.
type fakeAgent struct {
	status        string // "" means the agent has not reported a status yet
	reportAfter   int    // terminal.get calls before a status appears
	turn          uint64
	drops         int
	pending, sent bool
	presses, gets int
	starting      int    // terminal.send calls refused while the TUI settles
	refuse        string // refuse every send with this kind
	readable      bool   // terminal.read works (otherwise it is an error)
	statusless    bool   // never reports status or advances turn (Cursor CLI)
	reads         int
}

func (a *fakeAgent) query(_ context.Context, method string, params any) (json.RawMessage, error) {
	switch method {
	case "terminal.send":
		if a.refuse != "" {
			return nil, r.HerdrRefusal(a.refuse)
		}
		if a.starting > 0 {
			a.starting--
			return nil, r.HerdrRefusal("unavailable")
		}
		a.pending = true
		turn := a.turn
		if a.drops == 0 {
			a.submit()
		} else {
			a.drops--
		}
		out := map[string]any{"turn": turn}
		if a.status != "" {
			out["started"] = a.turn > turn
		}
		return json.Marshal(out)
	case "terminal.keys":
		if keys := params.(map[string]any)["keys"].([]string); len(keys) != 1 || keys[0] != "enter" {
			return nil, errors.New("unexpected keys")
		}
		a.presses++
		if a.drops > 0 {
			a.drops--
		} else if a.pending {
			a.submit()
		}
		return json.RawMessage(`{"turn":0}`), nil
	case "terminal.read":
		a.reads++
		if !a.readable {
			return nil, errors.New("unexpected core operation terminal.read")
		}
		text := "→ \n"
		if a.pending {
			text = "→ [Pasted text #1 +35 lines]\n"
		}
		return json.Marshal(map[string]any{"text": text, "complete": true, "how": "screen"})
	case "terminal.get":
		a.gets++
		if a.status == "" && a.gets > a.reportAfter {
			a.status = "idle"
		}
		out := map[string]any{"state": "live", "turn": a.turn}
		if a.status != "" {
			out["status"] = map[string]any{"state": a.status}
		}
		return json.Marshal(out)
	}
	return nil, errors.New("unexpected core operation " + method)
}

func (a *fakeAgent) submit() {
	a.pending, a.sent = false, true
	if !a.statusless {
		a.turn++
		a.status = "working"
	}
}

func fastConfirm(t *testing.T) {
	window, poll, settle, settlePolls, resubmit := confirmWindow, confirmPoll, settleWindow, settlePoll, resubmitAfter
	confirmWindow, confirmPoll, resubmitAfter = 300*time.Millisecond, time.Millisecond, 20*time.Millisecond
	settleWindow, settlePoll = 300*time.Millisecond, time.Millisecond
	t.Cleanup(func() {
		confirmWindow, confirmPoll, settleWindow, settlePoll, resubmitAfter = window, poll, settle, settlePolls, resubmit
	})
}

func textRequest(session string) board.Request {
	return board.Request{Session: session, Messages: []board.Message{{ID: 1, Body: "fix it"}}}
}

func TestSwallowedEnterIsPressedAgainUntilTheTurnStarts(t *testing.T) {
	fastConfirm(t)
	store := board.Store{Home: t.TempDir()}
	agent := &fakeAgent{status: "done", turn: 3, drops: 1}
	if err := SendRequest(context.Background(), store, agent.query, "t1", textRequest("11111111111111111111111111111111"), "prompt"); err != nil {
		t.Fatal(err)
	}
	if !agent.sent || agent.presses != 1 {
		t.Fatalf("prompt not submitted once more: sent=%v presses=%d", agent.sent, agent.presses)
	}
}

func TestFreshAgentWithoutStatusIsNotTakenAsRunning(t *testing.T) {
	fastConfirm(t)
	store := board.Store{Home: t.TempDir()}
	// started is null at send time; the agent reports idle a moment later with
	// the prompt still unsent in its input box.
	agent := &fakeAgent{reportAfter: 2, drops: 1}
	if err := SendRequest(context.Background(), store, agent.query, "t1", textRequest("22222222222222222222222222222222"), "prompt"); err != nil {
		t.Fatal(err)
	}
	if !agent.sent {
		t.Fatal("an unsent prompt was reported as started")
	}
}

func TestUnsubmittedPromptStaysUnconfirmed(t *testing.T) {
	fastConfirm(t)
	store := board.Store{Home: t.TempDir()}
	agent := &fakeAgent{status: "idle", drops: 100}
	err := SendRequest(context.Background(), store, agent.query, "t1", textRequest("33333333333333333333333333333333"), "prompt")
	if !errors.Is(err, ErrInputUnconfirmed) {
		t.Fatal("unsubmitted prompt accepted:", err)
	}
	if agent.presses != maxResubmits {
		t.Fatalf("pressed Enter %d times, want %d", agent.presses, maxResubmits)
	}
}

func TestEnterIsNeverPressedIntoADialog(t *testing.T) {
	fastConfirm(t)
	store := board.Store{Home: t.TempDir()}
	agent := &fakeAgent{status: "blocked", drops: 1}
	err := SendRequest(context.Background(), store, agent.query, "t1", textRequest("44444444444444444444444444444444"), "prompt")
	if !errors.Is(err, ErrInputUnconfirmed) || agent.presses != 0 {
		t.Fatalf("pressed Enter into a dialog: err=%v presses=%d", err, agent.presses)
	}
}

func TestAgentWithoutStatusKeepsPreviousBehaviour(t *testing.T) {
	fastConfirm(t)
	store := board.Store{Home: t.TempDir()}
	// It never reports a status, so its turn never moves either.
	agent := &fakeAgent{reportAfter: 1 << 30, drops: 1 << 30}
	if err := SendRequest(context.Background(), store, agent.query, "t1", textRequest("55555555555555555555555555555555"), "prompt"); err != nil {
		t.Fatal("agent without status reporting now fails:", err)
	}
	if agent.presses != 0 {
		t.Fatal("pressed Enter without knowing the agent's state")
	}
}

// FEN-153: Codex animates its input box right after launch, and herdr-core
// refuses input ("unavailable", nothing typed) until the output settles.
func TestSendWaitsForAStartingAgentToSettle(t *testing.T) {
	fastConfirm(t)
	store := board.Store{Home: t.TempDir()}
	agent := &fakeAgent{status: "idle", starting: 5}
	if err := SendRequest(context.Background(), store, agent.query, "t1", textRequest("66666666666666666666666666666666"), "prompt"); err != nil {
		t.Fatal("startup refusal ended the delivery:", err)
	}
	if !agent.sent {
		t.Fatal("prompt was never typed")
	}
}

// A refusal types nothing, so it must not leave the delivery marked pending:
// that would block every later retry of the same session.
func TestRefusedSendCanBeRetried(t *testing.T) {
	fastConfirm(t)
	store := board.Store{Home: t.TempDir()}
	request := textRequest("77777777777777777777777777777777")
	agent := &fakeAgent{status: "idle", refuse: "unavailable"}
	if err := SendRequest(context.Background(), store, agent.query, "t1", request, "prompt"); !errors.Is(err, ErrInputUnconfirmed) {
		t.Fatal("refusal reported as delivered:", err)
	}
	agent.refuse = ""
	if err := SendRequest(context.Background(), store, agent.query, "t1", request, "prompt"); err != nil || !agent.sent {
		t.Fatalf("retry after a refusal did not send: err=%v sent=%v", err, agent.sent)
	}
}

// Cursor CLI reports no status, so its turn never moves. A swallowed Enter
// leaves "[Pasted text #1 +35 lines]" in the input box, and only the screen
// shows it.
func TestStatuslessAgentWithPastedPlaceholderGetsEnterAgain(t *testing.T) {
	fastConfirm(t)
	store := board.Store{Home: t.TempDir()}
	agent := &fakeAgent{statusless: true, reportAfter: 1 << 30, drops: 1, readable: true}
	if err := SendRequest(context.Background(), store, agent.query, "t1", textRequest("88888888888888888888888888888888"), "prompt"); err != nil {
		t.Fatal(err)
	}
	if !agent.sent || agent.presses != 1 {
		t.Fatalf("placeholder was not submitted once more: sent=%v presses=%d", agent.sent, agent.presses)
	}
}

func TestStatuslessAgentWithSubmittedPromptIsLeftAlone(t *testing.T) {
	fastConfirm(t)
	store := board.Store{Home: t.TempDir()}
	agent := &fakeAgent{statusless: true, reportAfter: 1 << 30, readable: true}
	if err := SendRequest(context.Background(), store, agent.query, "t1", textRequest("99999999999999999999999999999999"), "prompt"); err != nil {
		t.Fatal(err)
	}
	if agent.reads == 0 || agent.presses != 0 {
		t.Fatalf("expected screen reads without Enter presses: reads=%d presses=%d", agent.reads, agent.presses)
	}
}

func TestStatuslessAgentEnterIsBoundedAndNeverPressedBlind(t *testing.T) {
	fastConfirm(t)
	store := board.Store{Home: t.TempDir()}
	agent := &fakeAgent{statusless: true, reportAfter: 1 << 30, drops: 1 << 30, readable: true}
	if err := SendRequest(context.Background(), store, agent.query, "t1", textRequest("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), "prompt"); err != nil {
		t.Fatal(err)
	}
	if agent.presses != maxResubmits {
		t.Fatalf("pressed Enter %d times, want %d", agent.presses, maxResubmits)
	}
}
