package runta

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"fennec/internal/proptest"
)

// Ensuring passthrough hosts leaves the runtime with its existing entries in
// order followed by each requested host it lacked (compared without case),
// and patches the runtime exactly when something was missing.
func TestPropertyTLSPassthroughKeepsExistingHostsAndAddsMissingOnes(t *testing.T) {
	var mu sync.Mutex
	var hosts []string
	patches := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			encoded, _ := json.Marshal(hosts)
			fmt.Fprintf(w, `{"data":{"id":"rt","revision":7,"tls_passthrough_hosts":%s}}`, encoded)
		case http.MethodPatch:
			patches++
			var body struct {
				Hosts []string `json:"tls_passthrough_hosts"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			hosts = body.Hosts
			fmt.Fprint(w, `{"data":{"id":"rt","revision":8}}`)
		}
	}))
	defer server.Close()
	client := Client{Endpoint: server.URL}
	pool := []string{"*.tailscale.com", "api.example.com", "derp1.tailscale.com", "registry.npmjs.org", "github.com"}
	pick := func(r *rand.Rand) []string {
		var out []string
		for range r.Intn(4) {
			host := proptest.Pick(r, pool...)
			if r.Intn(3) == 0 {
				host = strings.ToUpper(host)
			}
			if !slices.ContainsFunc(out, func(have string) bool { return strings.EqualFold(have, host) }) {
				out = append(out, host)
			}
		}
		return out
	}
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		existing, requested := pick(r), pick(r)
		want := slices.Clone(existing)
		for _, host := range requested {
			if !slices.ContainsFunc(want, func(have string) bool { return strings.EqualFold(have, host) }) {
				want = append(want, host)
			}
		}
		mu.Lock()
		hosts, patches = slices.Clone(existing), 0
		mu.Unlock()
		changed, err := client.EnsureTLSPassthrough(context.Background(), "rt", requested)
		mu.Lock()
		got, patched := slices.Clone(hosts), patches
		mu.Unlock()
		missing := len(want) > len(existing)
		if err != nil || changed != missing || (patched == 1) != missing || !slices.Equal(got, want) {
			t.Fatalf("existing %q + requested %q: hosts %q (want %q) changed=%v patches=%d err=%v", existing, requested, got, want, changed, patched, err)
		}
	})
}
