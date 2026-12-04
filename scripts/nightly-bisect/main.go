// nightly-bisect finds the commit behind each nightly test failure and sends
// the failure back to that commit's thread (FEN-817). See
// docs/nightly-bisect.md.
//
//	nightly-bisect run                     handle the newest failed nightly run of each workflow (timer)
//	nightly-bisect once -run ID [-good SHA] handle one run, even a handled or non-nightly one
//	nightly-bisect status [-days 7]         one JSON line: located rate and failure-to-thread time
//	nightly-bisect check                    GitHub, the board and build-exec are reachable
//
// Every handled run appends one JSON line to history.jsonl and prints it.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed checks.json
var checksJSON []byte

type config struct {
	repo, ghRepo, project, key, threads, home, state, terminal, author string
	include, exclude, only                                             *regexp.Regexp
	parallel                                                           int
	wait, probeTimeout, deadline, maxAge                               time.Duration
	origin                                                             int
	dryRun                                                             bool
	checks                                                             map[string]Check
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: nightly-bisect run|once|status [flags]")
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	c := config{}
	fs.StringVar(&c.repo, "repo", filepath.Join(home, "repos/runta-dev/fennec"), "cloud checkout (fetched, probe worktrees share its objects)")
	fs.StringVar(&c.ghRepo, "github", "runta-dev/fennec", "GitHub repository")
	fs.StringVar(&c.project, "project", "fennec-c98514", "project")
	fs.StringVar(&c.key, "key", "FEN", "thread key")
	fs.StringVar(&c.threads, "threads", "", "thread mirror (default: the board's, refreshed)")
	fs.StringVar(&c.home, "home", home, "home of the board (the cloud computer's)")
	fs.StringVar(&c.state, "state", filepath.Join(home, ".fen/nightly-bisect"), "state, history and probe logs")
	fs.StringVar(&c.terminal, "terminal", filepath.Join(home, ".local/fennec/bin/fennec-terminal"), "fennec-terminal")
	fs.StringVar(&c.author, "author", "nightly-bisect", "name on the messages it sends back")
	include := fs.String("workflows", `(?i)nightly`, "workflows to watch (regexp on the workflow name)")
	exclude := fs.String("exclude", `^macOS nightly$`, "workflows not to watch (the release result report has no tests to rerun)")
	fs.IntVar(&c.parallel, "parallel", 2, "probes at once per platform")
	fs.DurationVar(&c.wait, "wait", 20*time.Minute, "build-exec --wait")
	fs.DurationVar(&c.probeTimeout, "probe-timeout", 20*time.Minute, "one probe's limit")
	fs.DurationVar(&c.deadline, "deadline", 50*time.Minute, "one run's limit, from when it is picked up")
	fs.DurationVar(&c.maxAge, "max-age", 36*time.Hour, "ignore failed runs older than this")
	fs.IntVar(&c.origin, "origin", 817, "thread whose author new threads are filed as")
	fs.BoolVar(&c.dryRun, "dry-run", false, "print what would be sent, change nothing")
	runID := fs.Int64("run", 0, "once: the run to handle")
	good := fs.String("good", "", "once: the good commit (default: the workflow's last green run)")
	days := fs.Int("days", 7, "status: window")
	only := fs.String("only", "", "bisect only failures whose signature matches this regexp (manual checks)")
	fs.Parse(args)
	c.include, c.exclude = regexp.MustCompile(*include), nil
	if *exclude != "" {
		c.exclude = regexp.MustCompile(*exclude)
	}
	if *only != "" {
		c.only = regexp.MustCompile(*only)
	}
	if err := json.Unmarshal(checksJSON, &c.checks); err != nil {
		fail(err)
	}
	var err error
	switch cmd {
	case "run":
		err = runAll(c)
	case "once":
		if *runID == 0 {
			fail(errors.New("once needs -run"))
		}
		err = runOnce(c, *runID, *good)
	case "status":
		err = status(c, *days)
	case "check":
		err = check(c)
	default:
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "nightly-bisect:", err)
	os.Exit(1)
}

// lock keeps timer passes from overlapping.
func lock(dir string) (func(), error) {
	os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another pass is running")
	}
	return func() { f.Close() }, nil
}

