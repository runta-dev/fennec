package board

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A report as Magpie's /v1/magpie/quotas gives it (FEN-472), cut down from a
// real one: a Claude team plan with three windows, a Cursor plan with model
// windows, money credits and a text window, a signed-out Grok, two Codex
// accounts (one signed out, one with an image lane), a coding plan whose
// 5-hour window hasn't started, and a key's balance.
const magpieReport = `{"object":"list","data":[
{"provider":"claude","name":"Claude Code","kind":"subscription","plan":"team","user":"a@example.com · Team","windows":[
 {"name":"5 hours","used":3,"remaining":97,"resetsAt":"2026-12-01T19:40:00Z","holdsWhy":"low"},
 {"name":"7 days","used":83,"remaining":17,"resetsAt":"2026-12-03T10:00:00Z"},
 {"name":"7 days · Fable","used":0,"remaining":100,"resetsAt":"2026-12-03T10:00:00Z"}],
 "readAt":"2026-12-01T14:47:37Z"},
{"provider":"cursor","name":"Cursor","kind":"subscription","plan":"Team","user":"a@example.com","windows":[
 {"name":"Cursor Models","used":7.52,"remaining":92.48,"resetsAt":"2026-12-07T22:12:21Z"},
 {"name":"Free usage","used":0,"remaining":100,"resetsAt":"2026-12-07T22:12:21Z","display":"+$259.01 on us","text":true},
 {"name":"Free credit","used":39.1,"remaining":60.9,"display":"$7,830.17 / $20,000.00","limit":20000,"unit":"USD","runsOutAt":"2027-04-12T23:59:59.999Z"}],
 "readAt":"2026-12-01T14:47:38Z"},
{"provider":"grok","name":"Grok","kind":"subscription","user":"b@example.com","windows":[],"error":"Grok is not signed in for this account any more"},
{"provider":"codex","name":"Codex","kind":"subscription","plan":"pro","user":"a@example.com","windows":[
 {"name":"7 days","used":0,"remaining":100,"resetsAt":"2026-12-08T03:05:53Z"},
 {"name":"Image generation","used":0,"remaining":100,"display":"Unknown","text":true,"lane":"images"}],
 "readAt":"2026-12-01T14:47:38Z"},
{"provider":"codex","name":"Codex","kind":"subscription","user":"a@example.com · 2","windows":[],"error":"signed out"},
{"provider":"zai","name":"Z.ai","kind":"plan","plan":"max","windows":[
 {"name":"5 hours","used":0,"remaining":100},
 {"name":"7 days","used":100,"remaining":0,"resetsAt":"2026-12-04T14:19:23.984Z"}]},
{"provider":"deepseek","name":"DeepSeek","kind":"balance","windows":[{"name":"Balance","used":10,"remaining":90,"resetsAt":"2026-12-08T03:05:53Z"}]}
]}`

func TestParseMagpieQuotasKeepsSubscriptionAllowances(t *testing.T) {
	got, err := parseMagpieQuotas([]byte(magpieReport))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range got {
		names = append(names, p.Name+"/"+p.Account)
	}
	// In the model order (FEN-650: Claude, Codex, then Magpie's order), a
	// provider's readable accounts before every one that can't be read
	// (#719: each its own row); the coding plan counts, the balance doesn't.
	want := []string{"Claude Code/a@example.com · Team", "Codex/a@example.com", "Codex/a@example.com · 2", "Cursor/a@example.com", "Grok/b@example.com", "Z.ai/"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("accounts = %v, want %v", names, want)
	}
	claude := got[0]
	if len(claude.Windows) != 3 || claude.Windows[1].Name != "7 days" || claude.Windows[1].Left != 17 || claude.Windows[1].Used != 83 {
		t.Fatalf("claude windows = %+v", claude.Windows)
	}
	if w, _ := claude.Tightest(); w.Name != "7 days" {
		t.Fatalf("tightest = %+v", w)
	}
	if want := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC); !claude.Windows[1].ResetsAt.Equal(want) {
		t.Fatalf("resets = %v", claude.Windows[1].ResetsAt)
	}
	// Text, credit and image windows aren't allowances the agents draw on.
	if len(got[3].Windows) != 1 || got[3].Windows[0].Name != "Cursor Models" {
		t.Fatalf("cursor windows = %+v", got[3].Windows)
	}
	if len(got[1].Windows) != 1 {
		t.Fatalf("codex windows = %+v", got[1].Windows)
	}
	zai := got[5]
	if len(zai.Windows) != 2 || !zai.Windows[0].ResetsAt.IsZero() || zai.Windows[0].Left != 100 {
		t.Fatalf("z.ai windows = %+v", zai.Windows)
	}
	if w, _ := zai.Tightest(); w.Name != "7 days" || w.Left != 0 {
		t.Fatalf("z.ai tightest = %+v", w)
	}
	if got[4].Error == "" || len(got[4].Windows) != 0 {
		t.Fatalf("grok = %+v", got[4])
	}
	if got[2].Error == "" {
		t.Fatalf("the unreadable Codex isn't after the readable one: %+v", got[2])
	}
}

