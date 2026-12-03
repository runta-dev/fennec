package main

import (
	"context"
	"sync"
	"time"
)

// Outcome of one probe: the unit's command at one commit.
type Outcome int

const (
	Pass  Outcome = iota
	Fail          // the command failed (tests, build, or its own timeout)
	Error         // nothing ran (no computer had room, sync failed)
)

func (o Outcome) String() string {
	return [...]string{"pass", "fail", "error"}[o]
}

// Prober runs the unit at one commit.
type Prober func(ctx context.Context, sha string) Outcome

// Probe is one probe as it happened.
type Probe struct {
	SHA     string  `json:"sha"`
	Outcome string  `json:"outcome"`
	Seconds float64 `json:"s"`
}

// Status of a bisection.
const (
	Located       = "located"        // FirstBad broke it: it fails twice, its parent passes twice
	Flaky         = "flaky"          // the same commit both passed and failed
	NotReproduced = "not_reproduced" // the bad commit passes on rerun: flaky, or depends on the night
	Infra         = "infra"          // probes could not run
	TimedOut      = "timeout"        // the deadline passed first
)

// Result of a bisection over (good, bad].
type Result struct {
	Status   string  `json:"status"`
	FirstBad string  `json:"first_bad,omitempty"`
	Parent   string  `json:"parent,omitempty"`
	Probes   []Probe `json:"probes"`
	Seconds  float64 `json:"s"`
	// Mixed: some commit gave both outcomes, or a pass sat above a fail.
	Mixed bool `json:"mixed,omitempty"`
}

// Bisect finds the first commit in commits (oldest first, the last one the
// nightly's bad head) whose probe fails, starting from good (the last green
// nightly's head). It probes up to parallel commits per round, splitting the
// range into parallel+1 parts, and confirms the bad head in the first round.
// The answer is verified: the first bad commit must fail again and its
// parent pass again, or the failure is reported as flaky.
func Bisect(ctx context.Context, good string, commits []string, parallel int, probe Prober) Result {
	start := time.Now()
	if parallel < 1 {
		parallel = 1
	}
	line := append([]string{good}, commits...)
	n := len(line) - 1
	seen := map[int][]Outcome{0: {Pass}, n: {Fail}} // the two nightlies
	var mu sync.Mutex
	res := Result{}
	run := func(idx []int) bool {
		out := make([]Outcome, len(idx))
		var wg sync.WaitGroup
		for i, k := range idx {
			wg.Add(1)
			go func() {
				defer wg.Done()
				t := time.Now()
				o := probe(ctx, line[k])
				if o == Error && ctx.Err() == nil {
					o = probe(ctx, line[k]) // once more: no room, or the sync broke
				}
				out[i] = o
				mu.Lock()
				res.Probes = append(res.Probes, Probe{SHA: line[k], Outcome: o.String(), Seconds: time.Since(t).Seconds()})
				mu.Unlock()
			}()
		}
		wg.Wait()
		for i, k := range idx {
			if out[i] == Error {
				return false
			}
			seen[k] = append(seen[k], out[i])
		}
		return true
	}
	finish := func(status string) Result {
		res.Status = status
		if ctx.Err() != nil && status != Located && status != Flaky {
			res.Status = TimedOut
		}
		res.Seconds = time.Since(start).Seconds()
		return res
	}
	mixed := func(k int) bool {
		s := seen[k]
		for _, o := range s {
			if o != s[0] {
				return true
			}
		}
		return false
	}

	lo, hi := 0, n
	confirmed := false
	for {
		if ctx.Err() != nil {
			return finish(TimedOut)
		}
		var idx []int
		if !confirmed {
			idx = append(idx, n)
		}
		for _, k := range splitPoints(lo, hi, parallel-len(idx)) {
			idx = append(idx, k)
		}
		if len(idx) == 0 {
			break
		}
		if !run(idx) {
			return finish(Infra)
		}
		if !confirmed {
			confirmed = true
			if last := seen[n][len(seen[n])-1]; last == Pass {
				// The nightly failed here and the rerun passed: once more.
				if !run([]int{n}) {
					return finish(Infra)
				}
				if seen[n][len(seen[n])-1] == Pass {
					return finish(NotReproduced)
				}
				res.Mixed = true
				return finish(Flaky)
			}
		}
		// Lowest failing index in (lo, hi], highest passing below it.
		newHi := hi
		for k := lo + 1; k <= hi; k++ {
			if s, ok := seen[k]; ok && s[len(s)-1] == Fail {
				newHi = k
				break
			}
		}
		newLo := lo
		for k := lo; k < newHi; k++ {
			if s, ok := seen[k]; ok && s[len(s)-1] == Pass {
				newLo = k
			}
		}
		for k := newHi + 1; k <= hi; k++ {
			if s, ok := seen[k]; ok && s[len(s)-1] == Pass {
				res.Mixed = true // passes above a failure
			}
		}
		lo, hi = newLo, newHi
		if hi-lo <= 1 {
			break
		}
	}
	res.FirstBad, res.Parent = line[hi], line[lo]
	// Verify: each side once more, together.
	if !run([]int{hi, lo}) {
		return finish(Infra)
	}
	if mixed(hi) || mixed(lo) || seen[hi][len(seen[hi])-1] != Fail || seen[lo][len(seen[lo])-1] != Pass {
		res.Mixed = true
		return finish(Flaky)
	}
	if res.Mixed {
		return finish(Flaky)
	}
	return finish(Located)
}

// splitPoints picks up to k indexes strictly inside (lo, hi) that cut it
// into k+1 nearly equal parts.
func splitPoints(lo, hi, k int) []int {
	gap := hi - lo - 1
	if gap <= 0 || k <= 0 {
		return nil
	}
	if k > gap {
		k = gap
	}
	var out []int
	for i := 1; i <= k; i++ {
		p := lo + (hi-lo)*i/(k+1)
		if p <= lo {
			p = lo + 1
		}
		if p >= hi {
			p = hi - 1
		}
		if len(out) == 0 || out[len(out)-1] != p {
			out = append(out, p)
		}
	}
	return out
}
