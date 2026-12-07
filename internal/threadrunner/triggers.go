package threadrunner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

// Script triggers (FEN-458): a trigger is any process that monitors
// something (a bash one-liner, a node or python script, a go or rust
// binary) and tells Fennec when to wake the owner agent by printing a line
// (board.TriggerProtocol). It runs under the same supervisor as the board
// patrol, as one ingestion whose run is one life of the process:
//
//   - a check that exits 0 runs again after its NEXT, its every, or
//     scriptDefaultEvery;
//   - a process that keeps running (tail -F, a websocket, fs watch) is
//     alive while it runs: no max run, no missing-heartbeat alarm;
//   - one that exits non-zero crashed: it is restarted after a backoff
//     (15 s doubling to 10 min; reset once it has run 10 min).
//
// Idle cost: Fennec only blocks on the process's pipes (no polling of its
// own); a polled script costs one process start per check.

const (
	scriptDefaultEvery = 10 * time.Minute
	scriptBackoffMin   = 15 * time.Second
	scriptBackoffMax   = 10 * time.Minute
	// scriptHealthy: a process that ran this long before crashing starts
	// its backoff over.
	scriptHealthy = 10 * time.Minute
	// scriptFiresPerHour caps what one trigger delivers.
	scriptFiresPerHour = 10
	scriptLogMax       = 1 << 20
	scriptTail         = 20
)

// scriptState is a script trigger's memory across its runs.
type scriptState struct {
	mu      sync.Mutex
	crashes int
	fires   []time.Time
}

func (w Watcher) scriptSpec() ingestion.Spec {
	d := w.Decl
	// A check (every set) must end; a monitor (no every) may run for good.
	var maxRun time.Duration
	if d.Every > 0 {
		maxRun = min(max(d.Every.D()/2, time.Minute), 5*time.Minute)
	}
	return ingestion.Spec{Name: d.Name, Project: w.Project, Title: d.Title, Cadence: d.Every.D(), MaxRun: maxRun,
		ProbeTimeout: 10 * time.Second, LowRatio: -1, Start: d.NextCheck()}
}

func (w Watcher) logf(format string, args ...any) {
	if w.Logf != nil {
		w.Logf(format, args...)
		return
	}
	log.Printf("trigger %s/%s: %s", w.Project, w.Decl.Name, fmt.Sprintf(format, args...))
}

// scriptLine is one protocol line from a script's stdout.
type scriptLine struct {
	Fire     json.RawMessage `json:"fire"`
	Detail   string          `json:"detail"`
	Link     string          `json:"link"`
	Ref      string          `json:"ref"`
	Key      string          `json:"key"`
	Failures []string        `json:"failures"`
	Data     json.RawMessage `json:"data"`
	Next     string          `json:"next"`
	Retire   json.RawMessage `json:"retire"`
	// Attachments are files the script fetched into its state folder for
	// the owner agent (FEN-711), or ones it could not fetch (Skipped).
	Attachments []scriptAttachment `json:"attachments"`
	// Messages are the outside messages the line carries (FEN-795), with or
	// without a fire: they go to the project's external history.
	Messages []board.ExternalMessage `json:"messages"`

	// Read from the line.
	fire, retire bool
	summary, why string
}

// parseScriptLine reads a protocol line; ok is false for a log line.
func parseScriptLine(line string) (scriptLine, bool) {
	t := strings.TrimSpace(line)
	word, rest, _ := strings.Cut(t, " ")
	rest = strings.TrimSpace(rest)
	switch word {
	case "FIRE":
		return scriptLine{fire: true, summary: rest}, true
	case "NEXT":
		return scriptLine{Next: rest}, rest != ""
	case "RETIRE":
		return scriptLine{retire: true, why: rest}, true
	}
	if !strings.HasPrefix(t, "{") {
		return scriptLine{}, false
	}
	var l scriptLine
	if json.Unmarshal([]byte(t), &l) != nil {
		return scriptLine{}, false
	}
	l.fire, l.summary = flag(l.Fire)
	l.retire, l.why = flag(l.Retire)
	return l, l.fire || l.retire || l.Next != "" || len(l.Messages) > 0
}

