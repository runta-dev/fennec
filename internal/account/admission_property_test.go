package account

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A device sign-in that the dashboard refuses for account admission ends with
// that admission state, after any number of pending polls; other refusals keep
// their own outcomes.
func TestPropertyTokenPollReportsAdmissionRefusals(t *testing.T) {
	defer func(old time.Duration) { minPollInterval = old }(minPollInterval)
	minPollInterval = time.Millisecond
	outcomes := map[string]string{
		"approved_access_required": "access_approval_required",
		"access_approval_required": "access_approval_required",
		"account_access_blocked":   "account_access_blocked",
		"access_denied":            "access_denied",
		"expired_token":            "authorization_expired",
	}
	codes := []string{"approved_access_required", "access_approval_required", "account_access_blocked", "access_denied", "expired_token"}
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		pending := r.Intn(4)
		final := proptest.Pick(r, append(codes, "unknown_"+proptest.Word(r, 6))...)
		want, ok := outcomes[final]
		if !ok {
			want = "authorization_failed"
		}
		status := proptest.Pick(r, http.StatusBadRequest, http.StatusForbidden, http.StatusUnauthorized)
		var polls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n := int(polls.Add(1)) - 1
			code := final
			if n < pending {
				code = "authorization_pending"
			}
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]any{"error": code})
		}))
		defer server.Close()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		store := &memoryCredentials{}
		m := New(ctx, store, server.URL)
		m.Redeem("device")
		scenario := fmt.Sprintf("%d pending then %q (http %d)", pending, final, status)
		if s := waitNative(t, m, func(s Snapshot) bool { return s.Status != "authorizing" }); s.Status != "signed_out" || s.Error != want || store.token != "" {
			t.Fatalf("%s: got %+v, want %s", scenario, s, want)
		}
		if int(polls.Load()) != pending+1 {
			t.Fatalf("%s: %d polls", scenario, polls.Load())
		}
	})
}
