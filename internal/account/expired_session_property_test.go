package account

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"fennec/internal/proptest"
)

// Over any sequence of sign-ins, sign-outs, account queries and late
// rejections, only a 401 for the current session signs the account out, and
// nothing but an explicit sign-out erases the stored credential.
func TestPropertyOnlyCurrentSessionRejectionSignsOut(t *testing.T) {
	var status atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := int(status.Load())
		w.WriteHeader(code)
		if code == http.StatusOK {
			fmt.Fprint(w, `{"data":{"user_id":"u1","organization_id":"org"}}`)
			return
		}
		fmt.Fprint(w, `{}`)
	}))
	defer server.Close()
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		store := &memoryCredentials{}
		m := New(ctx, store, server.URL)
		type session struct {
			token string
			epoch uint64
		}
		var seen []session
		authorized, stored := false, ""
		current := session{}
		for step := range 1 + r.Intn(10) {
			expired := false
			op := proptest.Pick(r, "restore", "restore", "logout", "query", "query", "late")
			switch op {
			case "restore":
				if stored == "" {
					stored = proptest.Pick(r, "token-a", "token-b", "token-"+proptest.Word(r, 6))
					store.Write(ctx, stored)
				}
				if err := m.Restore(ctx); err != nil {
					t.Fatal(err)
				}
				if !authorized {
					_, principal, epoch, ok := m.Session()
					if !ok {
						t.Fatalf("step %d: restore with a stored credential did not sign in", step)
					}
					current, authorized = session{principal.Token, epoch}, true
					seen = append(seen, current)
				}
			case "logout":
				if err := m.Logout(ctx); err != nil {
					t.Fatal(err)
				}
				authorized, stored = false, ""
			case "query":
				code := proptest.Pick(r, http.StatusOK, http.StatusUnauthorized, http.StatusForbidden, http.StatusServiceUnavailable)
				status.Store(int32(code))
				_, err := m.RefreshProfile(ctx)
				if (err == nil) != (authorized && code == http.StatusOK) {
					t.Fatalf("step %d: profile with HTTP %d (authorized=%v): %v", step, code, authorized, err)
				}
				if authorized && code == http.StatusUnauthorized {
					authorized, expired = false, true
				}
			case "late":
				if len(seen) == 0 {
					continue
				}
				late := proptest.Pick(r, seen...)
				m.RejectCredential(late.token, late.epoch)
				if authorized && late == current {
					authorized, expired = false, true
				}
			}
			snapshot := m.Snapshot()
			if (snapshot.Status == "authorized") != authorized {
				t.Fatalf("step %d (%s): status %q, want authorized=%v", step, op, snapshot.Status, authorized)
			}
			if expired && snapshot.Error != "session_expired" {
				t.Fatalf("step %d (%s): rejected session reports %+v", step, op, snapshot)
			}
			if got, _ := store.Read(ctx); got != stored {
				t.Fatalf("step %d (%s): stored credential %q, want %q", step, op, got, stored)
			}
		}
	})
}