func runAll(c config) error {
	unlock, err := lock(c.state)
	if err != nil {
		fmt.Fprintln(os.Stderr, "nightly-bisect:", err)
		return nil
	}
	defer unlock()
	ctx := context.Background()
	gh := GitHub{Repo: c.ghRepo, Branch: "main"}
	runs, err := gh.NightlyRuns(ctx, c.include, c.exclude)
	if err != nil {
		return err
	}
	statePath := filepath.Join(c.state, "state.json")
	st, err := LoadState(statePath)
	if err != nil {
		return err
	}
	newest := map[string]bool{}
	for _, r := range runs { // newest first: only the newest run of each workflow
		if newest[r.Workflow] {
			continue
		}
		newest[r.Workflow] = true
		id := strconv.FormatInt(r.ID, 10)
		if !r.Failed() || time.Since(r.Updated) > c.maxAge {
			continue
		}
		rs := st.Runs[id]
		if rs == nil {
			rs = &RunState{}
			st.Runs[id] = rs
		}
		if rs.Done {
			continue
		}
		if rs.Attempts >= 2 { // it died twice mid-way: report what is known and stop
			rs.Done = true
			st.Save(statePath)
			continue
		}
		rs.Attempts++
		rs.At = time.Now()
		if !c.dryRun {
			if err := st.Save(statePath); err != nil {
				return err
			}
		}
		if err := handle(ctx, c, st, gh, r, ""); err != nil {
			fmt.Fprintf(os.Stderr, "nightly-bisect: run %d: %v\n", r.ID, err)
			continue
		}
		rs.Done = true
		if !c.dryRun {
			if err := st.Save(statePath); err != nil {
				return err
			}
		}
	}
	return nil
}

func runOnce(c config, id int64, good string) error {
	unlock, err := lock(c.state)
	if err != nil {
		return err
	}
	defer unlock()
	ctx := context.Background()
	gh := GitHub{Repo: c.ghRepo, Branch: "main"}
	out, err := gh.gh(ctx, "run", "view", strconv.FormatInt(id, 10), "-R", c.ghRepo, "--json", runFields)
	if err != nil {
		return err
	}
	var r Run
	if err := json.Unmarshal(out, &r); err != nil {
		return err
	}
	statePath := filepath.Join(c.state, "state.json")
	st, err := LoadState(statePath)
	if err != nil {
		return err
	}
	if err := handle(ctx, c, st, gh, r, good); err != nil {
		return err
	}
	if c.dryRun {
		return nil
	}
	return st.Save(statePath)
}

// UnitReport is one failure's line in the run record.
type UnitReport struct {
	Sig       string  `json:"sig"`
	Status    string  `json:"status"` // located | flaky | unlocated
	Reason    string  `json:"reason,omitempty"`
	FirstBad  string  `json:"first_bad,omitempty"`
	Thread    int     `json:"thread,omitempty"`
	NewThread bool    `json:"new_thread,omitempty"`
	Sent      bool    `json:"sent"` // false: that thread already had this finding
	Probes    int     `json:"probes"`
	Seconds   float64 `json:"bisect_s"`
	RoutedAt  string  `json:"routed_at,omitempty"`
	Wide      bool    `json:"wide,omitempty"` // the whole job was bisected
}

// Record is the one JSON line per handled nightly failure.
type Record struct {
	Kind        string       `json:"kind"`
	At          string       `json:"at"`
	Run         int64        `json:"run"`
	Workflow    string       `json:"workflow"`
	URL         string       `json:"url"`
	Good        string       `json:"good,omitempty"`
	Bad         string       `json:"bad"`
	Commits     int          `json:"commits"`
	Failures    int          `json:"failures"`
	Located     int          `json:"located"`
	Flaky       int          `json:"flaky"`
	Unlocated   int          `json:"unlocated"`
	AutoRate    float64      `json:"auto_rate"` // (located + flaky) / failures
	FailedAt    string       `json:"failed_at"`
	FailToRoute float64      `json:"fail_to_route_s"` // nightly finished → last thread told
	OK          bool         `json:"ok"`              // every failure handled within an hour
	DryRun      bool         `json:"dry_run,omitempty"`
	Units       []UnitReport `json:"units"`
}

