package placement

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fennec/internal/tailnet"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Root is where placement keeps its state on the cloud computer.
func Root(home string) string { return filepath.Join(home, ".local", "state", "fennec", "placement") }

// LedgerPath is the decision record: one JSON line per decision.
func LedgerPath(home string) string { return filepath.Join(Root(home), "decisions.jsonl") }

// Sampler reads one computer's load; alias "" is this computer.
type Sampler func(ctx context.Context, home, alias string) (*tailnet.Metrics, error)

// Survey samples the cloud computer and every worker in parallel: the
// computers the user added, and the Mac with Fennec device id macDevice
// only when the user turned that on (tailnet.ThisMacWork). A worker that
// cannot be reached or measured has no metrics (state offline). Active
// counts come from the leases of builds running now.
func Survey(ctx context.Context, home, macDevice string, sample Sampler) (*tailnet.Metrics, []Worker) {
	if sample == nil {
		sample = tailnet.WorkloadMetrics
	}
	var workers []Worker
	for _, c := range tailnet.Workers(home) {
		if c.Alias == "" {
			continue
		}
		workers = append(workers, Worker{ID: c.ID, Alias: c.Alias, Name: c.Name, Primary: c.Primary})
	}
	if macDevice != "" && tailnet.ThisMacWork(home) {
		if alias := tailnet.ThisMacAlias(home, macDevice); alias != "" {
			workers = append(workers, Worker{ID: tailnet.ThisMac, Alias: alias, OS: PlatformMacOS, ThisMac: true})
		}
	}
	active := ActiveByAlias(home)
	if len(workers) > 0 && tailnet.Installed(home) {
		devices := map[string]tailnet.Device{}
		for _, d := range tailnet.ReadStatus(ctx, home, false).Devices {
			devices[d.ID] = d
		}
		for i := range workers {
			d := devices[workers[i].ID]
			workers[i].Online = d.Online
			if workers[i].OS == "" {
				// Known even when the load sample fails.
				workers[i].OS = OSOf(&tailnet.Metrics{OSName: d.OS})
			}
		}
	}
	var cloud *tailnet.Metrics
	var wait sync.WaitGroup
	wait.Add(1 + len(workers))
	go func() {
		defer wait.Done()
		cloud, _ = sample(ctx, home, "")
	}()
	for i := range workers {
		go func(w *Worker) {
			defer wait.Done()
			if m, err := sample(ctx, home, w.Alias); err == nil {
				w.Metrics = m
				if w.OS == "" {
					w.OS = OSOf(m)
				}
				if w.Name == "" {
					w.Name = m.Name
				}
			}
			w.Active = len(active[w.Alias])
		}(&workers[i])
	}
	wait.Wait()
	return cloud, workers
}

// Lease marks one build running on a worker. Its file is locked while the
// build runs; the kernel drops the lock when the process ends, so a crashed
// build never holds a slot.
type Lease struct {
	Alias   string    `json:"alias"`
	Session string    `json:"session,omitempty"`
	Ref     string    `json:"ref,omitempty"`
	Started time.Time `json:"started"`
}

func leaseDir(home string) string { return filepath.Join(Root(home), "active") }

// Acquire records a running build on alias until release is called.
func Acquire(home string, lease Lease) (func(), error) {
	dir := leaseDir(home)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	// It is locked and written under a name Active skips, then renamed, so
	// Active never takes a lease being made for a finished one.
	id := randomID()
	pending, path := filepath.Join(dir, id+".new"), filepath.Join(dir, id+".json")
	file, err := os.OpenFile(pending, os.O_CREATE|os.O_EXCL|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if lease.Started.IsZero() {
		lease.Started = time.Now()
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err == nil {
		if err = json.NewEncoder(file).Encode(lease); err == nil {
			err = os.Rename(pending, path)
		}
	}
	if err != nil {
		file.Close()
		os.Remove(pending)
		return nil, err
	}
	return func() {
		os.Remove(path)
		file.Close()
	}, nil
}

// Active lists the leases held now and removes the ones whose process ended.
func Active(home string) []Lease {
	entries, _ := os.ReadDir(leaseDir(home))
	var out []Lease
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(leaseDir(home), entry.Name())
		file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			continue
		}
		if syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) == nil {
			// Nobody holds it: its build ended without releasing.
			file.Close()
			os.Remove(path)
			continue
		}
		var lease Lease
		if json.NewDecoder(file).Decode(&lease) == nil && lease.Alias != "" {
			out = append(out, lease)
		}
		file.Close()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.Before(out[j].Started) })
	return out
}

// ActiveByAlias groups Active by worker.
func ActiveByAlias(home string) map[string][]Lease {
	out := map[string][]Lease{}
	for _, lease := range Active(home) {
		out[lease.Alias] = append(out[lease.Alias], lease)
	}
	return out
}

// InUse annotates a tailnet status with the requests whose builds run on
// each worker now, for the Computers page (FEN-771).
func InUse(home string, status *tailnet.Status) {
	active := ActiveByAlias(home)
	for i := range status.Devices {
		c := status.Devices[i].Computer
		if c == nil || c.Alias == "" {
			continue
		}
		seen := map[string]bool{}
		for _, lease := range active[c.Alias] {
			if lease.Ref != "" && !seen[lease.Ref] {
				seen[lease.Ref] = true
				c.InUse = append(c.InUse, lease.Ref)
			}
		}
	}
}

// Assignment is what dispatch decided for one session (one run of a
// thread): which request it works on and the worker its heavy steps prefer.
type Assignment struct {
	Session string    `json:"session"`
	Ref     string    `json:"ref,omitempty"`
	Worker  string    `json:"worker,omitempty"`
	Name    string    `json:"name,omitempty"`
	At      time.Time `json:"at"`
}

var sessionName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func assignmentPath(home, session string) (string, error) {
	if !sessionName.MatchString(session) {
		return "", errors.New("invalid session")
	}
	return filepath.Join(Root(home), "sessions", session+".json"), nil
}

// SaveAssignment records a session's assignment.
func SaveAssignment(home string, a Assignment) error {
	path, err := assignmentPath(home, a.Session)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	tmp := path + "." + randomID()
	if err = os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadAssignment reads a session's assignment; the zero value when none.
func LoadAssignment(home, session string) Assignment {
	var a Assignment
	path, err := assignmentPath(home, session)
	if err != nil {
		return a
	}
	data, err := os.ReadFile(path)
	if err == nil {
		json.Unmarshal(data, &a)
	}
	return a
}

// assignmentAge is how long a session's assignment is kept.
const assignmentAge = 14 * 24 * time.Hour

// Prune removes assignments of sessions older than assignmentAge.
func Prune(home string, now time.Time) {
	dir := filepath.Join(Root(home), "sessions")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) > assignmentAge {
			os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

// recentAssignments counts the threads given to each worker within window,
// so dispatch spreads new threads.
func recentAssignments(home string, window time.Duration, now time.Time) map[string]int {
	out := map[string]int{}
	entries, _ := os.ReadDir(filepath.Join(Root(home), "sessions"))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || now.Sub(info.ModTime()) > window || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		a := LoadAssignment(home, strings.TrimSuffix(entry.Name(), ".json"))
		if a.Worker != "" {
			out[a.Worker]++
		}
	}
	return out
}

func randomID() string {
	var b [12]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
