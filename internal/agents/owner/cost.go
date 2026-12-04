package owner

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// FEN-420: whether a project's next owner agent turn goes on in the
// conversation of the last one (reuse) or starts a fresh one is a cost
// comparison, not a fixed token cap.
//
// Prices are multiples of the model's base input price: r to read the
// prompt cache, w to write it (the TTL's price: Claude Code through Magpie
// writes 1-hour marks). With C the reused conversation's context, S the
// stable prefix (Claude Code's and our system prompt and tools, read from
// the cache by a fresh conversation), D the fresh conversation's first
// message (board, recent channel, the new messages; written), F = S + D,
// m the turn's new message in a reused conversation (written) and n the
// model calls of a turn:
//
//	reuse ≈ w·m + n·r·C
//	fresh ≈ r·S + w·D + (n−1)·r·F
//
// The tool results and the answer cost the same either way and cancel; a
// fresh conversation's first call reads only S. Reuse is cheaper while
//
//	C < C* = (r·S + w·D + (n−1)·r·F − w·m) / (n·r)
//
// and the cache is warm. Reuse's cost only grows with C, and C only grows
// while a conversation goes on, so the first turn past C* is the right one
// to start fresh: waiting longer only adds cost (greedy is optimal). Once
// the cache has expired, reuse writes all of C again (w·C > fresh), so the
// turn always starts fresh.

// Prices are the model's prices as multiples of its input price.
type Prices struct {
	Read    float64 `json:"read"`     // cache read
	Write   float64 `json:"write"`    // cache write, 5-minute TTL
	Write1h float64 `json:"write_1h"` // cache write, 1-hour TTL
	Output  float64 `json:"output"`
}

// defaultPrices are Anthropic's published ratios, used only when Magpie
// lists no pricing for the model.
var defaultPrices = Prices{Read: 0.1, Write: 1.25, Write1h: 2, Output: 5}

// listedPrices is the pricing Magpie's /v1/models gives a model, in
// dollars per token.
type listedPrices struct {
	Prompt     string `json:"prompt"`
	Completion string `json:"completion"`
	CacheRead  string `json:"input_cache_read"`
	CacheWrite string `json:"input_cache_write"`
	// Write1h, when Magpie lists it; else the 1-hour write is the 5-minute
	// one scaled as Anthropic prices them (2 / 1.25 of it).
	CacheWrite1h string `json:"input_cache_write_1h"`
}

func (l listedPrices) prices() (Prices, bool) {
	num := func(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }
	in := num(l.Prompt)
	if in <= 0 || num(l.CacheRead) <= 0 || num(l.CacheWrite) <= 0 {
		return Prices{}, false
	}
	p := Prices{Read: num(l.CacheRead) / in, Write: num(l.CacheWrite) / in, Output: num(l.Completion) / in}
	if w := num(l.CacheWrite1h); w > 0 {
		p.Write1h = w / in
	} else {
		p.Write1h = p.Write * defaultPrices.Write1h / defaultPrices.Write
	}
	if p.Output <= 0 {
		p.Output = defaultPrices.Output
	}
	round := func(v float64) float64 { return math.Round(v*1e4) / 1e4 }
	p = Prices{round(p.Read), round(p.Write), round(p.Write1h), round(p.Output)}
	return p, true
}

// WriteFor is the cache write price for a TTL.
func (p Prices) WriteFor(ttl time.Duration) float64 {
	if ttl > 5*time.Minute {
		return p.Write1h
	}
	return p.Write
}

// Cost is calls' price in base input tokens.
func (p Prices) Cost(c Calls, ttl time.Duration) float64 {
	return float64(c.Input) + p.Read*float64(c.CacheRead) + p.WriteFor(ttl)*float64(c.CacheWrite) + p.Output*float64(c.Output)
}

// PromptCost is Cost without the output.
func (p Prices) PromptCost(c Calls, ttl time.Duration) float64 {
	return p.Cost(c, ttl) - p.Output*float64(c.Output)
}

// Turn is what the reuse decision knows of the coming turn, in tokens.
type Turn struct {
	C float64 // the reused conversation's context
	S float64 // stable prefix
	D float64 // a fresh conversation's first message
	M float64 // the new message in the reused conversation
	N float64 // model calls per turn
}

// ReuseCost is the turn's prompt cost in the reused conversation, its
// cache warm.
func (p Prices) ReuseCost(t Turn, w float64) float64 { return w*t.M + t.N*p.Read*t.C }

// ColdReuseCost is ReuseCost once the cache has expired: all of C is
// written again.
func (p Prices) ColdReuseCost(t Turn, w float64) float64 {
	return w*(t.C+t.M) + (t.N-1)*p.Read*(t.C+t.M)
}

// FreshCost is the turn's prompt cost in a fresh conversation.
func (p Prices) FreshCost(t Turn, w float64) float64 {
	return p.Read*t.S + w*t.D + (t.N-1)*p.Read*(t.S+t.D)
}

// BreakEven is C*: reuse is cheaper below it.
func (p Prices) BreakEven(t Turn, w float64) float64 {
	n := math.Max(t.N, 1)
	return (p.Read*t.S + w*t.D + (n-1)*p.Read*(t.S+t.D) - w*t.M) / (n * p.Read)
}

