package cli

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestConfirmedProviderNegativeEvidence(t *testing.T) {
	since := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, raw string
		want      bool
	}{
		{"signed out", `{"providers":[],"excluded":[{"agent":"codex","signedOut":true}]}`, true},
		{"keychain pending", `{"providers":[],"excluded":[{"agent":"codex","signedOut":true,"retry":true}]}`, false},
		{"fetching", `{"fetching":true,"providers":[],"excluded":[{"agent":"codex","signedOut":true}]}`, false},
		{"cached", `{"last":true,"providers":[],"excluded":[{"agent":"codex","signedOut":true}]}`, false},
		{"read error", `{"fileError":"unreadable","providers":[],"excluded":[{"agent":"codex","signedOut":true}]}`, false},
		{"missing", `{"providers":[]}`, false},
		{"malformed", `{"providers":`, false},
		{"unknown schema", `{}`, false},
		{"disabled", `{"providers":[{"id":"codex","off":true}]}`, true},
		{"select none", `{"providers":[{"id":"codex","noModels":true}]}`, true},
		{"empty loading", `{"providers":[{"id":"codex","models":[]}]}`, false},
		{"empty fetched", `{"providers":[{"id":"codex","models":[],"fetched":"2026-12-09T10:00:01Z"}]}`, true},
		{"old empty", `{"providers":[{"id":"codex","models":[],"fetched":"2026-12-09T09:59:59Z"}]}`, false},
		{"failed fetch", `{"providers":[{"id":"codex","models":[],"fetched":"2026-12-09T10:00:01Z","listError":"offline"}]}`, false},
		{"other account available", `{"providers":[{"id":"codex","models":[{"on":true}]}],"excluded":[{"agent":"codex","signedOut":true}]}`, false},
		{"another family", `{"providers":[{"id":"claude","off":true}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := confirmedProvidersUnavailable([]byte(tc.raw), []string{"openai"}, since); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
	if confirmedProvidersUnavailable([]byte(`{"providers":[{"id":"codex","off":true}]}`), []string{"openai", "anthropic"}, since) {
		t.Fatal("an unresolved provider was ignored")
	}
}

func TestConfirmStopsOnExplicitUnavailableAfterCatalogRecheck(t *testing.T) {
	calls := 0
	_, err := waitForConfirmedModels(context.Background(), func(context.Context) ([]string, error) { calls++; return nil, nil }, []string{"openai"}, time.Second, time.Hour, func(context.Context) bool { return true })
	if !errors.Is(err, errConfirmedModelsUnavailable) || calls != 2 {
		t.Fatal(calls, err)
	}
}

func TestConfirmModelsArrivingDuringNegativeCheckWin(t *testing.T) {
	calls := 0
	models, err := waitForConfirmedModels(context.Background(), func(context.Context) ([]string, error) {
		calls++
		if calls == 1 {
			return nil, nil
		}
		return []string{"codex/model"}, nil
	}, []string{"openai"}, time.Second, time.Hour, func(context.Context) bool { return true })
	if err != nil || len(models) != 1 || calls != 2 {
		t.Fatal(models, calls, err)
	}
}

func TestConfirmSlowProviderStatusDoesNotDelayModels(t *testing.T) {
	calls := 0
	stopped := make(chan struct{})
	models, err := waitForConfirmedModels(context.Background(), func(context.Context) ([]string, error) {
		calls++
		if calls == 1 {
			return nil, nil
		}
		return []string{"codex/model"}, nil
	}, []string{"openai"}, time.Second, time.Millisecond, func(ctx context.Context) bool { <-ctx.Done(); close(stopped); return false })
	if err != nil || len(models) != 1 || calls != 2 {
		t.Fatal(models, calls, err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("provider read not canceled")
	}
}

func TestConfirmReadyModelsNeverReadProviderStatus(t *testing.T) {
	_, err := waitForConfirmedModels(context.Background(), func(context.Context) ([]string, error) { return []string{"codex/model"}, nil }, []string{"openai"}, time.Second, time.Millisecond, func(context.Context) bool { panic("unnecessary provider read") })
	if err != nil {
		t.Fatal(err)
	}
}

func TestConfirmFailedRecheckDoesNotTurnUnknownIntoUnavailable(t *testing.T) {
	calls := 0
	models, err := waitForConfirmedModels(context.Background(), func(context.Context) ([]string, error) {
		calls++
		switch calls {
		case 1:
			return nil, nil
		case 2:
			return nil, errors.New("connection dropped")
		default:
			return []string{"codex/model"}, nil
		}
	}, []string{"openai"}, time.Second, time.Millisecond, func(context.Context) bool { return true })
	if err != nil || len(models) != 1 {
		t.Fatal(models, calls, err)
	}
}
