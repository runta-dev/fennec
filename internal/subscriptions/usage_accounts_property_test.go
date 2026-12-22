package subscriptions

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/proptest"
)

func subscriptionReadings(t *testing.T, reports ...any) []Usage {
	var served atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(reports[served.Add(1)-1])
	}))
	defer srv.Close()
	old := usage
	t.Cleanup(func() { usage = old })
	usage = newUsageReader(srv.URL + "/v1/magpie/quotas")
	now := time.Now()
	usage.now = func() time.Time { return now }
	s := Store{Home: t.TempDir()}
	var out []Usage
	for range reports {
		out = append(out, s.SubscriptionUsage(context.Background()))
		now = now.Add(usageTTL)
	}
	return out
}

// Across readings, every subscription account Magpie reports is a row of its
// own, except an unreadable one whose provider has never reported an
// allowance window; another account of its provider reading fine keeps it.
func TestPropertyUsageDropsOnlyNeverMeteredUnreadable(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		var reports []any
		var wants [][]string
		metered := map[string]bool{}
		for range 1 + r.Intn(5) {
			var data []map[string]any
			for i := range r.Intn(6) {
				provider := proptest.Pick(r, "codex", "claude", "grok")
				entry := map[string]any{"provider": provider, "kind": "subscription", "user": fmt.Sprintf("a%d", i)}
				if r.Intn(2) == 0 {
					entry["error"] = proptest.Pick(r, "signed out", "revoked")
				} else {
					entry["windows"] = []map[string]any{{"name": "5 hours", "used": r.Intn(101)}}
					metered[provider] = true
				}
				data = append(data, entry)
			}
			var want []string
			for _, e := range data {
				if e["error"] == nil || metered[e["provider"].(string)] {
					want = append(want, fmt.Sprintf("%s/%s", e["provider"], e["user"]))
				}
			}
			slices.Sort(want)
			reports = append(reports, map[string]any{"data": data})
			wants = append(wants, want)
		}
		for i, u := range subscriptionReadings(t, reports...) {
			var got []string
			for _, p := range u.Providers {
				got = append(got, p.Provider+"/"+p.Account)
			}
			slices.Sort(got)
			if !slices.Equal(got, wants[i]) {
				t.Fatalf("reading %d of %v: rows %v, want %v", i, reports, got, wants[i])
			}
		}
	})
}
