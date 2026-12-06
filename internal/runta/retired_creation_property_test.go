package runta_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"fennec/internal/cloudstate"
	"fennec/internal/proptest"
	"fennec/internal/runta"
)

// Creation moves to a new idempotency key only when Runta answers that the
// old key was consumed by a deleted runtime; any other conflict keeps it.
func TestPropertyRetiredCreationRecoversOnlyOnExplicitRefusal(t *testing.T) {
	retired := []string{
		"idempotency key was already consumed by a deleted runtime",
		"idempotency key was consumed by a deleted runtime",
	}
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		code := proptest.Pick(r, "already_exists", "already_exists", "already_exists", "conflict")
		message := proptest.Pick(r, retired...)
		switch r.Intn(5) {
		case 0:
			message = "runtime already exists: " + message
		case 1:
			message = proptest.Pick(r, "runtime already exists", "idempotency key is in use", proptest.Text(r, 30), strings.ToUpper(message), message+" ", "runtime exists: "+message)
		}
		recovers := code == "already_exists" && (message == retired[0] || message == retired[1] || message == "runtime already exists: "+retired[0] || message == "runtime already exists: "+retired[1])

		home := t.TempDir()
		var mu sync.Mutex
		var keys []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
			if request.URL.Path == "/v2/me" {
				fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
				return
			}
			if request.Method == http.MethodGet {
				fmt.Fprint(w, `{"data":[]}`)
				return
			}
			mu.Lock()
			keys = append(keys, request.Header.Get("Idempotency-Key"))
			first := len(keys) == 1
			mu.Unlock()
			if first {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "message": message}})
				return
			}
			fmt.Fprint(w, `{"data":{"id":"replacement","owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}}}`)
		}))
		defer server.Close()
		store := cloudstate.NewScoped(home, "production")
		client := &runta.Client{Endpoint: server.URL, SharedAllowed: store.Check, CreationGeneration: store.Generation, RetireCreation: store.RecordRetiredCreation}
		got, err := client.EnsureShared(context.Background())
		mu.Lock()
		defer mu.Unlock()
		if recovers {
			if err != nil || got.ID != "replacement" || len(keys) != 2 || keys[0] == keys[1] {
				t.Fatalf("%s %q: runtime %+v, error %v, keys %q", code, message, got, err, keys)
			}
			return
		}
		if err == nil || len(keys) == 0 || store.Generation("mine") != "" {
			t.Fatalf("%s %q recovered: runtime %+v, error %v, keys %q", code, message, got, err, keys)
		}
		for _, key := range keys {
			if key != keys[0] {
				t.Fatalf("%s %q changed the creation key: %q", code, message, keys)
			}
		}
	})
}
