package account

import (
	"context"
	"errors"
	"testing"
	"time"
)

type retryLoginCredentials struct {
	memoryCredentials
	writes   int
	failures int
	deadline time.Time
	cancel   context.CancelFunc
}

func (store *retryLoginCredentials) Write(ctx context.Context, token string) error {
	store.writes++
	store.deadline, _ = ctx.Deadline()
	if store.cancel != nil {
		store.cancel()
	}
	if store.writes <= store.failures {
		return errors.New("keychain temporarily unavailable")
	}
	return store.memoryCredentials.Write(ctx, token)
}

func TestSaveLoginCredentialsRetriesSameTokenWithBoundedDeadline(t *testing.T) {
	store := &retryLoginCredentials{failures: 1}
	if err := saveLoginCredentials(context.Background(), store, "approved-token"); err != nil {
		t.Fatal(err)
	}
	if store.writes != 2 || store.token != "approved-token" {
		t.Fatalf("writes=%d saved=%t", store.writes, store.token != "")
	}
	if remaining := time.Until(store.deadline); remaining <= 0 || remaining > 10*time.Second {
		t.Fatalf("unexpected save deadline: %v", remaining)
	}
}

func TestSaveLoginCredentialsStopsAfterTwoFailures(t *testing.T) {
	store := &retryLoginCredentials{failures: 3}
	if err := saveLoginCredentials(context.Background(), store, "approved-token"); err == nil || store.writes != 2 || store.token != "" {
		t.Fatalf("err=%v writes=%d saved=%t", err, store.writes, store.token != "")
	}
}

func TestSaveLoginCredentialsDoesNotRetryCanceledAttempt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &retryLoginCredentials{failures: 2, cancel: cancel}
	if err := saveLoginCredentials(ctx, store, "approved-token"); !errors.Is(err, context.Canceled) || store.writes != 1 {
		t.Fatalf("err=%v writes=%d", err, store.writes)
	}
}

func TestSaveLoginCredentialsPreservesOtherScopeOnRetry(t *testing.T) {
	store := &retryLoginCredentials{failures: 1}
	store.token = "production-token"
	scoped := &ScopedCredentials{Base: store, Scope: func() string { return "https://integration.example" }}
	if err := saveLoginCredentials(context.Background(), scoped, "integration-token"); err != nil {
		t.Fatal(err)
	}
	tokens := decodeScopedTokens(store.token)
	if tokens[defaultProductionScope] != "production-token" || tokens["https://integration.example"] != "integration-token" || store.writes != 2 {
		t.Fatal("retry did not preserve both credential scopes")
	}
}
