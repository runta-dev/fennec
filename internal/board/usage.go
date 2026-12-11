package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FEN-472: what is left of the subscriptions the agents run on (Claude,
// Codex, ...), as Magpie reads them. Magpie already asks each vendor the
// official way (Claude Code's usage endpoint and its
// anthropic-ratelimit-unified-* headers, ChatGPT's /wham/usage and its
// x-codex-* headers, Cursor's dashboard API) and keeps the last reading:
// a read answers from its copy at once and refreshes a stale one in the
// background. So this only reads Magpie's report, on demand, at most once
// per usageTTL, with no timer of its own: nothing runs while nobody asks.
//
// The desktop shows it beside the channel (GET /v1/usage) and the owner
// agent paces its work by it (Store.SubscriptionUsage; owner/usage.go turns
// it into the quota level and the Quota line of its wakes, FEN-471).

// usageURL is the local Magpie's quota report. Like the owner agent's model
// endpoint (agents/owner/magpie.go) it is a constant on loopback.
const usageURL = "http://127.0.0.1:3425/v1/magpie/quotas"

// usageTTL is how long a reading is reused. Magpie keeps each account's
// reading a minute and the 5-hour windows move about a percent in a few
// minutes of heavy use, so a reading 2 minutes old is as good as a new
// one, and a desktop polling every 5 minutes plus the owner agent's wakes
// reach Magpie at most once per 2 minutes.
const usageTTL = 2 * time.Minute

// usageFailTTL is how long a failed read (Magpie down) is kept before the
// next try, so a wake storm doesn't hammer a dead port.
const usageFailTTL = 30 * time.Second

// UsageWindow is one allowance window of a subscription: "5 hours",
// "7 days", in percent of the allowance.
type UsageWindow struct {
	Name     string    `json:"name"`
	Used     float64   `json:"used"`
	Left     float64   `json:"left"`
	ResetsAt time.Time `json:"resets_at,omitzero"`
	// SpanSecs is how long the window runs, from its name ("5 hours",
	// "7 days · Fable"); 0 when the name doesn't say (Magpie's report
	// carries no length).
	SpanSecs int64 `json:"span_secs,omitempty"`
	// Aside is a window that doesn't limit the agent of its subscription
	// (FEN-653: Cursor's Other Models and Grok Bot pools): shown at most,
	// never what makes the subscription tight.
	Aside bool `json:"aside,omitempty"`
}

// asideWindows are the windows of a provider that don't limit its agent
// (FEN-653). Fennec starts cursor-agent on its default model (Auto: no
// --model, LaunchArguments gives one only to Claude Code and Codex), and
// Auto and Composer draw on the Cursor Models pool only; Other Models is
// the third-party models' pool, and a spent Grok Bot allowance never stops
// Cursor requests (Magpie's routing.go Pooled, cursor plugin 0.2.12). Were
// the cursor agent ever given a non-Cursor model, Other Models would count
// again: take it out of here.
var asideWindows = map[string]map[string]bool{
	"cursor": {"Other Models": true, "Grok Bot": true},
}

// spanOf is a window's length as its name tells it: Magpie names rolling
// windows "<n> minutes|hours|days|weeks", then maybe " · <model>".
var spanName = regexp.MustCompile(`^(\d+) (minute|hour|day|week)s?\b`)

func spanOf(name string) int64 {
	m := spanName.FindStringSubmatch(name)
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	unit := map[string]int64{"minute": 60, "hour": 3600, "day": 86400, "week": 7 * 86400}[m[2]]
	return n * unit
}

// ProviderUsage is one signed-in subscription account.
type ProviderUsage struct {
	Provider string        `json:"provider"`
	Name     string        `json:"name"`
	Plan     string        `json:"plan,omitempty"`
	Account  string        `json:"account,omitempty"`
	Windows  []UsageWindow `json:"windows"`
	Resets   *UsageResets  `json:"resets,omitempty"`
	// Error is why the account couldn't be read (signed out, refused);
	// such an account has no windows.
	Error  string    `json:"error,omitempty"`
	ReadAt time.Time `json:"read_at,omitzero"`
}

// Tightest is the window with the least left, the one that runs out
// first, of those that limit the agent (not Aside); ok is false when the
// account has none.
func (p ProviderUsage) Tightest() (UsageWindow, bool) {
	var w UsageWindow
	ok := false
	for _, x := range p.Windows {
		if x.Aside {
			continue
		}
		if !ok || x.Left < w.Left {
			w, ok = x, true
		}
	}
	return w, ok
}

// Usage is every subscription account Magpie knows, readable ones first.
type Usage struct {
	Providers []ProviderUsage `json:"providers"`
	// ReadAt is when Magpie was last read; zero when it never answered.
	ReadAt time.Time `json:"read_at,omitzero"`
	// Error is why Magpie couldn't be read; Providers then hold the last
	// good reading, if any.
	Error string `json:"error,omitempty"`
	// Accounts stamps the set of accounts the reading is of; a client
	// waits for it to change (GET /v1/usage/wait/{accounts}).
	Accounts string `json:"accounts,omitempty"`
}

// magpieQuota is the part of Magpie's /v1/magpie/quotas entries used here.
type magpieQuota struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Plan     string `json:"plan"`
	User     string `json:"user"`
	Resets   *struct {
		Count    *int `json:"count"`
		ByWindow bool `json:"byWindow"`
		FiveHour int  `json:"fiveHour"`
		Weekly   int  `json:"weekly"`
		Each     []struct {
			ID string `json:"id"`
		} `json:"each"`
	} `json:"resets"`
	Windows []struct {
		Name      string    `json:"name"`
		Used      float64   `json:"used"`
		Remaining *float64  `json:"remaining"`
		ResetsAt  time.Time `json:"resetsAt"`
		// Text windows ("+$259 on us", "Unknown") carry a phrase, not
		// a share; Unit/Limit windows are money credits; Lane windows are
		// side allowances (image generation). None limits the agents.
		Text  bool    `json:"text"`
		Unit  string  `json:"unit"`
		Limit float64 `json:"limit"`
		Lane  string  `json:"lane"`
	} `json:"windows"`
	Error  string    `json:"error"`
	ReadAt time.Time `json:"readAt"`
}

