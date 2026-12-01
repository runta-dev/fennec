package owner

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Quota (FEN-471, #654): the owner agent works around the clock; how hard
// it pushes depends on how much of the subscriptions' allowance is left.
// Magpie reads every subscription provider's usage (FEN-472) and serves it
// on its loopback listener; this is the owner agent's side of that.
//
// Contract (agreed with FEN-472): GET {MagpieURL}/usage, served from
// Magpie's cache, answers
//
//	{"readAt": "2026-12-01T15:00:00Z", "providers": [{"provider": "claude",
//	  "name": "Claude", "user": "…", "plan": "max", "windows": [{"name": "5h",
//	  "used": 42.5, "resetsAt": "2026-12-01T17:00:00Z", "windowSecs": 18000}]}]}
//
// with provider.SubscriptionQuota's field names: used is a percentage
// (0–100); unlimited and text windows carry no reading; windowSecs is the
// window's length (without it only what is left counts). A 404 or an error
// is "unknown": the middle pace.

// Usage is Magpie's reading of the subscriptions.
type Usage struct {
	ReadAt    time.Time       `json:"readAt"`
	Providers []UsageProvider `json:"providers"`
}

// UsageProvider is one subscription account.
type UsageProvider struct {
	Provider string        `json:"provider"`
	Name     string        `json:"name"`
	User     string        `json:"user,omitempty"`
	Plan     string        `json:"plan,omitempty"`
	Windows  []UsageWindow `json:"windows"`
}

// UsageWindow is one allowance window.
type UsageWindow struct {
	Name       string     `json:"name"`
	Used       float64    `json:"used"`
	ResetsAt   *time.Time `json:"resetsAt,omitempty"`
	WindowSecs int64      `json:"windowSecs,omitempty"`
	Unlimited  bool       `json:"unlimited,omitempty"`
	Text       bool       `json:"text,omitempty"`
}

// Quota levels, from the tightest window of any subscription.
const (
	QuotaUnknown = "unknown"
	QuotaPlenty  = "plenty"
	QuotaNormal  = "normal"
	QuotaTight   = "tight"
)

// windowLevel judges one window. Left is 100−used. Pace is the share used
// over the share of the window gone by: above 1 it runs out before it
// resets.
//   - tight: under 15% left, or over half used at a pace that runs out
//     (pace > 1.2) — keep it for the person's own requests;
//   - plenty: half or more left at a pace well under the window (< 0.8),
//     or 30% or more left that resets within two hours (use it or lose it);
//   - normal otherwise.
func windowLevel(w UsageWindow, now time.Time) string {
	if w.Unlimited || w.Text {
		return QuotaPlenty
	}
	left := 100 - w.Used
	pace := -1.0
	var resetIn time.Duration
	if w.ResetsAt != nil {
		resetIn = w.ResetsAt.Sub(now)
	}
	if w.WindowSecs > 0 && w.ResetsAt != nil {
		span := time.Duration(w.WindowSecs) * time.Second
		gone := 1 - float64(resetIn)/float64(span)
		if gone > 0.05 {
			pace = (w.Used / 100) / gone
		}
	}
	switch {
	case left < 15, left < 50 && pace > 1.2:
		return QuotaTight
	case left >= 50 && pace >= 0 && pace < 0.8,
		left >= 30 && w.ResetsAt != nil && resetIn > 0 && resetIn <= 2*time.Hour:
		return QuotaPlenty
	case left >= 70 && pace < 0:
		return QuotaPlenty
	}
	return QuotaNormal
}

var levelRank = map[string]int{QuotaTight: 0, QuotaNormal: 1, QuotaUnknown: 1, QuotaPlenty: 2}

// Level is the tightest of all the subscriptions' windows: threads may go
// to any of them.
func (u *Usage) Level(now time.Time) string {
	if u == nil {
		return QuotaUnknown
	}
	level, seen := QuotaPlenty, false
	for _, p := range u.Providers {
		for _, w := range p.Windows {
			if w.Text {
				continue
			}
			seen = true
			if l := windowLevel(w, now); levelRank[l] < levelRank[level] {
				level = l
			}
		}
	}
	if !seen {
		return QuotaUnknown
	}
	return level
}

// Line is the quota in one line for a prompt: the level, then each
// provider's windows (left, resets), in the person's zone.
func (u *Usage) Line(now time.Time, loc *time.Location) string {
	level := u.Level(now)
	if u == nil || level == QuotaUnknown {
		return "Quota: unknown (Magpie gave no reading); keep a middle pace."
	}
	var parts []string
	for _, p := range u.Providers {
		var ws []string
		for _, w := range p.Windows {
			if w.Text || w.Unlimited {
				continue
			}
			s := fmt.Sprintf("%s %.0f%% left", w.Name, 100-w.Used)
			if w.ResetsAt != nil {
				s += ", resets " + stamp(*w.ResetsAt, loc, "01-02 15:04")
			}
			ws = append(ws, s)
		}
		if len(ws) == 0 {
			continue
		}
		name := p.Name
		if name == "" {
			name = p.Provider
		}
		parts = append(parts, name+" ("+strings.Join(ws, "; ")+")")
	}
	sort.Strings(parts)
	return fmt.Sprintf("Quota: %s — %s.", level, strings.Join(parts, ", "))
}

// usageCache keeps Magpie's reading for usageTTL.
type usageCache struct {
	mu   sync.Mutex
	at   time.Time
	read *Usage
}

// usageTTL: Magpie caches the vendors' readings itself; five minutes is
// as fresh as a pacing decision needs.
const usageTTL = 5 * time.Minute

// usage is Magpie's reading of the subscriptions, nil when unknown.
func (m *Magpie) usage(ctx context.Context) *Usage {
	if m == nil {
		return nil
	}
	c := &m.quota
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < usageTTL {
		return c.read
	}
	c.at, c.read = time.Now(), nil
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := m.request(cctx, "GET", "/usage", nil)
	if err != nil {
		return nil
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var u Usage
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&u) != nil {
		return nil
	}
	c.read = &u
	return c.read
}

// quota is the current reading for the runner (nil Magpie in some tests).
func (r Runner) quota() *Usage {
	if r.Usage != nil {
		return r.Usage()
	}
	return r.Magpie.usage(context.Background())
}
