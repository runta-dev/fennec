package board

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func writeStore(t *testing.T, path, body string) {
	t.Helper()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil { // Magpie writes atomically
		t.Fatal(err)
	}
}

// FEN-472 (#839): the stamp is the accounts, not the files: Magpie's own
// rewrites ("seen", renewed tokens) keep it, an added or removed account
// or plugin sign-in changes it.
func TestAccountStampFollowsAccountsOnly(t *testing.T) {
	dir := t.TempDir()
	logins, plugins := filepath.Join(dir, "logins.json"), filepath.Join(dir, "plugin-auth.json")
	writeStore(t, logins, `[{"agent":"claude","id":"a","user":"x","seen":"1","auth":{"t":"1"}}]`)
	writeStore(t, plugins, `{"grok":{"type":"oauth"}}`)
	a := newAccountSet(logins, plugins)
	first := a.stamp()
	writeStore(t, logins, `[{"agent":"claude","id":"a","user":"x","seen":"2","auth":{"t":"2"}}]`)
	if a.stamp() != first {
		t.Fatal("a bookkeeping rewrite changed the stamp")
	}
	writeStore(t, logins, `[{"agent":"claude","id":"a","user":"x"},{"agent":"claude","id":"b","user":"y"}]`)
	added := a.stamp()
	if added == first {
		t.Fatal("an added account kept the stamp")
	}
	writeStore(t, plugins, `{}`)
	if a.stamp() == added {
		t.Fatal("a removed plugin sign-in kept the stamp")
	}
	writeStore(t, logins, `[{"agent":"claude","id":"a","user":"x"},{"agent":"claude","id":"b","user":"y","hidden":"removed"}]`)
	if a.stamp() == added {
		t.Fatal("a hidden account still counted")
	}
}

// fakeMagpieRefresh answers the quota report and counts refresh requests.
func fakeMagpieRefresh(t *testing.T) (*httptest.Server, *atomic.Int32, *atomic.Int32) {
	var reads, refreshes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/magpie/quotas/refresh":
			refreshes.Add(1)
		case "/v1/magpie/quotas":
			reads.Add(1)
			w.Write([]byte(magpieReport))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &reads, &refreshes
}

func TestAccountChangeRefreshesMagpieAndWakesWaiters(t *testing.T) {
	dir := t.TempDir()
	logins, plugins := filepath.Join(dir, "logins.json"), filepath.Join(dir, "plugin-auth.json")
	writeStore(t, logins, `[{"agent":"claude","id":"a","user":"x"}]`)
	srv, reads, refreshes := fakeMagpieRefresh(t)
	u := newUsageReader(srv.URL + "/v1/magpie/quotas")
	u.accounts = newAccountSet(logins, plugins)
	ctx := context.Background()

	first := u.read(ctx)
	if first.Accounts == "" || refreshes.Load() != 0 {
		t.Fatalf("first read: stamp %q, refreshes %d", first.Accounts, refreshes.Load())
	}
	// Within the TTL and no account changed: the copy, nothing asked.
	writeStore(t, logins, `[{"agent":"claude","id":"a","user":"x","seen":"later"}]`)
	if u.read(ctx); reads.Load() != 1 || refreshes.Load() != 0 {
		t.Fatalf("reads %d refreshes %d", reads.Load(), refreshes.Load())
	}

	// A client waits on the stamp; an account is added on the Mac.
	got := make(chan Usage, 1)
	start := time.Now()
	go func() { got <- u.wait(ctx, first.Accounts, 20*time.Second) }()
	time.Sleep(50 * time.Millisecond)
	added := time.Now()
	writeStore(t, logins, `[{"agent":"claude","id":"a","user":"x"},{"agent":"claude","id":"new","user":"y"}]`)
	select {
	case v := <-got:
		if v.Accounts == first.Accounts || refreshes.Load() != 1 || reads.Load() != 2 {
			t.Fatalf("after the add: stamp %q, refreshes %d, reads %d", v.Accounts, refreshes.Load(), reads.Load())
		}
		t.Logf("account added to waiter answered: %v (waited %v)", time.Since(added), time.Since(start))
	case <-time.After(5 * time.Second):
		t.Fatal("the waiter wasn't woken by the added account")
	}
	// An old stamp answers at once; the current one waits out its time.
	if v := u.wait(ctx, "stale", 20*time.Second); v.Accounts == "stale" {
		t.Fatal("stale stamp")
	}
	cur := u.accounts.stamp()
	t0 := time.Now()
	u.wait(ctx, cur, 100*time.Millisecond)
	if d := time.Since(t0); d < 90*time.Millisecond {
		t.Fatalf("an unchanged stamp answered after %v", d)
	}
}

// #866: switching a provider on or off in Magpie (providers.json "off")
// changes the stamp; editing its models doesn't.
func TestAccountStampFollowsProvidersSwitchedOff(t *testing.T) {
	dir := t.TempDir()
	logins, plugins, providers := filepath.Join(dir, "logins.json"), filepath.Join(dir, "plugin-auth.json"), filepath.Join(dir, "providers.json")
	writeStore(t, logins, `[]`)
	writeStore(t, providers, `{"providers":[{"id":"devin","off":true,"models":["a"]}]}`)
	a := newAccountSet(logins, plugins, providers)
	off := a.stamp()
	writeStore(t, providers, `{"providers":[{"id":"devin","off":true,"models":["a","b"]}]}`)
	if a.stamp() != off {
		t.Fatal("a models edit changed the stamp")
	}
	writeStore(t, providers, `{"providers":[{"id":"devin","models":["a","b"]}]}`)
	if a.stamp() == off {
		t.Fatal("switching Devin on kept the stamp")
	}
}
