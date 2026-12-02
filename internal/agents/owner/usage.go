package owner

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"fennec/internal/board"
)

// Quota (FEN-471, #654): the owner agent works around the clock; how hard
// it pushes depends on how much of the subscriptions' allowance is left.
// The board reads it from the local Magpie's quota report (FEN-472,
// board.Store.SubscriptionUsage: /v1/magpie/quotas, cached 2 minutes, no
// timer); Start hands it to the runner as Runner.Usage, turned into the
// Usage here by fromBoard. Without a reading the level is "unknown": the
// middle pace.
//
// Used is a percentage (0–100); unlimited and text windows carry no
// reading; WindowSecs is the window's length (without it only what is left
// counts).

// Usage is the subscriptions' reading, as the owner agent paces by it.
type Usage struct {
	ReadAt    time.Time       `json:"readAt"`
	Providers []UsageProvider `json:"providers"`
	// Own is the provider the owner agent runs on now (FEN-485, its
	// model's); "" is Claude.
	Own           string `json:"-"`
	dispatchLevel string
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

// Quota levels (Level).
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

// providerLevel is a provider's tightest window; "" when it has none
// with a reading.
func providerLevel(p UsageProvider, now time.Time) string {
	level := ""
	for _, w := range p.Windows {
		if w.Text {
			continue
		}
		if l := windowLevel(w, now); level == "" || levelRank[l] < levelRank[level] {
			level = l
		}
	}
	return level
}

func (u *Usage) Level(now time.Time) string {
	if u == nil {
		return QuotaUnknown
	}
	if u.dispatchLevel != "" {
		return u.dispatchLevel
	}
	best := ""
	for _, p := range u.Providers {
		l := providerLevel(p, now)
		if l == "" {
			continue
		}
		if best == "" || levelRank[l] > levelRank[best] {
			best = l
		}
	}
	if best == "" {
		return QuotaUnknown
	}
	return best
}

func (r Runner) dispatchQuota(project string, now time.Time) *Usage {
	u := r.modelQuota()
	p, err := r.Store.Project(project)
	if err != nil {
		return nil
	}
	pool := p.Pool()
	if fixed := p.FixedAgent(); fixed != "" {
		pool = []string{fixed}
	}
	if len(pool) == 0 {
		return &Usage{dispatchLevel: QuotaTight}
	}
	if u == nil {
		return nil
	}
	out := &Usage{ReadAt: u.ReadAt, dispatchLevel: QuotaTight}
	for _, agent := range pool {
		level, ok := agentLevel(u, agent, now)
		if !ok {
			continue
		}
		if levelRank[level] > levelRank[out.dispatchLevel] {
			out.dispatchLevel = level
		}
		if level == QuotaUnknown {
			continue
		}
		for _, provider := range u.Providers {
			if strings.EqualFold(provider.Provider, agentProvider[agent]) {
				out.Providers = append(out.Providers, provider)
			}
		}
	}
	return out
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
		parts = append(parts, name+" "+providerLevel(p, now)+" ("+strings.Join(ws, "; ")+")")
	}
	sort.Strings(parts)
	return fmt.Sprintf("Quota: %s — %s.", level, strings.Join(parts, ", "))
}

// quotaWait bounds how long a wake waits for a reading: the board answers
// from its copy at once, so this only matters on Magpie's first read after
// it starts, and the wake then goes on as "unknown" rather than late.
const quotaWait = 1500 * time.Millisecond

// boardQuota is Runner.Usage reading the board (FEN-472).
func boardQuota(b UsageBoard) func() *Usage {
	return func() *Usage {
		ctx, cancel := context.WithTimeout(context.Background(), quotaWait)
		defer cancel()
		return fromBoard(b.SubscriptionUsage(ctx))
	}
}

// fromBoard is the board's reading as a Usage: the accounts that read,
// nil when none does (unknown).
func fromBoard(u board.Usage) *Usage {
	out := &Usage{ReadAt: u.ReadAt}
	for _, p := range u.Providers {
		if _, ok := p.Tightest(); p.Error != "" || !ok {
			continue
		}
		up := UsageProvider{Provider: p.Provider, Name: p.Name, User: p.Account, Plan: p.Plan}
		for _, w := range p.Windows {
			// FEN-653: a pool the agent doesn't draw on (Cursor's Other
			// Models) never makes its subscription tight.
			if w.Aside {
				continue
			}
			uw := UsageWindow{Name: w.Name, Used: 100 - w.Left, WindowSecs: w.SpanSecs}
			if !w.ResetsAt.IsZero() {
				at := w.ResetsAt
				uw.ResetsAt = &at
			}
			up.Windows = append(up.Windows, uw)
		}
		out.Providers = append(out.Providers, up)
	}
	if len(out.Providers) == 0 {
		return nil
	}
	return out
}

// quota is the current reading for the runner: Runner.Usage (the board's,
// set by Start; tests stand in their own), nil (unknown) without one.
func (r Runner) quota() *Usage {
	if r.Usage != nil {
		u := r.Usage()
		if u != nil && r.Magpie != nil {
			u.Own = providerOf(r.Magpie.Current())
		}
		return u
	}
	return nil
}

// modelQuota is the reading the model choice goes by (FEN-485): the
// board's last one without waiting for a stale one to be read again (a
// person's message must not wait for Magpie's quota report); the read it
// starts serves the next run. Runner.ModelUsage, else Runner.Usage.
func (r Runner) modelQuota() *Usage {
	if r.ModelUsage != nil {
		return r.ModelUsage()
	}
	if r.Usage != nil {
		return r.Usage()
	}
	return nil
}

// boardQuotaNow is Runner.ModelUsage reading the board: whatever it has,
// at once.
func boardQuotaNow(b UsageBoard) func() *Usage {
	return func() *Usage {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return fromBoard(b.SubscriptionUsage(ctx))
	}
}
