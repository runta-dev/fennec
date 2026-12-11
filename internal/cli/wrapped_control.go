package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"fennec/internal/control"
	"fennec/internal/wrapped"
	"fennec/internal/wrapped/render"
)

// wrappedRunner is the panel's way into Your Year with Agents. wrapped.open starts
// the run in the background (SafetyCap) and returns at once so the panel can
// poll wrapped.status for stage heartbeats; wrapped.ask asks with the kept
// report and re-renders the page in place.
type wrappedRunner struct {
	mu     sync.Mutex
	io     wrappedIO
	report *wrapped.Report
	flags  wrappedFlags

	jobMu   sync.Mutex
	job     *wrappedJob
	logPath string
	// lastPage and lastAt are the last page a run or an ask wrote and opened,
	// and when. reopen opens it again without a new run. loadRecord and
	// saveRecord (set by registerWrappedControl) keep them in the desktop
	// settings so they survive a restart; without them they live here.
	// reopening is the open in flight.
	lastPage   string
	lastAt     string
	loadRecord func() (path, at string)
	saveRecord func(path, at string)
	reopening  *wrappedReopen
	now        func() time.Time
	// newRun builds the agent lookup of one run: its login-shell probe is shared
	// by that run's detection, ask environment and launch log, and by nothing
	// else. Nil keeps r.io's own lookup (tests).
	newRun func() *wrappedPathResolver
	// runIO is r.io as the last finished run used it; wrapped.ask reuses it.
	runIO *wrappedIO
}

type wrappedJob struct {
	State      string `json:"state"` // running | done | error
	Stage      string `json:"stage"`
	StageLabel string `json:"stage_label"`
	AskIndex   int    `json:"ask_index,omitempty"`
	AskTotal   int    `json:"ask_total,omitempty"`
	AskAgents  bool   `json:"ask_agents"`
	AgentName  string `json:"agent_name,omitempty"`
	Agents     int    `json:"agents,omitempty"`
	StartedAt  time.Time
	BeatAt     time.Time
	FinishedAt time.Time
	Code       string         `json:"code,omitempty"`
	Message    string         `json:"message,omitempty"`
	Result     *wrappedResult `json:"result,omitempty"`
	LogPath    string         `json:"log_path"`

	collectMs, askMs, renderMs, openMs int64

	// paths is what the run found for the agent CLIs; it goes to the launch log.
	paths *wrappedAgentResolution
}

func newWrappedRunner(home string) *wrappedRunner {
	cache, _ := os.UserCacheDir()
	return &wrappedRunner{
		io: wrappedIO{
			stdout: io.Discard, stderr: io.Discard, home: home, cacheDir: cache, getenv: os.Getenv, goos: runtime.GOOS,
			open: openInBrowser, now: time.Now, chrome: render.FindChrome, writeDeck: render.WriteDesktop,
			collect: wrapped.Collect, detect: wrapped.Detect,
			askTimeout:   defaultAskAgentTimeout,
			resolveAgent: func(agent string) bool { return localAgentAvailable(agent, home, os.Getenv) },
			askAgent: func(ctx context.Context, agent, prompt string) (string, error) {
				return newWrappedPathResolver(home, os.Getenv).ask(ctx, agent, prompt)
			},
		},
		logPath: wrappedLaunchLogPath(home),
		now:     time.Now,
		newRun:  func() *wrappedPathResolver { return newWrappedPathResolver(home, os.Getenv) },
	}
}

func wrappedLaunchLogPath(home string) string {
	return filepath.Join(home, ".config", "fennec", "logs", "wrapped-launch.log")
}

func registerWrappedControl(handlers map[string]control.Handler, home string, settings *desktopSettings) {
	r := newWrappedRunner(home)
	if settings != nil {
		r.loadRecord = settings.wrappedOutput
		r.saveRecord = func(path, at string) {
			if err := settings.setWrappedOutput(path, at); err != nil {
				log.Printf("wrapped record: %v", err)
			}
		}
	}
	handlers["wrapped.copy"] = func(context.Context, json.RawMessage) (any, error) { return wrapped.ConsentCopy(), nil }
	handlers["wrapped.open"] = r.open
	handlers["wrapped.ask"] = r.ask
	handlers["wrapped.reopen"] = r.reopen
	handlers["wrapped.refresh"] = r.refresh
	handlers["wrapped.clear"] = r.clear
	handlers["wrapped.status"] = r.status
	handlers["wrapped.log"] = r.logInfo
}