// flag reads a field that is a string (its text) or true.
func flag(raw json.RawMessage) (bool, string) {
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "false" {
		return false, ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return true, strings.TrimSpace(s)
	}
	return true, ""
}

// scriptPath is the PATH a script gets: this binary's folder first (so
// fennec-terminal is the thread service's own), then the toolchains the
// cloud computer has, which the service's own PATH lacks.
func scriptPath() string {
	var dirs []string
	if self, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(self))
	}
	home, _ := os.UserHomeDir()
	for _, d := range []string{filepath.Join(home, ".local/fennec/bin"), filepath.Join(home, ".local/fennec/node/bin"), "/usr/local/go/bin",
		filepath.Join(home, "go/bin"), filepath.Join(home, ".cargo/bin"), filepath.Join(home, ".local/bin")} {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			dirs = append(dirs, d)
		}
	}
	if p := os.Getenv("PATH"); p != "" {
		dirs = append(dirs, p)
	} else {
		dirs = append(dirs, "/usr/local/bin:/usr/bin:/bin")
	}
	return strings.Join(dirs, ":")
}

// prepareScript writes the script's files into its folder (only those that
// changed) and returns the folder to run in and the state folder.
func (w Watcher) prepareScript(d board.Watcher) (src, state, logPath string, err error) {
	base := w.Store.TriggerDir(w.Project, d.Name)
	src, state, logPath = filepath.Join(base, "src"), filepath.Join(base, "state"), filepath.Join(base, "output.log")
	for _, dir := range []string{src, state} {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return
		}
	}
	for name, body := range d.Watch.Files {
		path := filepath.Join(src, name)
		mode := os.FileMode(0600)
		if strings.HasPrefix(body, "#!") {
			mode = 0700
		}
		if old, rerr := os.ReadFile(path); rerr == nil && string(old) == body {
			os.Chmod(path, mode)
			continue
		}
		if err = os.WriteFile(path+".tmp", []byte(body), mode); err != nil {
			return
		}
		if err = os.Rename(path+".tmp", path); err != nil {
			return
		}
	}
	return
}

// scriptLog is a script's output: appended to output.log (rotated at 1 MB)
// and its last lines kept for its status.
type scriptLog struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
	tail []string
}

func openScriptLog(path string) *scriptLog {
	l := &scriptLog{path: path}
	l.open()
	return l
}

func (l *scriptLog) open() {
	if info, err := os.Stat(l.path); err == nil && info.Size() > scriptLogMax {
		os.Rename(l.path, l.path+".1")
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	l.f = f
	if info, err := f.Stat(); err == nil {
		l.size = info.Size()
	}
}

func (l *scriptLog) add(prefix, line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	line = strings.TrimRight(line, "\r\n")
	l.tail = append(l.tail, prefix+line)
	if len(l.tail) > scriptTail {
		l.tail = l.tail[len(l.tail)-scriptTail:]
	}
	if l.f == nil {
		return
	}
	n, _ := fmt.Fprintf(l.f, "%s %s%s\n", time.Now().UTC().Format("2006-01-02T15:04:05Z"), prefix, line)
	l.size += int64(n)
	if l.size > scriptLogMax {
		l.f.Close()
		l.f = nil
		l.open()
	}
}

func (l *scriptLog) lines() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.tail, "\n")
}

func (l *scriptLog) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}

