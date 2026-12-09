// Package placement decides which computer runs a user's heavy work: the
// cloud computer, or one of the worker computers the user added (FEN-771).
// Agent sessions stay on the cloud computer (FEN-179); builds and tests go
// where there is room, and every decision is recorded.
package placement

import (
	"fennec/internal/tailnet"
	"math"
	"sort"
	"strings"
)

// Platforms a command can need. PlatformAny runs anywhere (Go and Rust
// builds and tests usually do); a named one needs that operating system.
const (
	PlatformAny   = "any"
	PlatformLinux = "linux"
	PlatformMacOS = "macos"
)

// Destinations other than a worker's alias.
const (
	Cloud       = "cloud"
	Deferred    = "deferred"
	Unavailable = "unavailable"
)

// Reasons recorded with a decision.
const (
	ReasonCloudHasRoom   = "cloud_has_capacity"
	ReasonCloudBusy      = "cloud_busy"
	ReasonPlatform       = "platform"
	ReasonWorkersBusy    = "workers_busy"
	ReasonNoWorker       = "no_worker_online"
	ReasonNoPlatform     = "no_compatible_worker"
	ReasonWorkerFailed   = "worker_failed_fallback"
	ReasonCloudUnknown   = "cloud_metrics_unavailable"
	ReasonThreadAssigned = "thread_assigned"
	// ReasonReserved: a worker busy only on CPU/load took the one reserved
	// run (the main batch lane, FEN-829).
	ReasonReserved       = "reserved_lane"
	ReasonThreadNoWorker = "thread_no_worker"
)

// Worker is one computer that can take work, as last sampled.
type Worker struct {
	ID      string           `json:"id,omitempty"`
	Alias   string           `json:"alias"`
	Name    string           `json:"name,omitempty"`
	OS      string           `json:"os,omitempty"`
	Primary bool             `json:"primary,omitempty"`
	ThisMac bool             `json:"this_mac,omitempty"`
	Metrics *tailnet.Metrics `json:"metrics,omitempty"`
	// Online: Tailscale sees the computer online. One that is online but
	// does not answer the load sample in time is busy, not offline.
	Online bool `json:"online,omitempty"`
	// State: ready, busy, offline (could not be reached or measured).
	State string `json:"state"`
	// Active counts builds and tests this cloud computer runs there now.
	Active int `json:"active,omitempty"`
	// Score orders ready workers; higher has more room.
	Score float64 `json:"score,omitempty"`
}

// Need is what a piece of work asks of its computer.
type Need struct {
	Platform string
	// Prefer is the worker the thread was given at dispatch: it wins a
	// near tie, so its checkout and build caches stay warm.
	Prefer string
}

// Plan is a placement decision: where to run, why, and the workers to try
// in order when the destination is a worker.
type Plan struct {
	Destination string
	Reason      string
	Order       []Worker
}

const gib = uint64(1) << 30

// minDiskFree keeps a build off a worker whose disk is nearly full.
const minDiskFree = 10 * gib

func valid(m *tailnet.Metrics) bool {
	return m != nil && m.CPUCount > 0 && m.MemTotal > 0 && m.MemUsed <= m.MemTotal &&
		m.CPUPercent >= 0 && !math.IsNaN(m.CPUPercent) && !math.IsInf(m.CPUPercent, 0) &&
		m.Load1 >= 0 && !math.IsNaN(m.Load1) && !math.IsInf(m.Load1, 0)
}

func available(m *tailnet.Metrics) uint64 { return m.MemTotal - m.MemUsed }

// headroom is the memory one heavy build may need on a machine: FEN-754's
// 4 GiB build budget, or a quarter of its memory on a larger machine.
func headroom(m *tailnet.Metrics) uint64 {
	if quarter := m.MemTotal / 4; quarter > 4*gib {
		return quarter
	}
	return 4 * gib
}

// CloudBusy reports a cloud computer that should not take another heavy
// build: too little memory left, or its CPUs already saturated (FEN-763's
// thresholds). Unknown metrics count as busy.
func CloudBusy(m *tailnet.Metrics) bool {
	if !valid(m) {
		return true
	}
	return available(m) < headroom(m) || m.CPUPercent >= 85 || m.Load1 >= float64(m.CPUCount)
}

// Slots is how many builds this cloud computer sends to one worker at once:
// one per six cores and 16 GiB, at least one.
func Slots(m *tailnet.Metrics) int {
	if !valid(m) {
		return 1
	}
	n := m.CPUCount / 6
	if byMemory := int(m.MemTotal / (16 * gib)); byMemory < n {
		n = byMemory
	}
	if n < 1 {
		return 1
	}
	return n
}

// HasRoom reports a worker that can take one more build: memory headroom,
// CPU and load below 70% and 80%, disk not nearly full, and a free slot.
// A worker is held to a stricter bar than the cloud computer because
// someone may be using it.
func HasRoom(w Worker) bool {
	m := w.Metrics
	if !valid(m) || m.DevInstallPending || w.Active >= Slots(m) {
		return false
	}
	if m.DiskTotal > 0 && m.DiskTotal >= m.DiskUsed && m.DiskTotal-m.DiskUsed < minDiskFree {
		return false
	}
	return available(m) >= headroom(m) && m.CPUPercent < 70 && m.Load1 < float64(m.CPUCount)*0.8
}