func handle(ctx context.Context, c config, st *State, gh GitHub, r Run, good string) error {
	if out, err := exec.Command("git", "-C", c.repo, "fetch", "-q", "origin", "main").CombinedOutput(); err != nil {
		return fmt.Errorf("git fetch: %v: %s", err, out)
	}
	jobs, err := gh.FailedJobs(ctx, r.ID)
	if err != nil {
		return err
	}
	units := ParseUnits(gh.FailedLog(ctx, r.ID), jobs, c.checks)
	if c.only != nil {
		units = slices.DeleteFunc(units, func(u Unit) bool { return !c.only.MatchString(u.Sig()) })
	}
	if len(units) == 0 {
		return nil
	}
	reason := ""
	if good == "" {
		green, ok, err := gh.LastGreen(ctx, r)
		if err != nil {
			return err
		}
		if ok {
			good = green.SHA
		} else {
			reason = reasonNoGreen
		}
	}
	var commits []string
	if good != "" {
		if exec.Command("git", "-C", c.repo, "merge-base", "--is-ancestor", good, r.SHA).Run() != nil {
			reason = reasonNotAnc
		} else {
			out, err := exec.Command("git", "-C", c.repo, "rev-list", "--first-parent", "--reverse", good+".."+r.SHA).Output()
			if err != nil {
				return err
			}
			commits = strings.Fields(string(out))
		}
	}
	runner := &Runner{Repo: c.repo, Trees: c.repo + "-nightly-bisect", Logs: filepath.Join(c.state, "logs"), Terminal: c.terminal,
		Wait: c.wait, Timeout: c.probeTimeout, Slots: map[string]chan struct{}{}, Parallel: c.parallel}
	ctx, cancel := context.WithTimeout(ctx, c.deadline)
	defer cancel()

	findings := make([]finding, len(units))
	var wg sync.WaitGroup
	for i, u := range units {
		findings[i] = finding{Run: r, Good: good, Commits: len(commits), Unit: u, Command: u.Repro, Reason: reason}
		if reason == reasonNoGreen || u.Env() {
			// Nothing to bisect from, or the runner broke, not the code:
			// the run gets one environment thread (route).
			findings[i].Env = true
			if reason == "" {
				findings[i].Reason = reasonEnv
			}
			continue
		}
		if reason != "" || len(commits) == 0 {
			if reason == "" {
				findings[i].Reason = reasonNotAnc
			}
			continue
		}
		if u.Repro == "" {
			findings[i].Reason = reasonNoCommand
			continue
		}
		wg.Add(1)
		go func(f *finding) {
			defer wg.Done()
			f.LogDir = filepath.Join(runner.Logs, strconv.FormatInt(r.ID, 10), slug(f.Unit.Sig()))
			f.Res = Bisect(ctx, good, commits, c.parallel, runner.Prober(f.Unit, f.Command, f.LogDir))
			if f.Res.Status == NotReproduced && f.Unit.Wide != "" && ctx.Err() == nil {
				narrow := f.Res
				f.Command = f.Unit.Wide
				f.LogDir += "-wide"
				f.Res = Bisect(ctx, good, commits, c.parallel, runner.Prober(f.Unit, f.Command, f.LogDir))
				f.Res.Probes = append(narrow.Probes, f.Res.Probes...)
				f.Res.Seconds += narrow.Seconds
			}
			switch f.Res.Status {
			case Located:
				f.Subject, _ = CommitMessage(c.repo, f.Res.FirstBad)
			case Infra:
				f.Reason = reasonInfra
			case TimedOut:
				f.Reason = reasonTimeout
			}
		}(&findings[i])
	}
	wg.Wait()
	return route(c, st, r, findings)
}

