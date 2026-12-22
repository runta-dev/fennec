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
// poll wrapped.status for the local collection and rendering progress.
type wrappedRunner struct {
	io wrappedIO

	jobMu   sync.Mutex
	job     *wrappedJob
	logPath string
	// lastPage and lastAt are the last page a run wrote and opened,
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
}

type wrappedJob struct {
	State      string `json:"state"` // running | done | error
	Stage      string `json:"stage"`
	StageLabel string `json:"stage_label"`
	Agents     int    `json:"agents,omitempty"`
	StartedAt  time.Time
	BeatAt     time.Time
	FinishedAt time.Time
	Code       string         `json:"code,omitempty"`
	Message    string         `json:"message,omitempty"`
	Result     *wrappedResult `json:"result,omitempty"`
	LogPath    string         `json:"log_path"`

	collectMs, renderMs, openMs int64
}

func newWrappedRunner(home string) *wrappedRunner {
	cache, _ := os.UserCacheDir()
	return &wrappedRunner{
		io: wrappedIO{
			stdout: io.Discard, stderr: io.Discard, home: home, cacheDir: cache, getenv: os.Getenv, goos: runtime.GOOS,
			open: openInBrowser, now: time.Now, chrome: render.FindChrome, writeDeck: render.WriteDesktop,
			collect: wrapped.Collect, detect: wrapped.Detect,
		},
		logPath: wrappedLaunchLogPath(home),
		now:     time.Now,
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
	handlers["wrapped.reopen"] = r.reopen
	handlers["wrapped.refresh"] = r.refresh
	handlers["wrapped.clear"] = r.clear
	handlers["wrapped.status"] = r.status
	handlers["wrapped.log"] = r.logInfo
}

type wrappedResult struct {
	Path string `json:"path"`
}

type wrappedStatusView struct {
	State      string         `json:"state"` // idle | running | done | error
	Stage      string         `json:"stage,omitempty"`
	StageLabel string         `json:"stage_label,omitempty"`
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
		StartedAt: now,
		BeatAt:    now,
		LogPath:   r.logPath,
	}
	job.StageLabel = wrapped.StageLabel(job.Stage)
	r.job = job
	r.jobMu.Unlock()

	go r.runOpen(job)
	return r.viewOf(job), nil
}

func (r *wrappedRunner) viewOf(j *wrappedJob) wrappedStatusView {
	r.jobMu.Lock()
	defer r.jobMu.Unlock()
	view := wrappedStatusView{
		State: j.State, Stage: j.Stage, StageLabel: j.StageLabel,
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

func (r *wrappedRunner) setStage(job *wrappedJob, stage string) {
	r.jobMu.Lock()
	defer r.jobMu.Unlock()
	if r.job != job {
		return
	}
	job.Stage = stage
	job.StageLabel = wrapped.StageLabel(stage)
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
// collect/render does not look stalled to the desktop liveness wait.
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

func (r *wrappedRunner) runOpen(job *wrappedJob) {
	// SafetyCap is the only hard ceiling on the daemon side; the desktop
	// applies stall windows from wrapped.Liveness while heartbeats arrive.
	ctx, cancel := context.WithTimeout(context.Background(), wrapped.SafetyCap)
	defer cancel()

	var faultCode, faultMessage string
	defer func() {
		r.appendLaunchLog(job, faultCode, faultMessage)
		log.Printf("wrapped.open finished state=%s stage=%s code=%s", job.State, job.Stage, faultCode)
	}()

	r.setStage(job, wrapped.StageDetect)
	stop := make(chan struct{})
	go r.pulse(job, stop)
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

	r.setStage(job, wrapped.StageCollect)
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

	r.setStage(job, wrapped.StageRender)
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
	r.setStage(job, wrapped.StageOpen)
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
	r.succeed(job, wrappedResult{Path: page})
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
	Ready *wrappedReady `json:"ready"`
}

func (r *wrappedRunner) refresh(context.Context, json.RawMessage) (any, error) {
	var view wrappedRefreshView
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
// It never collects or renders, and open errors come back as the same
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

type wrappedLaunchRecord struct {
	Time      string `json:"time"`
	Agents    int    `json:"agents"`
	Stage     string `json:"stage"`
	State     string `json:"state"`
	Code      string `json:"code,omitempty"`
	CollectMs int64  `json:"collect_ms"`
	RenderMs  int64  `json:"render_ms"`
	OpenMs    int64  `json:"open_ms"`
}

func (r *wrappedRunner) appendLaunchLog(job *wrappedJob, code, message string) {
	path := r.logPath
	if path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		log.Printf("wrapped launch log mkdir: %v", err)
		return
	}
	rec := wrappedLaunchRecord{
		Time: r.clock().UTC().Format(time.RFC3339Nano), Agents: job.Agents,
		Stage: job.Stage, State: job.State, Code: code,
		CollectMs: job.collectMs, RenderMs: job.renderMs, OpenMs: job.openMs,
	}
	if message != "" && code == "" {
		rec.Code = message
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
