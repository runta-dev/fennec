package threadscheduler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

const kimiReadyScreen = "Welcome to Kimi Code!\nNo session yet — one will be created on your first message.\n ╭──────────────╮\n │ >            │\n ╰──────────────╯\n Never Ask  model thinking: high\n context: 0% (0/977k)\n"

func TestKimiMissingModelReportedWithoutEnterRetries(t *testing.T) {
	fastConfirm(t)
	screen := strings.Replace(kimiReadyScreen, "\n ╭", "\n Error: Failed to start a session: Model \"kimi-code/k3\" is not configured in config.toml.\n ╭", 1)
	reads := 0
	query := func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		switch method {
		case "terminal.get":
			return json.RawMessage(`{"state":"live","turn":0,"status":{"app":"kimi-code","state":"idle"}}`), nil
		case "terminal.read":
			reads++
			return json.Marshal(map[string]any{"text": screen})
		default:
			t.Fatal("must not type or retry Enter after a model failure", method)
			return nil, nil
		}
	}
	err := confirmReceipt(context.Background(), query, "t1", json.RawMessage(`{"started":false,"turn":0}`), true)
	if err == nil || !strings.Contains(err.Error(), `model "kimi-code/k3" is not configured`) || reads != 1 {
		t.Fatalf("expected immediate model failure, got reads=%d err=%v", reads, err)
	}
	err = waitForKimiInput(context.Background(), query, "t1")
	if err == nil || !strings.Contains(err.Error(), `model "kimi-code/k3" is not configured`) || reads != 2 {
		t.Fatalf("accepted a composer already showing a model failure: reads=%d err=%v", reads, err)
	}
}

func TestKimiStartFailureRequiresFreshComposerAndSpecificError(t *testing.T) {
	errorLine := `Error: Failed to start a session: Model "kimi-code/k3" is not configured in config.toml.`
	for _, screen := range []string{errorLine, kimiReadyScreen, strings.Replace(kimiReadyScreen, "No session yet", "A completed conversation", 1) + errorLine, kimiReadyScreen + "Error: an unrelated tool failed"} {
		if failure := kimiStartFailure(screen); failure != "" {
			t.Fatalf("misclassified screen: %q", failure)
		}
	}
}

func TestKimiInputReady(t *testing.T) {
	for _, screen := range []string{"", "Preparing Kimi Code…", "Handle request FEN-745\n", "Welcome to Kimi Code!\nNo session yet", "╭────╮\n│ >  │\n╰────╯", strings.ReplaceAll(kimiReadyScreen, "Never Ask", "Trust this folder?")} {
		if kimiInputReady(screen) {
			t.Fatalf("accepted startup or dialog screen: %q", screen)
		}
	}
	for _, mode := range []string{"Never Ask", "Ask When Needed", "Plan"} {
		if !kimiInputReady(strings.ReplaceAll(kimiReadyScreen, "Never Ask", mode)) {
			t.Fatalf("missed ready composer in %s", mode)
		}
	}
}

func TestKimiDeliveryWaitsForComposerDespiteIdleStatus(t *testing.T) {
	oldPoll := settlePoll
	settlePoll = time.Millisecond
	t.Cleanup(func() { settlePoll = oldPoll })
	store := board.Store{Home: t.TempDir()}
	request := board.Request{Agent: "kimi", Session: strings.Repeat("a", 32)}
	reads, sends := 0, 0
	query := func(_ context.Context, method string, params any) (json.RawMessage, error) {
		switch method {
		case "terminal.get":
			return json.RawMessage(`{"state":"live","turn":0,"status":{"app":"kimi-code","state":"idle"}}`), nil
		case "terminal.read":
			reads++
			text := ""
			if reads == 2 {
				text = "Preparing Kimi Code…"
			} else if reads >= 3 {
				text = kimiReadyScreen
			}
			return json.Marshal(map[string]any{"text": text})
		case "terminal.send":
			sends++
			if reads < 3 || strings.TrimSpace(params.(map[string]any)["text"].(string)) != "task" {
				t.Fatal("typed before the composer was ready or changed the prompt")
			}
			return json.RawMessage(`{"started":true,"turn":0}`), nil
		}
		return nil, errors.New("unexpected operation " + method)
	}
	if err := SendRequest(context.Background(), store, query, "t1", request, "task"); err != nil {
		t.Fatal(err)
	}
	if err := SendRequest(context.Background(), store, query, "t1", request, "task"); err != nil || sends != 1 || reads != 3 {
		t.Fatalf("replayed delivery: sends=%d reads=%d err=%v", sends, reads, err)
	}
}

func TestKimiNotReadyNeverTypesOrLeavesPendingDelivery(t *testing.T) {
	oldWindow := settleWindow
	settleWindow = 0
	t.Cleanup(func() { settleWindow = oldWindow })
	for _, failure := range []string{"timeout", "finished", "read failed", "invalid screen", "cancelled"} {
		t.Run(failure, func(t *testing.T) {
			settleWindow = 0
			if failure == "cancelled" {
				settleWindow = time.Minute
			}
			store := board.Store{Home: t.TempDir()}
			request := board.Request{Agent: "kimi", Session: strings.Repeat("b", 32)}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			query := func(_ context.Context, method string, _ any) (json.RawMessage, error) {
				switch method {
				case "terminal.get":
					if failure == "finished" {
						return json.RawMessage(`{"state":"finished"}`), nil
					}
					return json.RawMessage(`{"state":"live"}`), nil
				case "terminal.read":
					if failure == "read failed" {
						return nil, errors.New("unreadable")
					}
					if failure == "invalid screen" {
						return json.RawMessage(`{`), nil
					}
					if failure == "cancelled" {
						cancel()
					}
					return json.RawMessage(`{"text":"Preparing Kimi Code…"}`), nil
				default:
					t.Fatal("typed input before readiness", method)
					return nil, nil
				}
			}
			err := SendRequest(ctx, store, query, "t1", request, "task")
			if !errors.Is(err, ErrInputUnconfirmed) {
				t.Fatalf("expected unconfirmed input, got %v", err)
			}
			if _, err := os.Stat(deliveryMarker(store, request.Session)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("readiness failure left an ambiguous delivery marker: %v", err)
			}
		})
	}
}