// ReuseConfig sets the owner agent's conversation reuse (FEN-420). The
// zero value is the default.
type ReuseConfig struct {
	// Off starts every turn fresh.
	Off bool
	// CacheTTL is how long the cache the upstream writes lasts after its
	// last read: Claude Code through Magpie writes 1-hour marks, and
	// Magpie keeps the conversation's Claude Code as long (idleLongest).
	CacheTTL time.Duration
	// Margin is kept off CacheTTL, so a turn doesn't start just as the
	// cache goes.
	Margin time.Duration
	// MaxContext caps a reused conversation for the answers' quality, not
	// for cost: the cost comparison decides below it.
	MaxContext int
	// Prices, when set, replaces the prices Magpie lists.
	Prices *Prices
}

const (
	defaultCacheTTL = time.Hour
	defaultMargin   = 2 * time.Minute
	// FEN-604/FEN-959: after FEN-525's explicit finish cut calls per turn to ~2,
	// BreakEven C* rose past 200k and reused sessions drifted high. With the
	// leaner prefix/dynamic baseline (~30k fresh), capping reuse at 55k keeps
	// high reuse (~25k headroom) while keeping mean prompt tokens under 100k.
	defaultMaxContext = 55_000
)

// ReuseConfigFromEnv reads FENNEC_OWNER_REUSE (off), FENNEC_OWNER_CACHE_TTL
// (a duration), FENNEC_OWNER_MAX_CONTEXT (tokens) and FENNEC_OWNER_PRICES
// ("read=0.1,write=1.25,write_1h=2,output=5").
func ReuseConfigFromEnv() ReuseConfig {
	var c ReuseConfig
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("FENNEC_OWNER_REUSE"))); v == "off" || v == "0" || v == "false" {
		c.Off = true
	}
	if d, err := time.ParseDuration(os.Getenv("FENNEC_OWNER_CACHE_TTL")); err == nil && d > 0 {
		c.CacheTTL = d
	}
	if n, err := strconv.Atoi(os.Getenv("FENNEC_OWNER_MAX_CONTEXT")); err == nil && n > 0 {
		c.MaxContext = n
	}
	if v := os.Getenv("FENNEC_OWNER_PRICES"); v != "" {
		p := defaultPrices
		for _, kv := range strings.Split(v, ",") {
			k, val, _ := strings.Cut(strings.TrimSpace(kv), "=")
			f, err := strconv.ParseFloat(val, 64)
			if err != nil {
				continue
			}
			switch k {
			case "read":
				p.Read = f
			case "write":
				p.Write = f
			case "write_1h":
				p.Write1h = f
			case "output":
				p.Output = f
			}
		}
		c.Prices = &p
	}
	return c
}

// codexCacheTTL is how long Codex keeps a conversation's prompt cache
// (FEN-485, measured through Magpie on 2026-12-02: a conversation idle
// 6, 12, 25 and 45 minutes still read its whole prefix from the cache;
// longer was not measured).
var codexCacheTTL = 45 * time.Minute

// reuseFor is the reuse setting for a conversation on model: Codex keeps
// its cache shorter than the hour Claude Code's marks last, unless
// FENNEC_OWNER_CACHE_TTL says otherwise.
func (r Runner) reuseFor(model string) ReuseConfig {
	c := r.Reuse
	if c.CacheTTL == 0 && providerOf(model) == "codex" {
		c.CacheTTL = codexCacheTTL
	}
	return c
}

func (c ReuseConfig) ttl() time.Duration {
	if c.CacheTTL > 0 {
		return c.CacheTTL
	}
	return defaultCacheTTL
}

func (c ReuseConfig) margin() time.Duration {
	if c.Margin > 0 {
		return min(c.Margin, c.ttl()/4)
	}
	return min(defaultMargin, c.ttl()/4)
}

func (c ReuseConfig) maxContext() int {
	if c.MaxContext > 0 {
		return c.MaxContext
	}
	return defaultMaxContext
}

// decision is the reuse decision of one turn.
type decision struct {
	reuse  bool
	why    string
	turn   Turn
	cstar  float64
	reuseC float64 // ReuseCost (cold when the cache has expired)
	freshC float64
}

// decide compares the turn's cost both ways. age is the time since the
// conversation's last model call.
func (c ReuseConfig) decide(p Prices, t Turn, age time.Duration) decision {
	w := p.WriteFor(c.ttl())
	d := decision{turn: t, cstar: p.BreakEven(t, w), freshC: p.FreshCost(t, w)}
	switch {
	case age >= c.ttl()-c.margin():
		d.reuseC = p.ColdReuseCost(t, w)
		d.why = fmt.Sprintf("cache cold (%s since the last call, TTL %s)", age.Round(time.Second), c.ttl())
	case int(t.C+t.M) > c.maxContext():
		d.reuseC = p.ReuseCost(t, w)
		d.why = fmt.Sprintf("context %.0f past the cap %d", t.C+t.M, c.maxContext())
	default:
		d.reuseC = p.ReuseCost(t, w)
		d.reuse = d.reuseC < d.freshC
		if d.reuse {
			d.why = fmt.Sprintf("C %.0f < C* %.0f", t.C, d.cstar)
		} else {
			d.why = fmt.Sprintf("C %.0f ≥ C* %.0f", t.C, d.cstar)
		}
	}
	return d
}