// runScript is one life of a script trigger's process.
func (w Watcher) runScript(parent context.Context, d board.Watcher) (ingestion.Result, error) {
	st := w.script
	if st == nil {
		st = &scriptState{}
	}
	src, state, logPath, err := w.prepareScript(d)
	if err != nil {
		w.Store.RecordTriggerRun(w.Project, d.Name, 0, true, time.Time{})
		return ingestion.Result{Next: w.backoff(st, 0)}, fmt.Errorf("write its files: %w", err)
	}
	argv := []string{"sh", "-c", d.Watch.Run}
	if d.Watch.Run == "" {
		argv = []string{"./" + d.Watch.FileNames()[0]}
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = src
	lastFire := ""
	if d.Stats.LastWake != nil {
		lastFire = strconv.FormatInt(d.Stats.LastWake.Unix(), 10)
	}
	since := d.Created
	if d.Activated != nil {
		since = *d.Activated
	}
	cmd.Env = append(os.Environ(), "PATH="+scriptPath(), "FENNEC_TRIGGER="+d.Name, "FENNEC_PROJECT="+w.Project,
		"FENNEC_TRIGGER_STATE="+state, "FENNEC_TRIGGER_SINCE="+strconv.FormatInt(since.Unix(), 10), "FENNEC_TRIGGER_LAST_FIRE="+lastFire)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stopOnce sync.Once
	exited := make(chan struct{})
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		pid := cmd.Process.Pid
		err := syscall.Kill(-pid, syscall.SIGTERM)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		stopOnce.Do(func() {
			go func() {
				select {
				case <-exited:
				case <-time.After(1500 * time.Millisecond):
					_ = syscall.Kill(-pid, syscall.SIGKILL)
				}
			}()
		})
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr io.ReadCloser
	start, wait := cmd.Start, cmd.Wait
	if w.ExecuteScript != nil {
		outReader, outWriter := io.Pipe()
		errReader, errWriter := io.Pipe()
		stdout, stderr = outReader, errReader
		defer outReader.Close()
		defer errReader.Close()
		finished := make(chan error, 1)
		start = func() error {
			go func() {
				err := w.ExecuteScript(ctx, d, src, state, cmd.Env, outWriter, errWriter)
				outWriter.Close()
				errWriter.Close()
				finished <- err
			}()
			return nil
		}
		wait = func() error { return <-finished }
	} else {
		stdout, err = cmd.StdoutPipe()
		if err != nil {
			return ingestion.Result{}, err
		}
		stderr, err = cmd.StderrPipe()
		if err != nil {
			stdout.Close()
			return ingestion.Result{}, err
		}
	}
	out := openScriptLog(logPath)
	defer out.close()
	started := w.now()
	if err := start(); err != nil {
		if parent.Err() != nil {
			return ingestion.Result{}, fmt.Errorf("killed: %w", parent.Err())
		}
		w.Store.RecordTriggerRun(w.Project, d.Name, 0, true, time.Time{})
		return ingestion.Result{Next: w.backoff(st, 0)}, fmt.Errorf("start: %w", err)
	}
	var errWait sync.WaitGroup
	errWait.Add(1)
	go func() {
		defer errWait.Done()
		scanLines(stderr, func(line string) { out.add("! ", line) })
	}()
	fires, retired := 0, ""
	var next time.Duration
	scanLines(stdout, func(line string) {
		ev, ok := parseScriptLine(line)
		if ok && !ev.fire && !ev.retire && ev.Next == "" {
			// FEN-795: messages only, kept in the external history; the
			// log says how many, not what they say.
			out.add("", fmt.Sprintf("(%d outside message(s) for the external history)", len(ev.Messages)))
		} else {
			out.add("", line)
		}
		if !ok || retired != "" {
			return
		}
		if ev.Next != "" {
			if span, err := board.ParseSpan(ev.Next); err == nil && span.D() > 0 {
				next = max(span.D(), time.Minute)
			} else {
				w.logf("NEXT %q is not a span like 30m or 6h; ignored", ev.Next)
			}
		}
		if ev.fire && w.fire(st, ev) {
			fires++
		} else if !ev.fire {
			w.recordMessages(ev, nil)
		}
		if ev.retire {
			why := ev.why
			if why == "" {
				why = "its script said it is done"
			}
			retired = why
			w.retire(why, nil)
			w.logf("retired by its script: %s", why)
			cancel()
		}
	})
	errWait.Wait()
	werr := wait()
	close(exited)
	ran := w.now().Sub(started)
	res := ingestion.Result{Items: fires, Output: out.lines()}
	switch {
	case retired != "":
		res.Next = 24 * time.Hour // unregistered at the next sync
		res.Output = "retired: " + retired
		return res, nil
	case parent.Err() != nil:
		return res, fmt.Errorf("killed: %w", parent.Err())
	case werr != nil:
		res.Next = w.backoff(st, ran)
		w.Store.RecordTriggerRun(w.Project, d.Name, fires, true, time.Time{})
		w.logf("exited after %s: %v; restarting in %s", ran.Round(time.Second), werr, res.Next)
		return res, fmt.Errorf("exited: %v%s", werr, lastOf(out.lines()))
	}
	st.mu.Lock()
	st.crashes = 0
	st.mu.Unlock()
	if next == 0 {
		next = d.Every.D()
	}
	if next == 0 {
		next = scriptDefaultEvery
	}
	res.Next = next
	if err := w.Store.RecordTriggerRun(w.Project, d.Name, fires, false, w.now().Add(next)); err != nil && !errors.Is(err, board.ErrNotFound) {
		log.Printf("trigger %s/%s: record run: %v", w.Project, d.Name, err)
	}
	return res, nil
}

// backoff is how long to wait before restarting a crashed process.
func (w Watcher) backoff(st *scriptState, ran time.Duration) time.Duration {
	st.mu.Lock()
	defer st.mu.Unlock()
	if ran >= scriptHealthy {
		st.crashes = 0
	}
	st.crashes++
	d := scriptBackoffMin << min(st.crashes-1, 10)
	return min(d, scriptBackoffMax)
}

func scanLines(r io.Reader, line func(string)) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line(sc.Text())
	}
	// A line longer than the buffer ends the scan; drain the rest so the
	// process isn't blocked on a full pipe.
	io.Copy(io.Discard, r)
}