type wrappedResult struct {
	Path  string `json:"path"`
	Notes string `json:"notes"`
}

type wrappedStatusView struct {
	State      string         `json:"state"` // idle | running | done | error
	Stage      string         `json:"stage,omitempty"`
	StageLabel string         `json:"stage_label,omitempty"`
	AskIndex   int            `json:"ask_index,omitempty"`
	AskTotal   int            `json:"ask_total,omitempty"`
	AskAgents  bool           `json:"ask_agents,omitempty"`
	AgentName  string         `json:"agent_name,omitempty"`
	Code       string         `json:"code,omitempty"`
	Message    string         `json:"message,omitempty"`
	Result     *wrappedResult `json:"result,omitempty"`
	LogPath    string         `json:"log_path"`
	StartedAt  string         `json:"started_at,omitempty"`
	BeatAt     string         `json:"beat_at,omitempty"`
}

func (r *wrappedRunner) status(context.Context, json.RawMessage) (any, error) {
	return r.snapshot(), nil
}

func (r *wrappedRunner) logInfo(context.Context, json.RawMessage) (any, error) {
	return map[string]string{"path": r.logPath}, nil
}

func (r *wrappedRunner) snapshot() wrappedStatusView {
	r.jobMu.Lock()
	defer r.jobMu.Unlock()
	view := wrappedStatusView{State: "idle", LogPath: r.logPath}
	if r.job == nil {
		return view
	}
	j := r.job
	view.State = j.State
	view.Stage = j.Stage
	view.StageLabel = j.StageLabel
	view.AskIndex = j.AskIndex
	view.AskTotal = j.AskTotal
	view.AskAgents = j.AskAgents
	view.AgentName = j.AgentName
	view.Code = j.Code
	view.Message = j.Message
	view.Result = j.Result
	view.LogPath = j.LogPath
	if !j.StartedAt.IsZero() {
		view.StartedAt = j.StartedAt.UTC().Format(time.RFC3339Nano)
	}
	if !j.BeatAt.IsZero() {
		view.BeatAt = j.BeatAt.UTC().Format(time.RFC3339Nano)
	}
	return view
}