// route sends each finding where it belongs and writes the run's record.
func route(c config, st *State, r Run, findings []finding) error {
	board := Board{Home: c.home, Project: c.project, Author: c.author, DryRun: c.dryRun}
	if c.threads == "" {
		c.threads = board.Mirror()
	}
	defer waitLaunches()
	rec := Record{Kind: "nightly_bisect", Run: r.ID, Workflow: r.Workflow, URL: r.URL, Bad: r.SHA, FailedAt: r.Updated.Format(time.RFC3339), DryRun: c.dryRun}
	var flaky, env []finding
	var errs []error
	runID := strconv.FormatInt(r.ID, 10)
	// The one thread for this run's failures that do not go to a commit's
	// thread: one this tool filed, else one that already links the run (the
	// CI failure monitor's), so the same run never gets a second thread.
	runThread := st.RunThreads[runID]
	if runThread == 0 {
		runThread = ThreadOfRun(c.threads, c.key, r.ID, c.origin)
	}
	toRun := func(title, body string) (int, bool, error) {
		if runThread != 0 {
			return runThread, false, board.SendBack(runThread, runAgainBody(r)+body)
		}
		n, err := board.File(c.origin, title, body)
		if err == nil && !c.dryRun {
			runThread = n
			st.RunThreads[runID] = n
		}
		return n, true, err
	}
	for _, f := range findings {
		if f.Env {
			env = append(env, f)
			continue
		}
		rec.Good, rec.Commits = f.Good, f.Commits
		u := UnitReport{Sig: f.Unit.Sig(), Probes: len(f.Res.Probes), Seconds: math.Round(f.Res.Seconds), Reason: f.Reason, Wide: f.Command != f.Unit.Repro}
		switch f.Res.Status {
		case Located:
			u.Status, u.FirstBad = "located", f.Res.FirstBad
			_, message := CommitMessage(c.repo, f.Res.FirstBad)
			thread := ThreadOfMessage(message, c.key)
			if thread == 0 {
				thread = ThreadOfMirror(c.threads, f.Res.FirstBad, c.key, c.author, CommitTime(c.repo, f.Res.FirstBad), c.origin)
			}
			key := f.Unit.Sig() + "@" + f.Res.FirstBad
			switch {
			case !st.Sent[key].IsZero():
				u.Thread = st.Threads[f.Unit.TestSigs()[0]]
			case thread != 0:
				u.Thread = thread
				if err := board.SendBack(thread, sendBackBody(f, thread, c.key)); err != nil {
					errs = append(errs, err)
					break
				}
				u.Sent = true
			default:
				n, isNew, err := fileOrHand(board, st, c, f, toRun)
				if err != nil {
					errs = append(errs, err)
					break
				}
				u.Thread, u.NewThread, u.Sent = n, isNew, true
			}
			if u.Sent {
				st.Sent[key] = time.Now()
				for _, s := range f.Unit.TestSigs() {
					st.Threads[s] = u.Thread
				}
			}
		case Flaky, NotReproduced:
			u.Status = "flaky"
			if f.Res.Status == NotReproduced {
				u.Reason = "bad commit passed twice on rerun"
			}
			fl := st.Flaky[f.Unit.Sig()]
			if fl == nil {
				fl = &FlakyState{First: time.Now()}
				st.Flaky[f.Unit.Sig()] = fl
			}
			id := strconv.FormatInt(r.ID, 10)
			if !slices.Contains(fl.Runs, id) {
				fl.Count++
				fl.Runs = append(fl.Runs, id)
			}
			fl.Last = time.Now()
			if !fl.Told {
				flaky = append(flaky, f)
			}
		default:
			u.Status = "unlocated"
			n, isNew, err := fileOrHand(board, st, c, f, toRun)
			if err != nil {
				errs = append(errs, err)
				break
			}
			u.Thread, u.NewThread, u.Sent = n, isNew, true
			for _, s := range f.Unit.TestSigs() {
				st.Threads[s] = n
			}
		}
		if u.Sent {
			u.RoutedAt = time.Now().UTC().Format(time.RFC3339)
		}
		rec.Units = append(rec.Units, u)
	}
	if len(env) > 0 {
		noGreen := env[0].Reason == reasonNoGreen
		n, isNew, err := toRun(envTitle(r), envBody(r, env, noGreen, c.key))
		at := time.Now().UTC().Format(time.RFC3339)
		for _, f := range env {
			u := UnitReport{Sig: f.Unit.Sig(), Status: "unlocated", Reason: f.Reason}
			if err == nil {
				u.Thread, u.NewThread, u.Sent, u.RoutedAt = n, isNew, true, at
				isNew = false // one thread, counted once
			}
			rec.Units = append(rec.Units, u)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	if len(flaky) > 0 {
		counts := map[string]int{}
		for _, f := range flaky {
			counts[f.Unit.Sig()] = st.Flaky[f.Unit.Sig()].Count
		}
		body := flakyBody(flaky, counts, c.key)
		var err error
		if st.FlakyThread != 0 {
			err = board.SendBack(st.FlakyThread, body)
		} else {
			var n int
			n, err = board.File(c.origin, flakyTitle, body)
			if !c.dryRun {
				st.FlakyThread = n
			}
		}
		if err != nil {
			errs = append(errs, err)
		} else {
			for _, f := range flaky {
				st.Flaky[f.Unit.Sig()].Told = true
			}
			for i := range rec.Units {
				if rec.Units[i].Status == "flaky" {
					rec.Units[i].Thread, rec.Units[i].Sent = st.FlakyThread, true
					rec.Units[i].RoutedAt = time.Now().UTC().Format(time.RFC3339)
				}
			}
		}
	}
	finish(&rec, r)
	line, _ := json.Marshal(rec)
	fmt.Println(string(line))
	if !c.dryRun {
		os.MkdirAll(c.state, 0o755)
		if f, err := os.OpenFile(filepath.Join(c.state, "history.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
			f.Write(append(line, '\n'))
			f.Close()
		}
	}
	return errors.Join(errs...)
}

// fileOrHand gives a failure to the thread that already owns it (one
// thread per failure), or files one.
func fileOrHand(board Board, st *State, c config, f finding, toRun func(title, body string) (int, bool, error)) (int, bool, error) {
	for _, s := range f.Unit.TestSigs() {
		if n := st.Threads[s]; n != 0 {
			return n, false, board.SendBack(n, againBody(f, c.key))
		}
	}
	return toRun(fileTitle(f), fileBody(f, c.key))
}

func finish(rec *Record, r Run) {
	rec.At = time.Now().UTC().Format(time.RFC3339)
	rec.Failures = len(rec.Units)
	last := time.Time{}
	for _, u := range rec.Units {
		switch u.Status {
		case "located":
			rec.Located++
		case "flaky":
			rec.Flaky++
		default:
			rec.Unlocated++
		}
		if t, err := time.Parse(time.RFC3339, u.RoutedAt); err == nil && t.After(last) {
			last = t
		}
	}
	if rec.Failures > 0 {
		rec.AutoRate = math.Round(float64(rec.Located+rec.Flaky)/float64(rec.Failures)*1000) / 1000
	}
	if last.IsZero() {
		last = time.Now()
	}
	rec.FailToRoute = math.Round(last.Sub(r.Updated).Seconds())
	rec.OK = rec.Unlocated == 0 && rec.FailToRoute <= 3600
}

// status prints one JSON line over the last days for a monitor: KR4's
// located rate (target 1.0) and failure-to-thread time (target ≤ 3600 s).
func status(c config, days int) error {
	data, err := os.ReadFile(filepath.Join(c.state, "history.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	since := time.Now().AddDate(0, 0, -days)
	var runs, failures, handled, located, flaky int
	var times []float64
	for _, line := range strings.Split(string(data), "\n") {
		var rec Record
		if json.Unmarshal([]byte(line), &rec) != nil || rec.DryRun {
			continue
		}
		if at, err := time.Parse(time.RFC3339, rec.At); err != nil || at.Before(since) {
			continue
		}
		runs++
		failures += rec.Failures
		located += rec.Located
		flaky += rec.Flaky
		handled += rec.Located + rec.Flaky
		times = append(times, rec.FailToRoute)
	}
	out := map[string]any{"kind": "nightly_bisect_status", "at": time.Now().UTC().Format(time.RFC3339), "days": days,
		"failed_runs": runs, "failures": failures, "located": located, "flaky": flaky, "unlocated": failures - handled}
	if failures > 0 {
		out["auto_rate"] = math.Round(float64(handled)/float64(failures)*1000) / 1000
	}
	if len(times) > 0 {
		slices.Sort(times)
		out["fail_to_route_p95_s"] = times[int(math.Ceil(0.95*float64(len(times))))-1]
		out["fail_to_route_max_s"] = times[len(times)-1]
	}
	line, _ := json.Marshal(out)
	fmt.Println(string(line))
	return nil
}

var slugRe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func slug(s string) string {
	s = strings.Trim(slugRe.ReplaceAllString(s, "-"), "-")
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

// check confirms what a pass needs: GitHub runs, the project.s board through
// the control socket, fennec-terminal and the thread mirror.
func check(c config) error {
	ctx := context.Background()
	runs, err := GitHub{Repo: c.ghRepo, Branch: "main"}.NightlyRuns(ctx, c.include, c.exclude)
	if err != nil {
		return fmt.Errorf("github: %w", err)
	}
	b := Board{Home: c.home, Project: c.project}
	r, err := b.Request(c.origin)
	if err != nil {
		return fmt.Errorf("board: %w", err)
	}
	if c.threads == "" {
		c.threads = b.Mirror()
	}
	if _, err := os.Stat(c.terminal); err != nil {
		return err
	}
	files, _ := filepath.Glob(filepath.Join(c.threads, c.key+"-*.md"))
	workflows := map[string]bool{}
	for _, run := range runs {
		workflows[run.Workflow] = true
	}
	fmt.Printf("ok: %d nightly runs on main %v; board %s-%d by %s; %d threads mirrored\n", len(runs), sortedKeys(workflows), c.key, r.Number, r.Author, len(files))
	return nil
}
