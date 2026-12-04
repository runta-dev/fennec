// Package ingestion is the protocol every Fennec ingestion follows, and the
// supervisor that judges their health (FEN-334).
//
// An ingestion is a loop that looks at a source (the board, Discord, an
// inbox over SSH...) on a cadence and turns what it finds into events for a
// project's owner agent (FEN-328). Every ingestion registers with:
//
//   - its expected cadence, and the longest one run may take (Spec);
//   - a probe that only checks its dependencies are reachable (ssh connects,
//     a token is valid), under a short timeout (Ingestion.Probe);
//   - a heartbeat after each run: when, success or failure, how many items it
//     fetched. The supervisor records it from the run's result (Heartbeat).
//
// Health is judged from outside by the Supervisor, never self-reported, since
// a hung script reports nothing:
//
//   - hung: a run exceeds MaxRun. The supervisor kills it (cancels its
//     context; a command ingestion's whole process group gets SIGKILL) and
//     marks it down;
//   - heartbeat missing: no heartbeat for more than 2× the cadence: down;
//   - dependency broken: the probe fails: degraded;
//   - idle or spinning: runs succeed but fetch nothing for far longer than
//     usual, or far fewer items than usual: suspicious.
//
// On a transition to down or suspicious the supervisor calls its Sink's
// Alert with the recent logs, the last output and the probe result, so the
// owner agent can investigate and fix it.
package ingestion

import (
	"context"
	"time"
)

// Health is an ingestion's state as the supervisor judges it.
type Health string

const (
	// Starting: registered, no run has finished yet.
	Starting   Health = "starting"
	OK         Health = "ok"
	Degraded   Health = "degraded"
	Down       Health = "down"
	Suspicious Health = "suspicious"
)

// severity orders healths for "the worst finding wins".
func (h Health) severity() int {
	switch h {
	case Down:
		return 4
	case Degraded:
		return 3
	case Suspicious:
		return 2
	case Starting:
		return 1
	}
	return 0
}

// Alarming reports whether a transition into h wakes the owner agent.
func (h Health) Alarming() bool { return h == Down || h == Suspicious }

// Spec is what an ingestion registers with.
type Spec struct {
	// Name identifies the ingestion within its project, e.g. "board-patrol".
	Name string
	// Project is the project whose owner agent owns it.
	Project string
	// Title is how people see it, e.g. "Board patrol".
	Title string
	// Cadence is how often it runs.
	Cadence time.Duration
	// MaxRun is the longest a single run may take before it counts as hung.
	// Zero means a run may last forever: a long-running process (FEN-458,
	// a trigger that tails a log or holds a websocket) is alive while it
	// runs, and its run ending is what needs a restart.
	MaxRun time.Duration
	// ProbeTimeout bounds the probe; zero means 10 s.
	ProbeTimeout time.Duration
	// IdleAfter: successful runs that fetched nothing for this long, while
	// earlier runs usually fetched something, are suspicious. Zero turns the
	// idle check off.
	IdleAfter time.Duration
	// LowRatio: the last few successful runs averaging below this share of
	// the usual volume are suspicious. Zero means 0.1; negative turns the
	// check off.
	LowRatio float64
	// Start: the first run is not before this time (FEN-441: a watcher
	// that first checks a day after it is created, or that already checked
	// before the thread service restarted). Zero runs at the next Check.
	Start time.Time
}

// Key names an ingestion across projects.
func (s Spec) Key() string { return s.Project + "/" + s.Name }

func (s Spec) probeTimeout() time.Duration {
	if s.ProbeTimeout > 0 {
		return s.ProbeTimeout
	}
	return 10 * time.Second
}

func (s Spec) lowRatio() float64 {
	if s.LowRatio == 0 {
		return 0.1
	}
	return s.LowRatio
}

// Result is what one run fetched.
type Result struct {
	// Items is how many items the run fetched from its source.
	Items int
	// Output is a short account of the run, kept as the last output.
	Output string
	// Counts break the run down for people (e.g. the patrol's threads,
	// running and abnormal), so clients can describe it in their language.
	Counts map[string]int
	// Next, when set, is how long after this run ends the next one starts,
	// instead of the cadence from its start (FEN-458: a script that asks to
	// run again in 2 h, or a crashed process restarted after a backoff).
	Next time.Duration
}

// Ingestion is one source. Run must return when ctx ends; one that doesn't is
// abandoned (and marked down) all the same.
type Ingestion interface {
	Spec() Spec
	// Probe checks only that the dependencies are reachable.
	Probe(ctx context.Context) error
	// Run does one pass over the source.
	Run(ctx context.Context) (Result, error)
}

// Heartbeat is the record of one finished run.
type Heartbeat struct {
	Started  time.Time      `json:"started"`
	At       time.Time      `json:"at"`
	OK       bool           `json:"ok"`
	Items    int            `json:"items"`
	Error    string         `json:"error,omitempty"`
	Duration time.Duration  `json:"duration"`
	Counts   map[string]int `json:"counts,omitempty"`
}

// Probe is the last probe's result.
type Probe struct {
	At    time.Time `json:"at"`
	OK    bool      `json:"ok"`
	Error string    `json:"error,omitempty"`
}

// Status is an ingestion as the supervisor sees it, for clients and alerts.
type Status struct {
	Builtin bool          `json:"builtin"`
	Name    string        `json:"name"`
	Project string        `json:"project"`
	Title   string        `json:"title"`
	Cadence time.Duration `json:"cadence"`
	MaxRun  time.Duration `json:"max_run"`
	Health  Health        `json:"health"`
	// Reason says why it is not ok, in a few words.
	Reason string    `json:"reason,omitempty"`
	Since  time.Time `json:"since"`
	// Running is when the run in progress started; zero when idle.
	Running   time.Time  `json:"running,omitempty"`
	Last      *Heartbeat `json:"last,omitempty"`
	Probe     *Probe     `json:"probe,omitempty"`
	Usual     float64    `json:"usual,omitempty"` // items per run, usually
	Logs      []string   `json:"logs,omitempty"`
	Output    string     `json:"output,omitempty"`
	Kills     int        `json:"kills,omitempty"`
	LastItems time.Time  `json:"last_items,omitempty"` // last run that fetched something
	// Runs are the latest heartbeats, oldest first (at most keepRuns).
	Runs      []Heartbeat   `json:"runs,omitempty"`
	IdleAfter time.Duration `json:"idle_after,omitempty"`
	// Next is when its next run is due (FEN-457), so a watcher whose first
	// check is hours away can say so instead of "starting".
	Next time.Time `json:"next,omitempty"`
}

// Sink receives what the supervisor finds.
type Sink interface {
	// Changed records an ingestion's new health (and every status update:
	// prev == st.Health then).
	Changed(st Status, prev Health)
	// Alert wakes the owner agent: st just turned down or suspicious.
	Alert(st Status)
}