// ReservedRoom reports a worker that can take the one reserved run even
// though it is busy: memory headroom and disk as for HasRoom, but CPU, load
// and this computer's own active count are not checked (FEN-829). Callers
// must bound reserved runs to one per worker.
func ReservedRoom(w Worker) bool {
	m := w.Metrics
	if !valid(m) || m.DevInstallPending {
		return false
	}
	if m.DiskTotal > 0 && m.DiskTotal >= m.DiskUsed && m.DiskTotal-m.DiskUsed < minDiskFree {
		return false
	}
	return available(m) >= headroom(m)
}

// score is a ready worker's room: the smaller of its spare cores (in pairs)
// and spare build budgets, less what it already runs for us.
func score(w Worker) float64 {
	m := w.Metrics
	cores := (float64(m.CPUCount)*0.8 - m.Load1) / 2
	memory := float64(available(m)) / float64(headroom(m))
	s := math.Min(cores, memory) - float64(w.Active)
	if w.Primary {
		s += 0.25
	}
	return s
}

// OSOf names a sampled computer's operating system as a platform.
func OSOf(m *tailnet.Metrics) string {
	if m == nil {
		return ""
	}
	name := strings.ToLower(m.OSName)
	switch {
	case strings.Contains(name, "mac"):
		return PlatformMacOS
	case strings.Contains(name, "windows"):
		return "windows"
	case name != "":
		return PlatformLinux
	}
	return ""
}

func compatible(platform, os string) bool {
	switch platform {
	case "", PlatformAny:
		return os == PlatformLinux || os == PlatformMacOS
	default:
		return platform == os
	}
}

// Rank fills in each worker's state and score and orders them: workers
// with room first (most room first; the preferred worker wins within one
// point), then busy, then offline.
func Rank(workers []Worker, prefer string) []Worker {
	out := make([]Worker, len(workers))
	copy(out, workers)
	for i := range out {
		w := &out[i]
		switch {
		case !valid(w.Metrics) && w.Online:
			w.State, w.Score = "busy", -float64(w.Active)-1
		case !valid(w.Metrics):
			w.State, w.Score = "offline", 0
		case HasRoom(*w):
			w.State, w.Score = "ready", score(*w)
			if prefer != "" && w.Alias == prefer {
				w.Score++
			}
		default:
			w.State = "busy"
			w.Score = -w.Metrics.Load1/float64(w.Metrics.CPUCount) - float64(w.Active)
		}
	}
	order := map[string]int{"ready": 0, "busy": 1, "offline": 2}
	sort.SliceStable(out, func(i, j int) bool {
		if order[out[i].State] != order[out[j].State] {
			return order[out[i].State] < order[out[j].State]
		}
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Alias < out[j].Alias
	})
	return out
}

// Decide places one heavy command. The cloud computer runs it while it has
// room. Otherwise the compatible workers with room are tried in order; when
// they are all busy the command waits; with none online it falls back to
// the cloud computer, whose build group still caps it (FEN-754). A command
// that needs a platform the cloud computer lacks goes to a compatible
// worker whatever the cloud's load.
func Decide(cloud *tailnet.Metrics, cloudOS string, workers []Worker, need Need) Plan {
	platform := need.Platform
	if platform == "" {
		platform = cloudOS
	}
	cloudCan := platform == PlatformAny || platform == cloudOS
	if cloudCan && valid(cloud) && !CloudBusy(cloud) {
		return Plan{Destination: Cloud, Reason: ReasonCloudHasRoom}
	}
	var fit []Worker
	for _, w := range workers {
		os := w.OS
		if os == "" {
			os = OSOf(w.Metrics)
		}
		if compatible(platform, os) {
			w.OS = os
			fit = append(fit, w)
		}
	}
	ranked := Rank(fit, need.Prefer)
	var ready []Worker
	online := 0
	for _, w := range ranked {
		if w.State == "ready" {
			ready = append(ready, w)
		}
		if w.State != "offline" {
			online++
		}
	}
	reason := ReasonCloudBusy
	if !cloudCan {
		reason = ReasonPlatform
	} else if !valid(cloud) {
		reason = ReasonCloudUnknown
	}
	switch {
	case len(ready) > 0:
		return Plan{Destination: ready[0].Alias, Reason: reason, Order: ready}
	case online > 0:
		return Plan{Destination: Deferred, Reason: ReasonWorkersBusy, Order: ranked}
	case cloudCan:
		return Plan{Destination: Cloud, Reason: ReasonNoWorker, Order: ranked}
	}
	return Plan{Destination: Unavailable, Reason: ReasonNoPlatform, Order: ranked}
}

// AssignThread picks the worker a new thread's heavy steps prefer: the
// online worker with the most room, counting what it already runs, else
// the least busy online one. It returns "" when no worker is online.
func AssignThread(workers []Worker) Worker {
	ranked := Rank(workers, "")
	if len(ranked) == 0 || ranked[0].State == "offline" {
		return Worker{}
	}
	return ranked[0]
}
