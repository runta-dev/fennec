package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// FEN-468: list_wait keeps the listing current, and while it does, neither
// the timer nor sessions.list asks the cloud to list again.
func TestSessionListingIsHeldByListWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	answers := make(chan string)
	var sinces []string
	service := &fenSessionService{refresh: make(chan struct{}, 1)}
	service.listWait = func(ctx context.Context, since string) ([]byte, bool, error) {
		sinces = append(sinces, since)
		select {
		case a := <-answers:
			return []byte(a), true, nil
		case <-ctx.Done():
			return nil, true, ctx.Err()
		}
	}
	channel := &terminalChannel{service: service}
	go service.holdListing(ctx)
	answers <- `{"terminals":[],"gateway":{"status":"ok"},"stamp":"s1"}`
	deadline := time.Now().Add(2 * time.Second)
	for !service.held.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the listing was never held")
		}
		time.Sleep(5 * time.Millisecond)
	}
	var got map[string]json.RawMessage
	json.Unmarshal(channel.cachedListing(true), &got)
	if string(got["loaded"]) != "true" || got["stamp"] != nil || !strings.Contains(string(got["gateway"]), "ok") {
		t.Fatalf("cached listing: %s", channel.cachedListing(false))
	}
	if len(service.refresh) != 0 {
		t.Fatal("sessions.list queued a refresh while the listing is held")
	}
	answers <- `{"terminals":[],"gateway":{"status":"down"},"stamp":"s2"}`
	for {
		json.Unmarshal(channel.cachedListing(false), &got)
		if strings.Contains(string(got["gateway"]), "down") {
			break
		}
		if time.Now().After(deadline.Add(2 * time.Second)) {
			t.Fatal("a change wasn't picked up")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if len(sinces) < 2 || sinces[0] != "" || sinces[1] != "s1" {
		t.Fatalf("stamps sent: %v", sinces)
	}
}

// A cloud without list_wait leaves the 2-5 s refresh in charge.
func TestSessionListingFallsBackWithoutListWait(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	service := &fenSessionService{refresh: make(chan struct{}, 1)}
	service.listWait = func(context.Context, string) ([]byte, bool, error) { return nil, false, nil }
	done := make(chan struct{})
	go func() { service.holdListing(ctx); close(done) }()
	time.Sleep(50 * time.Millisecond)
	if service.held.Load() {
		t.Fatal("held without list_wait")
	}
	(&terminalChannel{service: service}).cachedListing(true)
	if len(service.refresh) != 1 {
		t.Fatal("sessions.list didn't queue a refresh")
	}
	cancel()
	<-done
}

// FEN-468: sessions.wait holds until the listing changes.
func TestWaitListingHoldsUntilTheListingChanges(t *testing.T) {
	service := &fenSessionService{refresh: make(chan struct{}, 1), listing: json.RawMessage(`{"terminals":[]}`)}
	stamp := service.waitListing(context.Background(), "", 0)
	start := time.Now()
	if got := service.waitListing(context.Background(), stamp, 300*time.Millisecond); got != stamp || time.Since(start) < 250*time.Millisecond {
		t.Fatalf("unchanged listing didn't hold: %v", time.Since(start))
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		service.mu.Lock()
		service.listing = json.RawMessage(`{"terminals":[{"address":"t1"}]}`)
		service.markChangedLocked()
		service.mu.Unlock()
	}()
	start = time.Now()
	if got := service.waitListing(context.Background(), stamp, 5*time.Second); got == stamp || time.Since(start) > 2*time.Second {
		t.Fatalf("a change wasn't returned at once: %v", time.Since(start))
	}
}