// parseMagpieQuotas turns Magpie's report into the subscription accounts:
// the signed-in ones ("subscription": Claude, Codex, Cursor...) and the
// coding plans bought with a key ("plan": Kimi Code, Z.ai's GLM plan).
// Balances (money left on a key) are left out, and so are windows that
// aren't a share of an allowance.
func parseMagpieQuotas(body []byte) ([]ProviderUsage, error) {
	var report struct {
		Data []magpieQuota `json:"data"`
	}
	if err := json.Unmarshal(body, &report); err != nil {
		return nil, fmt.Errorf("magpie quotas: %w", err)
	}
	out := []ProviderUsage{}
	for _, q := range report.Data {
		if q.Kind != "" && q.Kind != "subscription" && q.Kind != "plan" {
			continue
		}
		p := ProviderUsage{Provider: q.Provider, Name: q.Name, Plan: q.Plan, Account: q.User, Error: q.Error, ReadAt: q.ReadAt, Windows: []UsageWindow{}}
		if q.Provider == "codex" && q.Error == "" && q.Resets != nil && q.Resets.Count != nil && *q.Resets.Count >= 0 {
			p.Resets = &UsageResets{Count: *q.Resets.Count}
			if p.Resets.Count > 0 && q.User != "" && len(q.Resets.Each) > 0 {
				p.Resets.Credit = q.Resets.Each[0].ID
			}
		}
		// FEN-653: Z.ai's GLM plan holds resets of its week and of its five
		// hours (Magpie byWindow). Only their counts: Magpie reads them and
		// a reset is spent on the vendor's page, so there is no credit and
		// no Reset button.
		if q.Provider == "zai" && q.Error == "" && q.Resets != nil && q.Resets.ByWindow && (q.Resets.Weekly > 0 || q.Resets.FiveHour > 0) {
			p.Resets = &UsageResets{Count: max(q.Resets.Weekly, 0), FiveHour: max(q.Resets.FiveHour, 0)}
		}
		if p.Name == "" {
			p.Name = q.Provider
		}
		for _, w := range q.Windows {
			// A window with no renewal yet (Z.ai's 5 hours before the
			// first request) is kept: its share still counts.
			if w.Text || w.Unit != "" || w.Limit != 0 || w.Lane != "" {
				continue
			}
			left := 100 - w.Used
			if w.Remaining != nil {
				left = *w.Remaining
			}
			var resets time.Time
			if !w.ResetsAt.IsZero() {
				resets = w.ResetsAt.UTC()
			}
			p.Windows = append(p.Windows, UsageWindow{Name: w.Name, Used: clampPct(w.Used), Left: clampPct(left), ResetsAt: resets, SpanSecs: spanOf(w.Name), Aside: asideWindows[q.Provider][w.Name]})
		}
		if p.Error == "" && len(p.Windows) == 0 {
			continue // nothing to say about it
		}
		out = append(out, p)
	}
	sortProviders(out, nil)
	return out, nil
}

