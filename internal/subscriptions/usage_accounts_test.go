package subscriptions

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func TestAccountChangeRefreshesMagpieOnNextRead(t *testing.T) {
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

	writeStore(t, logins, `[{"agent":"claude","id":"a","user":"x"},{"agent":"claude","id":"new","user":"y"}]`)
	v := u.read(ctx)
	if v.Accounts == first.Accounts || refreshes.Load() != 1 || reads.Load() != 2 {
		t.Fatalf("after the add: stamp %q, refreshes %d, reads %d", v.Accounts, refreshes.Load(), reads.Load())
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

// FEN-472 (#929): Devin switched off then on 11 s later. The provider
// switched on is asked for by itself; Magpie's reading still lacked it
// (its refresh limit), so after the gap it is asked for again and the
// next read after the retry includes it.
func TestProviderSwitchedBackOnIsReadAgain(t *testing.T) {
	dir := t.TempDir()
	logins, plugins, providers := filepath.Join(dir, "logins.json"), filepath.Join(dir, "plugin-auth.json"), filepath.Join(dir, "providers.json")
	writeStore(t, logins, `[]`)
	writeStore(t, providers, `{"providers":[{"id":"devin"}]}`)
	var devin atomic.Bool
	var asked []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/magpie/quotas/refresh":
			mu.Lock()
			asked = append(asked, r.URL.Query().Get("provider"))
			n := len(asked)
			mu.Unlock()
			if n >= 3 { // the retry after the gap reads it
				devin.Store(true)
			}
		case "/v1/magpie/quotas":
			if devin.Load() {
				w.Write([]byte(`{"data":[{"provider":"devin","kind":"subscription","windows":[{"name":"1 day","used":0,"remaining":100}]}]}`))
				return
			}
			w.Write([]byte(`{"data":[]}`))
		}
	}))
	defer srv.Close()
	u := newUsageReader(srv.URL + "/v1/magpie/quotas")
	u.accounts = newAccountSet(logins, plugins, providers)
	u.retryGap = 200 * time.Millisecond
	ctx := context.Background()
	first := u.read(ctx)
	writeStore(t, providers, `{"providers":[{"id":"devin","off":true}]}`)
	off := u.read(ctx)
	writeStore(t, providers, `{"providers":[{"id":"devin"}]}`)
	on := u.read(ctx)
	if len(on.Providers) != 0 || on.Accounts == off.Accounts || first.Accounts != on.Accounts {
		t.Fatalf("on: %+v", on)
	}
	deadline := time.Now().Add(5 * time.Second)
	v := u.read(ctx)
	for len(v.Providers) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		v = u.read(ctx)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(v.Providers) != 1 || v.Providers[0].Provider != "devin" {
		t.Fatalf("after the retry: %+v (asked %v)", v, asked)
	}
	if len(asked) < 3 || asked[1] != "devin" || asked[2] != "devin" {
		t.Fatalf("refreshes %q", asked)
	}
}

func TestNewProviders(t *testing.T) {
	before := []string{"login\x00claude\x00a\x00x", "off\x00devin", "plugin\x00grok", "lapsed\x00codex\x00t"}
	after := []string{"login\x00claude\x00a\x00x", "login\x00claude\x00b\x00y", "plugin\x00grok", "plugin\x00cursor#2"}
	got := newProviders(before, after)
	if strings.Join(got, ",") != "claude,cursor,devin,codex" {
		t.Fatalf("got %v", got)
	}
}

// #929: a sign-out mark cleared (the merge clearing a stale one) changes
// the stamp, so the board asks Magpie for that card again.
func TestAccountStampFollowsSignOutMarks(t *testing.T) {
	dir := t.TempDir()
	logins, plugins := filepath.Join(dir, "logins.json"), filepath.Join(dir, "plugin-auth.json")
	writeStore(t, logins, `[{"agent":"claude","id":"team","user":"x","lapsed":"Claude Code is no longer signed in"}]`)
	a := newAccountSet(logins, plugins)
	marked, before := a.stampNames()
	writeStore(t, logins, `[{"agent":"claude","id":"team","user":"x"}]`)
	cleared, after := a.stampNames()
	if marked == cleared {
		t.Fatal("clearing the mark kept the stamp")
	}
	if got := newProviders(before, after); len(got) != 1 || got[0] != "claude" {
		t.Fatalf("to refresh: %v", got)
	}
}

