package runta

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// Stop succeeds as soon as the runtime reports it is down or already starting
// again after the stop, and fails at once for a runtime that is gone or broken.
func TestPropertyStopAcceptsARuntimeStartingAgain(t *testing.T) {
	var mu sync.Mutex
	var after string
	var stopped bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPost {
			stopped = true
			fmt.Fprint(w, `{"data":{}}`)
			return
		}
		status := "running"
		if stopped {
			status = after
		}
		fmt.Fprintf(w, `{"data":{"id":"rt","revision":3,"status":%q}}`, status)
	}))
	defer server.Close()
	down := map[string]bool{"shutdown": true, "stopped": true, "starting": true, "provisioning": true}
	broken := []string{"deleted", "deleting", "failed", "error", "crashed"}
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		status := proptest.Pick(r, "shutdown", "stopped", "starting", "provisioning", proptest.Pick(r, broken...))
		mu.Lock()
		after, stopped = status, false
		mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		c := Client{Endpoint: server.URL, Token: "secret"}
		err := c.Stop(ctx, "rt")
		if down[status] != (err == nil) {
			t.Fatalf("runtime %s after the stop: Stop returned %v", status, err)
		}
		if err != nil && ctx.Err() != nil {
			t.Fatalf("runtime %s after the stop: Stop waited for the deadline", status)
		}
	})
}