func lastOf(lines string) string {
	lines = strings.TrimSpace(lines)
	if lines == "" {
		return ""
	}
	parts := strings.Split(lines, "\n")
	return ": " + strings.Join(parts[max(0, len(parts)-3):], " | ")
}

// fire delivers one FIRE: a standing fix files its thread; any other
// trigger wakes the owner agent. It reports whether it was delivered.
func (w Watcher) fire(st *scriptState, ev scriptLine) bool {
	now := w.now()
	st.mu.Lock()
	recent := st.fires[:0]
	for _, t := range st.fires {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	st.fires = recent
	if len(recent) >= scriptFiresPerHour {
		st.mu.Unlock()
		w.logf("fire held (more than %d in an hour): %s", scriptFiresPerHour, firstLine(ev.summary))
		w.recordMessages(ev, nil)
		return false
	}
	st.fires = append(st.fires, now)
	st.mu.Unlock()

	if ev.summary == "" {
		ev.summary = "fired"
	}
	rec, err := w.Store.RecordTriggerFire(w.Project, w.Decl.Name, strings.TrimSpace(ev.Key))
	if err != nil {
		w.logf("fire not recorded: %v", err)
		return false
	}
	if rec.Dup {
		w.logf("fire skipped: %q already fired (key %s)", firstLine(ev.summary), ev.Key)
		w.recordMessages(ev, nil)
		return false
	}
	d := rec.Watcher
	if d.Fix != nil {
		return w.fireFix(d, ev)
	}
	if err := w.wakeFire(d, ev); err != nil {
		w.logf("fire not delivered: %v", err)
		w.recordMessages(ev, nil)
		return false
	}
	w.logf("fired: %s", firstLine(ev.summary))
	return true
}

// fireFix files a standing fix's thread for what fired (#546): each of its
// failures, with its link, and the detail for the fixing agent.
func (w Watcher) fireFix(d board.Watcher, ev scriptLine) bool {
	failures := ev.Failures
	if len(failures) == 0 {
		failures = []string{ev.summary}
	}
	var b strings.Builder
	n := 0
	for _, f := range failures {
		f = strings.TrimSpace(strings.ReplaceAll(f, "\n", " "))
		if f == "" {
			continue
		}
		if ev.Link != "" && !strings.Contains(f, "\t") {
			f += "\t" + ev.Link
		}
		b.WriteString(f + "\n")
		n++
	}
	fmt.Fprintf(&b, "%d", n)
	detail := ev.Detail
	if len(ev.Data) > 0 && string(ev.Data) != "null" {
		detail = strings.TrimSpace(detail + "\n" + string(ev.Data))
	}
	if ev.Link != "" {
		detail = strings.TrimSpace(ev.summary + " " + ev.Link + "\n" + detail)
	}
	r, err := w.Store.FileFixFire(w.Project, d.Name, b.String(), board.FixFire{Summary: ev.summary, Detail: detail})
	if err != nil {
		w.logf("fire: filing the fix failed: %v", err)
		return false
	}
	// FEN-466: whatever came of it, it fired: the activity and the ledger
	// have it (board.recordFixFire), and the run counts it.
	switch verb, n := r.Outcome(); verb {
	case board.FixFiled:
		w.logf("fired: %s; filed #%d for %d failure(s)", firstLine(ev.summary), n, len(r.New))
	case board.FixHanded:
		w.logf("fired: %s; handed to #%d, already on it", firstLine(ev.summary), n)
	case board.FixRoot:
		w.logf("fired: %s; raised as a fix at the root", firstLine(ev.summary))
	case board.FixHeld:
		w.logf("fired: %s; held back by the person's feedback", firstLine(ev.summary))
	default:
		w.logf("fired: %s; nothing to file", firstLine(ev.summary))
	}
	return true
}

// wakeFire wakes the owner agent with what the script reported and what it
// asked to be told when it made the trigger.
func (w Watcher) wakeFire(d board.Watcher, ev scriptLine) error {
	var b strings.Builder
	fmt.Fprintf(&b, "## Trigger %s (%s) fired\n\n", d.Title, d.Name)
	if d.What != "" {
		fmt.Fprintf(&b, "It watches: %s\n", d.What)
	}
	if d.Why != "" {
		fmt.Fprintf(&b, "Why you made it: %s\n", d.Why)
	}
	fmt.Fprintf(&b, "It reported: %s\n", ev.summary)
	if ev.Link != "" {
		fmt.Fprintf(&b, "Link: %s\n", ev.Link)
	}
	if detail := strings.TrimSpace(ev.Detail); detail != "" {
		if r := []rune(detail); len(r) > 4000 {
			detail = string(r[:4000]) + "…"
		}
		fmt.Fprintf(&b, "Detail:\n%s\n", detail)
	}
	if len(ev.Failures) > 0 {
		b.WriteString("Failures:\n")
		for _, f := range ev.Failures[:min(len(ev.Failures), 20)] {
			fmt.Fprintf(&b, "- %s\n", firstLine(f))
		}
	}
	if len(ev.Data) > 0 && string(ev.Data) != "null" {
		data := string(ev.Data)
		if len(data) > 4000 {
			data = data[:4000] + "…"
		}
		fmt.Fprintf(&b, "Data: %s\n", data)
	}
	if d.Wake.Note != "" {
		fmt.Fprintf(&b, "What you asked to do now: %s\n", d.Wake.Note)
	}
	fmt.Fprintf(&b, "This is fire %d. Its script and log are in %s (watcher action=list shows it).\n", d.Stats.Wakes, w.Store.TriggerDir(w.Project, d.Name))
	ref, n := strings.TrimSpace(ev.Ref), 0
	if ref != "" {
		if req, err := (Watcher{Store: w.Store, Project: w.Project, Decl: board.Watcher{Watch: board.WatchSource{Ref: ref}}}).thread(); err == nil {
			n = req.Number
		}
	}
	finding := d.Title + ": " + firstLine(ev.summary)
	attachments := w.wakeAttachments(d, ev.Attachments, &b)
	// FEN-795: the message goes to the external history first, so the
	// owner agent can read what came before it in the same conversation.
	if recorded := w.recordMessages(ev, attachments); len(recorded) > 0 {
		b.WriteString(externalHistoryNote(recorded))
	}
	if _, err := w.Store.WakeOwnerWith(w.Project, board.OwnerWake{Ingestion: d.Name, Kind: "watcher", Ref: ref, Number: n, Finding: finding}, b.String(), attachments); err != nil {
		return err
	}
	// FEN-466: the activity's row says what fired it; the trigger is the
	// page it is on.
	w.Store.AddIngestionEvent(w.Project, board.IngestionEvent{Ingestion: d.Name, Kind: board.IngestionFinding,
		Ref: ref, Number: n, Text: firstLine(ev.summary), Code: "watcher", Detail: firstLine(ev.summary)})
	return nil
}