// ProviderOrder ranks the agents FEN-491's multi-agent dispatch has never
// given work (dispatch.go in agents/owner): Codex, then Claude, then the
// others (#800). The Usages tab no longer uses it: since FEN-650 it lists
// accounts in the model order the person sets in Settings (model_order.go).
var ProviderOrder = []string{"codex", "claude"}

// ProviderRank is a provider's place in ProviderOrder; providers not in it
// come after, all with the same rank (so Magpie's order holds among them).
func ProviderRank(provider string) int {
	for i, p := range ProviderOrder {
		if p == provider {
			return i
		}
	}
	return len(ProviderOrder)
}

// sortProviders orders accounts by the model order (ModelRank of order, the
// person's from Settings; nil is DefaultModelOrder) and, within one
// provider, the readable ones before those that can't be read (signed out,
// revoked); otherwise as Magpie listed them (it puts the ones in use first).
func sortProviders(ps []ProviderUsage, order []string) {
	first := map[string]int{} // where each provider first appears
	for i, p := range ps {
		if _, ok := first[p.Provider]; !ok {
			first[p.Provider] = i
		}
	}
	key := func(p ProviderUsage) [3]int {
		unreadable := 0
		if p.Error != "" {
			unreadable = 1
		}
		return [3]int{ModelRank(order, p.Provider), first[p.Provider], unreadable}
	}
	sort.SliceStable(ps, func(i, j int) bool {
		a, b := key(ps[i]), key(ps[j])
		for k := range a {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return false
	})
}

// keepMetered drops the accounts that can't be read of providers that never
// report an allowance (FEN-472: Grok, whose plugin tells none even signed
// in, so the Mac's magpie shows no Grok card at all): such a row could never
// show usage. Providers seen with windows, now or in an earlier reading, keep
// their unreadable accounts (a revoked Codex or a signed-out Claude); seen
// records them.
func keepMetered(providers []ProviderUsage, seen map[string]bool) []ProviderUsage {
	for _, p := range providers {
		if len(p.Windows) > 0 {
			seen[p.Provider] = true
		}
	}
	out := []ProviderUsage{}
	for _, p := range providers {
		if p.Error != "" && len(p.Windows) == 0 && !seen[p.Provider] {
			continue
		}
		out = append(out, p)
	}
	return out
}

func clampPct(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return math.Max(0, math.Min(100, v))
}

// usageReader reads Magpie at most once per TTL; concurrent callers share
// one read.
type usageReader struct {
	mu     sync.Mutex
	last   Usage
	at     time.Time // when last was taken (success or failure)
	ok     bool      // whether the last read succeeded
	flight chan struct{}
	// metered are the providers that have reported allowance windows,
	// in any reading since start (keepMetered).
	metered map[string]bool
	// accounts is the set of accounts in Magpie's stores (usage_accounts.go);
	// nil in tests. seen is the stamp the last reading was taken at.
	accounts *accountSet
	seen     string
	names    []string // the account names of seen
	// retryGap is Magpie's own limit on a refresh of one card (its
	// remoteRefreshGap, 30 s), after which a card still missing is asked
	// for once more (#929).
	retryGap time.Duration

	url    string
	client *http.Client
	now    func() time.Time
}

var usage = func() *usageReader {
	u := newUsageReader(usageURL)
	u.accounts = magpieAccounts()
	return u
}()

// NewSubscriptionUsageSource reuses quota parsing and caching for an isolated
// service gateway. It never reads the process owner's account stores.
func NewSubscriptionUsageSource(endpoint string) func(context.Context) Usage {
	reader := newUsageReader(endpoint)
	return reader.read
}

func newUsageReader(url string) *usageReader {
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	return &usageReader{
		url: url,
		client: &http.Client{
			// Magpie answers from its copy at once; only its very first
			// read after starting waits on the vendors (it bounds that at
			// 12 s).
			Timeout: 15 * time.Second,
			Transport: &http.Transport{
				Proxy:       nil,
				DialContext: dialer.DialContext,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now: time.Now,
	}
}

// read is the cached reading, refreshed when older than its TTL. The read
// itself runs on its own, bounded by the client's timeout: a caller that
// stops waiting (ctx) gets the last reading and leaves the read to finish
// for the next caller, so a prompt built in a hurry doesn't spoil it.
func (u *usageReader) read(ctx context.Context) Usage {
	stamp, names := u.accounts.stampNames()
	u.mu.Lock()
	ttl := usageTTL
	if !u.ok {
		ttl = usageFailTTL
	}
	// FEN-472 (#839): accounts added or removed since the last reading
	// make it stale whatever its age, and Magpie is asked to read again.
	moved := !u.at.IsZero() && stamp != u.seen
	if !u.at.IsZero() && !moved && u.now().Sub(u.at) < ttl {
		v := u.last
		u.mu.Unlock()
		return v
	}
	wait := u.flight
	if wait == nil {
		wait = make(chan struct{})
		u.flight = wait
		var added []string
		if moved {
			added = newProviders(u.names, names)
		}
		go u.refresh(wait, stamp, names, moved, added)
	}
	u.mu.Unlock()
	select {
	case <-wait:
	case <-ctx.Done():
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.last
}

// refresh reads Magpie once and closes done. With fresh, Magpie reads every
// account again first (its own copy is up to a minute old and has no row
// for an account added since): only when the accounts changed.
//
// FEN-472 (#929): Magpie refreshes all its cards at most once in 30 s, and
// a provider switched back on (Devin off then on, 11 s apart) got no read:
// the board took a reading without it and kept it. Now each provider that
// gained an account or was switched on is asked for by itself (Magpie's
// limit is per card), and one still missing from the reading is asked for
// again once the limit has passed, and the waiters woken with it.
func (u *usageReader) refresh(done chan struct{}, stamp string, names []string, fresh bool, added []string) {
	if fresh {
		if len(added) == 0 {
			u.askMagpieAgain("")
		}
		for _, p := range added {
			u.askMagpieAgain(p)
		}
	}
	providers, err := u.fetch(context.Background())
	if err == nil {
		if missing := missingProviders(added, providers); len(missing) > 0 {
			gap := u.retryGap
			if gap == 0 {
				gap = 31 * time.Second
			}
			time.AfterFunc(gap, func() {
				for _, p := range missing {
					u.askMagpieAgain(p)
				}
				u.mu.Lock()
				u.at = time.Time{} // read again on the next ask
				u.mu.Unlock()
				u.accounts.bump()
			})
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.at = u.now()
	u.seen, u.names = stamp, names
	u.ok = err == nil
	if err == nil {
		if u.metered == nil {
			u.metered = map[string]bool{}
		}
		u.last = Usage{Providers: keepMetered(providers, u.metered), ReadAt: u.at.UTC()}
	} else {
		u.last.Error = err.Error()
		if u.last.Providers == nil {
			u.last.Providers = []ProviderUsage{}
		}
	}
	u.last.Accounts = stamp
	u.flight = nil
	close(done)
}

// askMagpieAgain has Magpie read every account's usage now (POST
// /v1/magpie/quotas/refresh, which it rate-limits itself), waiting for it.
// A provider ("devin") has only its cards read; "" every card.
func (u *usageReader) askMagpieAgain(provider string, account ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	target := strings.TrimSuffix(u.url, "/quotas") + "/quotas/refresh"
	if provider != "" {
		target += "?provider=" + url.QueryEscape(provider)
		if len(account) > 0 && account[0] != "" {
			target += "&user=" + url.QueryEscape(account[0])
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, nil)
	if err != nil {
		return
	}
	if res, err := u.client.Do(req); err == nil {
		io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
	}
}

// missingProviders are those of want with no row in a reading.
func missingProviders(want []string, ps []ProviderUsage) []string {
	var out []string
	for _, w := range want {
		found := false
		for _, p := range ps {
			if p.Provider == w {
				found = true
				break
			}
		}
		if !found {
			out = append(out, w)
		}
	}
	return out
}

func (u *usageReader) fetch(ctx context.Context) ([]ProviderUsage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.url, nil)
	if err != nil {
		return nil, err
	}
	res, err := u.client.Do(req)
	if err != nil {
		return nil, errors.New("Magpie isn't reachable")
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, errors.New("Magpie isn't reachable")
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Magpie answered %d", res.StatusCode)
	}
	return parseMagpieQuotas(body)
}

// SubscriptionUsage is what is left of each subscription account, read
// from Magpie at most every couple of minutes.
func (s Store) SubscriptionUsage(ctx context.Context) Usage {
	return s.inModelOrder(usage.read(ctx))
}

// inModelOrder is u with its accounts in the person's model order
// (FEN-650), on a copy: the reading is shared.
func (s Store) inModelOrder(u Usage) Usage {
	order := s.ModelOrder()
	if order == nil || len(u.Providers) < 2 {
		return u
	}
	u.Providers = slices.Clone(u.Providers)
	sortProviders(u.Providers, order)
	return u
}

// WaitSubscriptionUsage is SubscriptionUsage once the accounts differ from
// stamp (one added or removed in Magpie), or after at most wait (FEN-472).
// An empty or old stamp answers at once.
func (s Store) WaitSubscriptionUsage(ctx context.Context, stamp string, wait time.Duration) Usage {
	return s.inModelOrder(usage.wait(ctx, stamp, wait))
}

func (u *usageReader) wait(ctx context.Context, stamp string, wait time.Duration) Usage {
	if u.accounts != nil && stamp != "" {
		changed := u.accounts.changed() // before the look, so no change is missed
		if u.accounts.stamp() == stamp {
			t := time.NewTimer(wait)
			defer t.Stop()
			select {
			case <-changed:
			case <-t.C:
			case <-ctx.Done():
			}
		}
	}
	return u.read(ctx)
}

// UsageBrief is the usage as a few short lines for the owner agent's
// prompt, times in loc: one line per readable account, its windows with
// what is left and when each renews. "" when nothing is known.
func UsageBrief(u Usage, loc *time.Location, now time.Time) string {
	if loc == nil {
		loc = time.UTC
	}
	var b strings.Builder
	for _, p := range u.Providers {
		if _, ok := p.Tightest(); p.Error != "" || !ok {
			continue
		}
		b.WriteString("- ")
		b.WriteString(p.Name)
		if p.Plan != "" {
			fmt.Fprintf(&b, " (%s)", p.Plan)
		}
		b.WriteString(":")
		i := 0
		for _, w := range p.Windows {
			if w.Aside {
				continue
			}
			if i > 0 {
				b.WriteString(";")
			}
			i++
			fmt.Fprintf(&b, " %s %s%% left", w.Name, pct(w.Left))
			if !w.ResetsAt.IsZero() {
				fmt.Fprintf(&b, ", renews %s", briefTime(w.ResetsAt, loc, now))
			}
		}
		b.WriteString("\n")
	}
	if b.Len() == 0 {
		return ""
	}
	return b.String()
}

func pct(v float64) string {
	return fmt.Sprintf("%.0f", math.Round(v))
}

// briefTime is a renewal time in loc: the clock when it is within a day,
// else the date and clock. The prompt names the zone once, not per time.
func briefTime(t time.Time, loc *time.Location, now time.Time) string {
	if t.Sub(now) < 24*time.Hour {
		return t.In(loc).Format("15:04")
	}
	return t.In(loc).Format("01-02 15:04")
}