func TestUsageFiltersDisabledAndRemovedSubscriptionAccounts(t *testing.T) {
	var reads atomic.Int32
	report := `{"data":[
		{"provider":"codex","kind":"subscription","plan":"Pro","user":"a@example.com · Pro","windows":[{"name":"7 days","used":10}]},
		{"provider":"codex","kind":"subscription","plan":"Team","user":"b@example.com · Team","windows":[{"name":"7 days","used":20}]},
		{"provider":"key-plan","kind":"plan","plan":"Team","user":"key account","windows":[{"name":"7 days","used":30}]}
	]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/magpie/quotas/refresh":
		case "/v1/magpie/quotas":
			reads.Add(1)
			_, _ = w.Write([]byte(report))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	u := newUsageReader(srv.URL + "/v1/magpie/quotas")
	read := func(snapshot *SubscriptionAccountSnapshot) Usage {
		return u.readAccounts(context.Background(), snapshot)
	}
	snapshot := func(logins map[string]bool) *SubscriptionAccountSnapshot {
		return &SubscriptionAccountSnapshot{Started: time.Now(), Providers: map[string]map[string]bool{"codex": logins}}
	}
	assertAccounts := func(got Usage, want ...string) {
		t.Helper()
		var accounts []string
		for _, provider := range got.Providers {
			accounts = append(accounts, provider.Account)
		}
		if strings.Join(accounts, ",") != strings.Join(want, ",") {
			t.Fatalf("accounts %q, want %q", accounts, want)
		}
	}

	first := snapshot(map[string]bool{"a@example.com": true, "b@example.com": true})
	assertAccounts(read(first), "a@example.com · Pro", "b@example.com · Team", "key account")
	if reads.Load() != 1 {
		t.Fatalf("initial quota reads %d, want 1", reads.Load())
	}

	assertAccounts(read(snapshot(map[string]bool{"a@example.com": true, "b@example.com": false})), "a@example.com · Pro", "key account")
	assertAccounts(read(nil), "a@example.com · Pro", "key account")
	assertAccounts(read(first), "a@example.com · Pro", "key account")
	if reads.Load() != 2 {
		t.Fatalf("disabled account left stale quota cache: quota reads %d, want 2", reads.Load())
	}

	assertAccounts(read(snapshot(map[string]bool{"b@example.com": true})), "b@example.com · Team", "key account")
	if reads.Load() != 3 {
		t.Fatalf("removed account left stale quota cache: quota reads %d, want 3", reads.Load())
	}
}

func TestUsageSnapshotPreservesOrganizationNames(t *testing.T) {
	rows := []ProviderUsage{
		{Provider: "claude", Account: "a@example.com · Runta"},
		{Provider: "claude", Account: "a@example.com · Other"},
		{Provider: "removed", Account: "old"},
		{Provider: "off", Account: "old"},
	}
	got := filterSubscriptionAccounts(rows, &SubscriptionAccountSnapshot{Providers: map[string]map[string]bool{
		"claude": {"a@example.com": true, "a@example.com · Runta": true, "a@example.com · Other": false},
		"off":    {},
	}})
	if len(got) != 1 || got[0].Account != rows[0].Account {
		t.Fatalf("unexpected visible accounts: %+v", got)
	}
}

func TestDisabledAccountStaysHiddenDuringFailedRefresh(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	reader := newUsageReader(server.URL)
	reader.last = Usage{Providers: []ProviderUsage{{Provider: "codex", Account: "team"}}}
	done := make(chan Usage, 1)
	go func() { done <- reader.read(context.Background()) }()
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	snapshot := &SubscriptionAccountSnapshot{Providers: map[string]map[string]bool{"codex": {"team": false}}}
	during := reader.readAccounts(ctx, snapshot)
	close(release)
	after := <-done
	if len(during.Providers) != 0 || len(after.Providers) != 0 || after.Error == "" {
		t.Fatalf("stale usage escaped filtering: during=%+v after=%+v", during, after)
	}
}