// open validates consent and starts one background run. A second click while
// a run is already going returns the current status (idempotent).
func (r *wrappedRunner) open(_ context.Context, raw json.RawMessage) (any, error) {
	var req struct {
		ReadConsent bool `json:"read_consent"`
		AskAgents   bool `json:"ask_agents"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &req) != nil {
		return nil, &control.Fault{Code: "invalid_params", Message: "Invalid request"}
	}
	if !req.ReadConsent {
		return nil, &control.Fault{Code: "consent_required", Message: "Your Year with Agents needs your consent to read local logs"}
	}

	r.jobMu.Lock()
	if r.job != nil && r.job.State == "running" {
		j := r.job
		r.jobMu.Unlock()
		return r.viewOf(j), nil
	}
	now := r.clock()
	job := &wrappedJob{
		State:     "running",
		Stage:     wrapped.StageDetect,
		AskAgents: req.AskAgents,
		StartedAt: now,
		BeatAt:    now,
		LogPath:   r.logPath,
	}
	job.StageLabel = wrapped.StageLabel(job.Stage, 0, 0)
	r.job = job
	r.jobMu.Unlock()

	go r.runOpen(job, req.AskAgents)
	return r.viewOf(job), nil
}

func (r *wrappedRunner) viewOf(j *wrappedJob) wrappedStatusView {
	r.jobMu.Lock()
	defer r.jobMu.Unlock()
	view := wrappedStatusView{
		State: j.State, Stage: j.Stage, StageLabel: j.StageLabel,
		AskIndex: j.AskIndex, AskTotal: j.AskTotal, AskAgents: j.AskAgents, AgentName: j.AgentName,
		Code: j.Code, Message: j.Message, Result: j.Result, LogPath: j.LogPath,
	}
	if !j.StartedAt.IsZero() {
		view.StartedAt = j.StartedAt.UTC().Format(time.RFC3339Nano)
	}
	if !j.BeatAt.IsZero() {
		view.BeatAt = j.BeatAt.UTC().Format(time.RFC3339Nano)
	}
	return view
}

func (r *wrappedRunner) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

// setStage moves the job to stage. agent is the agent id being asked (ask
// stage only); its display name goes out as agent_name, empty when unknown.
func (r *wrappedRunner) setStage(job *wrappedJob, stage string, askIndex, askTotal int, agent string) {
	r.jobMu.Lock()
	defer r.jobMu.Unlock()
	if r.job != job {
		return
	}
	job.Stage = stage
	job.AskIndex = askIndex
	job.AskTotal = askTotal
	job.StageLabel = wrapped.StageLabel(stage, askIndex, askTotal)
	job.AgentName = wrapped.AgentName(agent)
	job.BeatAt = r.clock()
}

func (r *wrappedRunner) heartbeat(job *wrappedJob) {
	r.jobMu.Lock()
	defer r.jobMu.Unlock()
	if r.job != job || job.State != "running" {
		return
	}
	job.BeatAt = r.clock()
}

// pulse ticks heartbeats during a long single step so a slow-but-alive
// collect/render/ask does not look stalled to the desktop liveness wait.
func (r *wrappedRunner) pulse(job *wrappedJob, stop <-chan struct{}) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			r.heartbeat(job)
		}
	}
}

func (r *wrappedRunner) fail(job *wrappedJob, code, message string) {
	r.jobMu.Lock()
	defer r.jobMu.Unlock()
	if r.job != job {
		return
	}
	job.State = "error"
	job.Code = code
	job.Message = message
	job.FinishedAt = r.clock()
	job.BeatAt = job.FinishedAt
}

func (r *wrappedRunner) succeed(job *wrappedJob, result wrappedResult) {
	r.jobMu.Lock()
	defer r.jobMu.Unlock()
	if r.job != job {
		return
	}
	job.State = "done"
	job.Result = &result
	job.FinishedAt = r.clock()
	job.BeatAt = job.FinishedAt
}

func (r *wrappedRunner) runOpen(job *wrappedJob, askAgents bool) {
	// SafetyCap is the only hard ceiling on the daemon side; the desktop
	// applies stall windows from wrapped.Liveness while heartbeats arrive.
	ctx, cancel := context.WithTimeout(context.Background(), wrapped.SafetyCap)
	defer cancel()

	var faultCode, faultMessage string
	defer func() {
		r.appendLaunchLog(job, askAgents, faultCode, faultMessage)
		log.Printf("wrapped.open finished state=%s stage=%s code=%s", job.State, job.Stage, faultCode)
	}()

	// Every run starts with a fresh lookup: the service is long-lived and the
	// user may have installed or removed a CLI since the last one.
	runIO := r.io
	var run *wrappedPathResolver
	if r.newRun != nil {
		run = r.newRun()
		run.onResolve = r.appendResolveLog
		runIO.resolveAgent, runIO.askAgent = run.available, run.ask
	}

	r.setStage(job, wrapped.StageDetect, 0, 0, "")
	stop := make(chan struct{})
	go r.pulse(job, stop)
	if run != nil {
		res := run.resolveAll()
		job.paths = &res
	}
	found := r.io.detect(r.io.home)
	close(stop)
	if ctx.Err() != nil {
		faultCode, faultMessage = "safety_cap", "Timed out after 15 minutes while looking for your agents"
		r.fail(job, faultCode, faultMessage)
		return
	}
	job.Agents = len(found)
	if len(found) == 0 {
		faultCode, faultMessage = "no_history", "No agent history found on this device"
		r.fail(job, faultCode, faultMessage)
		return
	}

	r.setStage(job, wrapped.StageCollect, 0, 0, "")
	stop = make(chan struct{})
	go r.pulse(job, stop)
	collectStart := r.clock()
	f := wrappedFlags{year: r.io.now().Year()}
	report := r.io.collect(r.io.home, wrapped.Options{Year: f.year, Location: time.Local})
	job.collectMs = r.clock().Sub(collectStart).Milliseconds()
	close(stop)
	if ctx.Err() != nil {
		faultCode, faultMessage = "safety_cap", "Timed out after 15 minutes while reading your agent history"
		r.fail(job, faultCode, faultMessage)
		return
	}
	if len(report.Agents) == 0 {
		faultCode, faultMessage = "no_activity", "No agent activity found this year"
		r.fail(job, faultCode, faultMessage)
		return
	}

	if askAgents {
		r.setStage(job, wrapped.StageAsk, 0, 0, "")
		askStart := r.clock()
		stop = make(chan struct{})
		go r.pulse(job, stop)
		runIO.onSkip = r.appendSkipLog
		askLocalAgents(&report, runIO, func(index, total int, agent string) {
			r.setStage(job, wrapped.StageAsk, index, total, agent)
			log.Printf("wrapped.open asking agent=%s %d/%d", agent, index, total)
		})
		close(stop)
		job.askMs = r.clock().Sub(askStart).Milliseconds()
		if ctx.Err() != nil {
			faultCode, faultMessage = "safety_cap", "Timed out after 15 minutes while asking your agents for notes"
			r.fail(job, faultCode, faultMessage)
			return
		}
	}

	r.mu.Lock()
	r.report, r.flags = &report, f
	if run != nil {
		r.runIO = &runIO
	}
	r.mu.Unlock()

	r.setStage(job, wrapped.StageRender, 0, 0, "")
	stop = make(chan struct{})
	go r.pulse(job, stop)
	renderStart := r.clock()
	w := r.io
	dir, err := writeWrapped(report, f, w)
	job.renderMs = r.clock().Sub(renderStart).Milliseconds()
	close(stop)
	if err != nil {
		faultCode, faultMessage = "render_failed", "Could not draw your Year with Agents page"
		r.fail(job, faultCode, faultMessage)
		log.Printf("wrapped.open render error: %v", err)
		return
	}
	if ctx.Err() != nil {
		faultCode, faultMessage = "safety_cap", "Timed out after 15 minutes while drawing your cards"
		r.fail(job, faultCode, faultMessage)
		return
	}

	page := filepath.Join(dir, "index.html")
	r.setStage(job, wrapped.StageOpen, 0, 0, "")
	openStart := r.clock()
	if err := r.io.openPage(page); err != nil {
		job.openMs = r.clock().Sub(openStart).Milliseconds()
		faultCode, faultMessage = "open_failed", "Could not open your Year with Agents page in a browser"
		r.fail(job, faultCode, faultMessage)
		log.Printf("wrapped.open browser error: %v", err)
		return
	}
	job.openMs = r.clock().Sub(openStart).Milliseconds()
	r.setOutput(page)
	r.succeed(job, wrappedResult{Path: page, Notes: notesState(report)})
}

func (r *wrappedRunner) ask(ctx context.Context, _ json.RawMessage) (any, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.report == nil {
		return nil, &control.Fault{Code: "not_open", Message: "Open Your Year with Agents first"}
	}
	io := r.io
	if r.runIO != nil {
		io = *r.runIO
	}
	io.onSkip = r.appendSkipLog
	askLocalAgents(r.report, io, nil)
	return r.write(ctx)
}

func (r *wrappedRunner) write(ctx context.Context) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w := r.io
	dir, err := writeWrapped(*r.report, r.flags, w)
	if err != nil {
		return nil, err
	}
	page := filepath.Join(dir, "index.html")
	if err := r.io.openPage(page); err != nil {
		log.Printf("wrapped.ask browser error: %v", err)
		return nil, &control.Fault{Code: "open_failed", Message: "Could not open your Year with Agents page in a browser", Cause: err}
	}
	r.setOutput(page)
	return wrappedResult{Path: page, Notes: notesState(*r.report)}, nil
}

// setOutput records page as the last generated Wrapped, made now.
func (r *wrappedRunner) setOutput(page string) {
	at := r.clock().UTC().Format(time.RFC3339)
	r.jobMu.Lock()
	r.lastPage, r.lastAt = page, at
	r.jobMu.Unlock()
	if r.saveRecord != nil {
		r.saveRecord(page, at)
	}
}

// clearOutput drops the record of a page that no longer exists.
func (r *wrappedRunner) clearOutput() {
	r.jobMu.Lock()
	r.lastPage, r.lastAt = "", ""
	r.jobMu.Unlock()
	if r.saveRecord != nil {
		r.saveRecord("", "")
	}
}

// clear forgets the ready record on purpose (the user backed out of a
// Regenerate with Not now). The page file stays on disk; only the record goes,
// so the next entry click starts a fresh generate. A run in flight is left
// alone: it writes its own record when it finishes.
func (r *wrappedRunner) clear(context.Context, json.RawMessage) (any, error) {
	r.jobMu.Lock()
	running := r.job != nil && r.job.State == "running"
	r.jobMu.Unlock()
	if !running {
		r.clearOutput()
	}
	return map[string]bool{"ok": true}, nil
}

// output is the last generated page and its time: the persisted record when
// there is one store, else the runner's own memory.
func (r *wrappedRunner) output() (path, at string) {
	if r.loadRecord != nil {
		return r.loadRecord()
	}
	r.jobMu.Lock()
	defer r.jobMu.Unlock()
	return r.lastPage, r.lastAt
}

type wrappedReady struct {
	Path        string `json:"path"`
	GeneratedAt string `json:"generated_at"`
}

type wrappedRefreshView struct {
	AskableAgents bool          `json:"askable_agents"`
	Ready         *wrappedReady `json:"ready"`
}

// refresh answers the dialog every time it opens or regenerates: whether an
// askable agent CLI is here right now (looked up anew, nothing kept) and the
// last generated page when its file still exists. A record whose file is gone
// is cleared so the dialog falls back to the first page.
func (r *wrappedRunner) refresh(context.Context, json.RawMessage) (any, error) {
	var resolve func(agent string) bool
	if r.newRun != nil {
		resolve = r.newRun().available
	} else {
		resolve = r.io.resolveAgent
		if resolve == nil {
			resolve = func(agent string) bool { return localAgentAvailable(agent, r.io.home, r.io.getenv) }
		}
	}
	view := wrappedRefreshView{AskableAgents: anyAskableCLI(resolve)}
	if path, at := r.output(); path != "" {
		if _, err := os.Stat(path); err != nil {
			r.clearOutput()
		} else {
			view.Ready = &wrappedReady{Path: path, GeneratedAt: at}
		}
	}
	return view, nil
}

// wrappedReopen is one reopen in flight; callers arriving meanwhile wait for
// its outcome instead of opening the page again.
type wrappedReopen struct {
	done chan struct{}
	res  wrappedResult
	err  error
}

// reopen opens the last page again through the same opener as wrapped.open.
// It never collects, asks or renders, and open errors come back as the same
// open_failed fault. A second call while one open is in flight joins it, so
// the browser is opened once.
func (r *wrappedRunner) reopen(context.Context, json.RawMessage) (any, error) {
	page, _ := r.output()
	r.jobMu.Lock()
	if call := r.reopening; call != nil {
		r.jobMu.Unlock()
		<-call.done
		return call.res, call.err
	}
	if page == "" {
		r.jobMu.Unlock()
		return nil, &control.Fault{Code: "not_open", Message: "Open Your Year with Agents first"}
	}
	call := &wrappedReopen{done: make(chan struct{})}
	r.reopening = call
	r.jobMu.Unlock()

	call.res, call.err = r.reopenPage(page)
	r.jobMu.Lock()
	r.reopening = nil
	r.jobMu.Unlock()
	close(call.done)
	return call.res, call.err
}

func (r *wrappedRunner) reopenPage(page string) (wrappedResult, error) {
	if _, err := os.Stat(page); err != nil {
		return wrappedResult{}, &control.Fault{Code: "page_missing", Message: "Your Year with Agents page is gone; open it again from the start", Cause: err}
	}
	if err := render.RefreshStory(page); err != nil {
		return wrappedResult{}, &control.Fault{Code: "open_failed", Message: "Could not refresh your Year with Agents page. Regenerate it on this device.", Cause: err}
	}
	if err := r.io.openPage(page); err != nil {
		log.Printf("wrapped.reopen browser error: %v", err)
		return wrappedResult{}, &control.Fault{Code: "open_failed", Message: "Could not open your Year with Agents page in a browser", Cause: err}
	}
	return wrappedResult{Path: page}, nil
}

func notesState(r wrapped.Report) string {
	for _, c := range r.Cards {
		if c.ID == "notes" {
			s, _ := c.Vars["state"].(string)
			return s
		}
	}
	return ""
}

type wrappedLaunchRecord struct {
	Time      string `json:"time"`
	Ask       bool   `json:"ask_agents"`
	Agents    int    `json:"agents"`
	Stage     string `json:"stage"`
	State     string `json:"state"`
	Code      string `json:"code,omitempty"`
	CollectMs int64  `json:"collect_ms"`
	AskMs     int64  `json:"ask_ms"`
	RenderMs  int64  `json:"render_ms"`
	OpenMs    int64  `json:"open_ms"`

	// PathSource says where the agent PATH came from; ResolvedAgents maps each
	// resolved CLI name to its absolute path and NotFound lists the others.
	// Paths only, never environment values.
	PathSource     string            `json:"path_source,omitempty"`
	ResolvedAgents map[string]string `json:"resolved_agents,omitempty"`
	NotFound       []string          `json:"not_found,omitempty"`
}

func (r *wrappedRunner) appendLaunchLog(job *wrappedJob, ask bool, code, message string) {
	path := r.logPath
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		log.Printf("wrapped launch log mkdir: %v", err)
		return
	}
	rec := wrappedLaunchRecord{
		Time: r.clock().UTC().Format(time.RFC3339Nano), Ask: ask, Agents: job.Agents,
		Stage: job.Stage, State: job.State, Code: code,
		CollectMs: job.collectMs, AskMs: job.askMs, RenderMs: job.renderMs, OpenMs: job.openMs,
	}
	if message != "" && code == "" {
		rec.Code = message
	}
	if p := job.paths; p != nil {
		rec.PathSource, rec.ResolvedAgents, rec.NotFound = p.Source, p.Found, p.NotFound
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		log.Printf("wrapped launch log open: %v", err)
		return
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		log.Printf("wrapped launch log write: %v", err)
	}
}

type wrappedSkipRecord struct {
	Time   string `json:"time"`
	Event  string `json:"event"`
	Agent  string `json:"agent"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

type wrappedResolveRecord struct {
	Time  string `json:"time"`
	Event string `json:"event"`
	Agent string `json:"agent"`
	Path  string `json:"path"`
}

func (r *wrappedRunner) appendResolveLog(agent, path string) {
	r.appendLogRecord(wrappedResolveRecord{
		Time:  r.clock().UTC().Format(time.RFC3339Nano),
		Event: "ask_cli",
		Agent: agent,
		Path:  redactHomePath(path, r.io.home),
	})
}

func (r *wrappedRunner) appendSkipLog(agent, reason, detail string) {
	r.appendLogRecord(wrappedSkipRecord{
		Time:   r.clock().UTC().Format(time.RFC3339Nano),
		Event:  "ask_skip",
		Agent:  agent,
		Reason: reason,
		Detail: redactAskLine(detail),
	})
}

func (r *wrappedRunner) appendLogRecord(rec any) {
	path := r.logPath
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		log.Printf("wrapped launch log mkdir: %v", err)
		return
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		log.Printf("wrapped launch log open: %v", err)
		return
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		log.Printf("wrapped launch log write: %v", err)
	}
}

// waitJob polls status the way the desktop does until the run finishes.
func waitWrappedJob(r *wrappedRunner, timeout time.Duration) wrappedStatusView {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		view := r.snapshot()
		if view.State != "running" {
			return view
		}
		time.Sleep(10 * time.Millisecond)
	}
	return r.snapshot()
}

// errFaultCode pulls a control fault code for tests.
func errFaultCode(err error) string {
	var fault *control.Fault
	if errors.As(err, &fault) {
		return fault.Code
	}
	return ""
}