func TestParseMagpieQuotasWithoutRemaining(t *testing.T) {
	got, err := parseMagpieQuotas([]byte(`{"data":[{"provider":"x","kind":"subscription","windows":[{"name":"day","used":140,"resetsAt":"2026-12-01T00:00:00Z"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "x" || got[0].Windows[0].Left != 0 || got[0].Windows[0].Used != 100 {
		t.Fatalf("got %+v", got)
	}
	if _, err := parseMagpieQuotas([]byte("<html>")); err == nil {
		t.Fatal("a page that isn't JSON parsed")
	}
}

// fakeMagpie answers the quota report and counts the reads.
func fakeMagpie(t *testing.T, status *atomic.Int32, gate chan struct{}) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var reads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		if gate != nil {
			<-gate
		}
		if r.URL.Path != "/v1/magpie/quotas" {
			http.NotFound(w, r)
			return
		}
		if c := status.Load(); c != 0 {
			w.WriteHeader(int(c))
			return
		}
		w.Write([]byte(magpieReport))
	}))
	t.Cleanup(srv.Close)
	return srv, &reads
}

func TestUsageReaderCachesAndKeepsTheLastGoodReading(t *testing.T) {
	var status atomic.Int32
	srv, reads := fakeMagpie(t, &status, nil)
	u := newUsageReader(srv.URL + "/v1/magpie/quotas")
	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	u.now = func() time.Time { return now }
	ctx := context.Background()

	first := u.read(ctx)
	if first.Error != "" || len(first.Providers) != 5 || !first.ReadAt.Equal(now) {
		t.Fatalf("first = %+v", first)
	}
	now = now.Add(usageTTL - time.Second)
	u.read(ctx)
	if n := reads.Load(); n != 1 {
		t.Fatalf("read Magpie %d times within the TTL, want 1", n)
	}

	// Magpie fails: the last good accounts stay, with the error.
	now = now.Add(2 * time.Second)
	status.Store(http.StatusBadGateway)
	failed := u.read(ctx)
	if failed.Error == "" || len(failed.Providers) != 5 || reads.Load() != 2 {
		t.Fatalf("failed read = %+v (reads %d)", failed, reads.Load())
	}
	// A failure is tried again sooner than a success, but not at once.
	u.read(ctx)
	if reads.Load() != 2 {
		t.Fatal("a failed read was retried at once")
	}
	now = now.Add(usageFailTTL)
	status.Store(0)
	back := u.read(ctx)
	if back.Error != "" || reads.Load() != 3 {
		t.Fatalf("after recovery = %+v (reads %d)", back, reads.Load())
	}
}

func TestUsageReaderSharesOneReadAmongCallers(t *testing.T) {
	var status atomic.Int32
	gate := make(chan struct{})
	srv, reads := fakeMagpie(t, &status, gate)
	u := newUsageReader(srv.URL + "/v1/magpie/quotas")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := u.read(context.Background()); len(got.Providers) != 5 {
				t.Errorf("got %+v", got)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(gate)
	wg.Wait()
	if n := reads.Load(); n != 1 {
		t.Fatalf("8 callers read Magpie %d times, want 1", n)
	}
}

func TestUsageReaderWithoutMagpie(t *testing.T) {
	u := newUsageReader("http://127.0.0.1:1/v1/magpie/quotas")
	got := u.read(context.Background())
	if got.Error == "" || got.Providers == nil || len(got.Providers) != 0 {
		t.Fatalf("got %+v", got)
	}
	data, _ := json.Marshal(got)
	if !strings.Contains(string(data), `"providers":[]`) || strings.Contains(string(data), "read_at") {
		t.Fatalf("json = %s", data)
	}
}

func TestUsageRoute(t *testing.T) {
	var status atomic.Int32
	srv, _ := fakeMagpie(t, &status, nil)
	saved := usage
	usage = newUsageReader(srv.URL + "/v1/magpie/quotas")
	t.Cleanup(func() { usage = saved })

	s := testStore(t)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://board.fennec/v1/usage", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var got struct {
		Providers []struct {
			Name    string `json:"name"`
			Windows []struct {
				Name     string  `json:"name"`
				Left     float64 `json:"left"`
				ResetsAt string  `json:"resets_at"`
			} `json:"windows"`
		} `json:"providers"`
		ReadAt string `json:"read_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	// Claude Code first (the model order, FEN-650), then Codex and the
	// unreadable Codex.
	if len(got.Providers) != 5 || got.Providers[0].Name != "Claude Code" || got.Providers[1].Name != "Codex" || got.Providers[0].Windows[1].Left != 17 || got.Providers[0].Windows[1].ResetsAt != "2026-12-03T10:00:00Z" || got.ReadAt == "" {
		t.Fatalf("got %s", rec.Body)
	}
}

func TestUsageBrief(t *testing.T) {
	got, _ := parseMagpieQuotas([]byte(magpieReport))
	sgt := time.FixedZone("SGT", 8*3600)
	now := time.Date(2026, 12, 1, 14, 50, 0, 0, time.UTC)
	brief := UsageBrief(Usage{Providers: got}, sgt, now)
	want := "- Claude Code (team): 5 hours 97% left, renews 03:40; 7 days 17% left, renews 12-03 18:00; 7 days · Fable 100% left, renews 12-03 18:00\n" +
		"- Codex (pro): 7 days 100% left, renews 12-08 11:05\n" +
		"- Cursor (Team): Cursor Models 92% left, renews 12-08 06:12\n" +
		"- Z.ai (max): 5 hours 100% left; 7 days 0% left, renews 12-04 22:19\n"
	if brief != want {
		t.Fatalf("brief =\n%s\nwant\n%s", brief, want)
	}
	if UsageBrief(Usage{}, nil, now) != "" {
		t.Fatal("no accounts gave a brief")
	}
}

func TestUsageReaderCallerThatStopsWaitingLeavesTheReadToFinish(t *testing.T) {
	var status atomic.Int32
	gate := make(chan struct{})
	srv, reads := fakeMagpie(t, &status, gate)
	u := newUsageReader(srv.URL + "/v1/magpie/quotas")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if got := u.read(ctx); len(got.Providers) != 0 {
		t.Fatalf("a hurried caller got %+v", got)
	}
	close(gate)
	if got := u.read(context.Background()); len(got.Providers) != 5 || got.Error != "" {
		t.Fatalf("next caller got %+v", got)
	}
	if n := reads.Load(); n != 1 {
		t.Fatalf("read Magpie %d times, want 1", n)
	}
}

func TestWindowSpansComeFromTheirNames(t *testing.T) {
	for name, want := range map[string]int64{"5 hours": 18000, "7 days": 604800, "7 days · Fable": 604800, "1 week": 604800, "30 minutes": 1800, "Cursor Models": 0, "MCP · Month": 0, "": 0} {
		if got := spanOf(name); got != want {
			t.Errorf("spanOf(%q) = %d, want %d", name, got, want)
		}
	}
	got, _ := parseMagpieQuotas([]byte(magpieReport))
	if got[0].Windows[0].SpanSecs != 18000 || got[3].Windows[0].SpanSecs != 0 {
		t.Fatalf("spans: %+v / %+v", got[0].Windows, got[3].Windows)
	}
}

// FEN-472 (#764): an unreadable account of a provider that never reports an
// allowance (Grok) is left out; one of a provider that does (a revoked
// Codex beside a readable one, or a Claude seen readable before) stays.
func TestKeepMeteredDropsProvidersWithoutAllowances(t *testing.T) {
	seen := map[string]bool{}
	got := keepMetered([]ProviderUsage{
		{Provider: "codex", Windows: []UsageWindow{{Name: "7 days", Left: 98}}},
		{Provider: "grok", Error: "signed out"},
		{Provider: "codex", Error: "revoked"},
		{Provider: "claude", Error: "signed out"},
	}, seen)
	var names []string
	for _, p := range got {
		names = append(names, p.Provider+"/"+p.Error)
	}
	if strings.Join(names, ",") != "codex/,codex/revoked" {
		t.Fatalf("kept %v", names)
	}
	seen["claude"] = true // read before
	if got := keepMetered([]ProviderUsage{{Provider: "claude", Error: "signed out"}}, seen); len(got) != 1 {
		t.Fatalf("a provider read before lost its row: %+v", got)
	}
}

// FEN-650: the model order (Claude, then Codex by default, or the person's),
// then the others in Magpie's order; within a provider the readable
// accounts first.
func TestProvidersInTheirOrder(t *testing.T) {
	ps := []ProviderUsage{
		{Provider: "zai"}, {Provider: "claude", Error: "x"}, {Provider: "cursor"},
		{Provider: "codex", Error: "revoked"}, {Provider: "claude"}, {Provider: "codex"}, {Provider: "kimi-code"},
	}
	order := func(o []string) string {
		sortProviders(ps, o)
		var got []string
		for _, p := range ps {
			got = append(got, p.Provider+"/"+p.Error)
		}
		return strings.Join(got, ",")
	}
	if got, want := order(nil), "claude/,claude/x,codex/,codex/revoked,zai/,cursor/,kimi-code/"; got != want {
		t.Fatalf("default order %v, want %s", got, want)
	}
	if got, want := order([]string{"cursor", "codex"}), "cursor/,codex/,codex/revoked,claude/,claude/x,zai/,kimi-code/"; got != want {
		t.Fatalf("set order %v, want %s", got, want)
	}
	if ProviderRank("codex") != 0 || ProviderRank("claude") != 1 || ProviderRank("zai") != len(ProviderOrder) {
		t.Fatal("ranks")
	}
}

func TestSubscriptionUsageSourcesDoNotShareWorkspaceCache(t *testing.T) {
	var healthy, unavailable atomic.Int32
	unavailable.Store(http.StatusServiceUnavailable)
	first, firstReads := fakeMagpie(t, &healthy, nil)
	second, secondReads := fakeMagpie(t, &unavailable, nil)
	readFirst := NewSubscriptionUsageSource(first.URL + "/v1/magpie/quotas")
	readSecond := NewSubscriptionUsageSource(second.URL + "/v1/magpie/quotas")
	ctx := context.Background()
	if got := readFirst(ctx); got.Error != "" || len(got.Providers) == 0 {
		t.Fatalf("first workspace: %+v", got)
	}
	if got := readSecond(ctx); got.Error == "" || len(got.Providers) != 0 {
		t.Fatalf("unavailable workspace reused another workspace's accounts: %+v", got)
	}
	readFirst(ctx)
	readSecond(ctx)
	if firstReads.Load() != 1 || secondReads.Load() != 1 {
		t.Fatal("each workspace must retain its own bounded cache")
	}
}
