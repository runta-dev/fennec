package board

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fennec/internal/filewatch"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// Watch serves `fennec-terminal board-watch` (FEN-60): one long-running
// command that pushes board changes to a client (Fennec for iPhone) over a
// single ssh channel, instead of the client polling `board-call`.
//
// The client writes subscriptions to standard input, one JSON object per
// line, whenever what it shows changes:
//
//	{"project":"fennec-c98514","thread":60}   // thread 0 or absent: no thread
//	{"project":"p","have":{"60":"3f2a9c01d4e5",...}}
//	    the rows the client still has from an earlier stream, by number,
//	    with WatchRowDigest of each: the first list is then a delta against
//	    them (order + changed), not the whole list again (FEN-248)
//	{"project":"p","reset":true}   // start over: send the whole list again
//
// Watch writes events to out, one JSON object per line:
//
//	{"type":"projects","projects":[...]}                        same rows as GET /v1/projects
//	{"type":"requests","project":"p","reset":true,"requests":[...]}  the whole list (first time, or after a switch)
//	{"type":"requests","project":"p","order":[3,1,2],"changed":[...]}
//	    rows that changed or are new, and the list's numbers in order;
//	    numbers missing from order are gone
//	Request rows carry only their latest run (runs: [last]); the thread
//	has all of them. The phone reads nothing else from runs, and the run
//	history was half of a long list's bytes (FEN-248).
//	{"type":"thread","project":"p","number":60,"thread":{...}}  same as GET /v1/projects/p/requests/60
//	{"type":"thread","project":"p","number":60,"error":"not found"}
//	{"type":"ping"}                                              every WatchPing with nothing else to say
//
// Only what changed is sent. Watch sleeps on filewatch (kernel notifications
// with a WatchTick stat fallback) and scans only when a watched file or
// subscription changes. It returns when ctx ends, standard input closes, or a
// write fails.
func Watch(ctx context.Context, home string, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watchTick, watchRescan, watchPing := WatchTick, WatchRescan, WatchPing
	store := Store{Home: home, Role: "cloud"}
	w := &watcher{
		store:    store,
		handler:  store.Handler(),
		out:      out,
		rows:     map[int]string{},
		rowCache: map[int]cachedWatchRow{},
	}
	subs := make(chan watchSub, 1)
	go func() {
		defer cancel()
		scanner := bufio.NewScanner(in)
		scanner.Buffer(make([]byte, 4096), 1<<20) // "have" lists every row
		for scanner.Scan() {
			var sub watchSub
			if json.Unmarshal(scanner.Bytes(), &sub) != nil || (sub.Project != "" && !projectID.MatchString(sub.Project)) || sub.Thread < 0 {
				continue
			}
			select {
			case <-subs: // only the latest matters
			default:
			}
			subs <- sub
		}
	}()

	var cancelWatch context.CancelFunc
	var changes <-chan struct{}
	armWatch := func() {
		if cancelWatch != nil {
			cancelWatch()
		}
		var watchCtx context.Context
		watchCtx, cancelWatch = context.WithCancel(ctx)
		changes = filewatch.Watch(watchCtx, w.watchPaths(), watchTick)
	}
	armWatch()
	defer func() {
		if cancelWatch != nil {
			cancelWatch()
		}
	}()

	ping := time.NewTimer(watchPing)
	defer ping.Stop()
	resetPing := func() {
		if !ping.Stop() {
			select {
			case <-ping.C:
			default:
			}
		}
		ping.Reset(watchPing)
	}

	var rescanTimer *time.Timer
	var rescanCh <-chan time.Time
	// Role "cloud" has no wall-clock-derived fields in Watch output, so blind
	// periodic full rescans are unnecessary once filewatch covers the board.
	if w.store.Role != "cloud" && watchRescan > 0 {
		rescanTimer = time.NewTimer(watchRescan)
		rescanCh = rescanTimer.C
		defer rescanTimer.Stop()
	}
	resetRescan := func() {
		if rescanTimer == nil {
			return
		}
		if !rescanTimer.Stop() {
			select {
			case <-rescanTimer.C:
			default:
			}
		}
		rescanTimer.Reset(watchRescan)
	}

	needScan := true
	for {
		if needScan {
			// Take the in-process change signal before scanning so any write
			// landing during scan still wakes the next select immediately.
			signal := changedSignal()
			sent, err := w.scan()
			if err != nil {
				return err
			}
			if sent {
				resetPing()
			}
			resetRescan()
			needScan = false
			select {
			case <-ctx.Done():
				return nil
			case sub := <-subs:
				if w.subscribe(sub) {
					armWatch()
					needScan = true
				}
			case <-signal:
				needScan = true
			case <-changes:
				needScan = true
			case <-rescanCh:
				needScan = true
			case <-ping.C:
				if err := w.send(map[string]string{"type": "ping"}); err != nil {
					return err
				}
				resetPing()
			}
			continue
		}
		signal := changedSignal()
		select {
		case <-ctx.Done():
			return nil
		case sub := <-subs:
			if w.subscribe(sub) {
				armWatch()
				needScan = true
			}
		case <-signal:
			needScan = true
		case <-changes:
			needScan = true
		case <-rescanCh:
			needScan = true
		case <-ping.C:
			if err := w.send(map[string]string{"type": "ping"}); err != nil {
				return err
			}
			resetPing()
		}
	}
}

// How often Watch falls back to stat checks, rescans non-cloud stores, and pings.
var (
	WatchTick   = 2 * time.Second
	WatchRescan = 60 * time.Second
	WatchPing   = 20 * time.Second
)

type watchSub struct {
	Project string            `json:"project"`
	Thread  int               `json:"thread,omitempty"`
	Have    map[string]string `json:"have,omitempty"`
	Reset   bool              `json:"reset,omitempty"`
}

type cachedWatchRow struct {
	key          fileKey
	latestRunRaw json.RawMessage
	digest       string
}

type watcher struct {
	store    Store
	handler  http.Handler
	out      io.Writer
	mu       sync.Mutex
	sub      watchSub
	projects []byte
	// rows are the digests of the open project's rows as last sent (or as the
	// client says it has them), by number; order is their order. listed
	// says the client has a list for sub.Project to apply changes to.
	rows     map[int]string
	rowCache map[int]cachedWatchRow
	order    []int
	listed   bool
	thread   []byte
}

// subscribe switches what is watched; true when it differs.
func (w *watcher) subscribe(sub watchSub) bool {
	if !sub.Reset && sub.Project == w.sub.Project && sub.Thread == w.sub.Thread {
		return false
	}
	if sub.Reset || sub.Project != w.sub.Project {
		w.rows, w.rowCache, w.order, w.listed = map[int]string{}, map[int]cachedWatchRow{}, nil, false
		for key, digest := range sub.Have {
			if n, err := strconv.Atoi(key); err == nil && n > 0 && digest != "" {
				w.rows[n] = digest
			}
		}
		// The client keeps what it has and takes only the changes. An order
		// no list has makes the first scan send one, even when it is empty.
		if w.listed = len(w.rows) > 0; w.listed {
			w.order = []int{-1}
		}
	}
	if sub.Reset || sub.Project != w.sub.Project || sub.Thread != w.sub.Thread {
		w.thread = nil
	}
	w.sub = watchSub{Project: sub.Project, Thread: sub.Thread}
	return true
}

func (w *watcher) watchPaths() []string {
	root := w.store.root()
	paths := []string{
		filepath.Join(root, "replica-applied.json"),
		filepath.Join(root, "projects-order.json"),
		filepath.Join(root, "projects"),
	}
	if p := w.sub.Project; p != "" {
		projectDir := filepath.Join(root, "projects", p)
		paths = append(paths,
			filepath.Join(projectDir, "project.json"),
			filepath.Join(projectDir, "requests"),
		)
		if w.sub.Thread > 0 {
			paths = append(paths, w.store.requestPath(p, w.sub.Thread))
		}
	}
	return paths
}

// WatchRowDigest names one request row's contents, as board-watch sends it,
// for "have" (FEN-248). Both ends compute it on the compacted, escaped JSON
// so whitespace and escaping can't make equal rows differ.
func WatchRowDigest(raw []byte) string {
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		b.Reset()
		b.Write(raw)
	}
	var escaped bytes.Buffer
	json.HTMLEscape(&escaped, b.Bytes())
	sum := sha256.Sum256(escaped.Bytes())
	return hex.EncodeToString(sum[:6])
}

// latestRunOnly drops all but a row's latest run (see Watch).
func latestRunOnly(raw json.RawMessage) json.RawMessage {
	var row map[string]json.RawMessage
	if json.Unmarshal(raw, &row) != nil {
		return raw
	}
	var runs []json.RawMessage
	if json.Unmarshal(row["runs"], &runs) != nil || len(runs) < 2 {
		return raw
	}
	row["runs"], _ = json.Marshal(runs[len(runs)-1:])
	out, err := json.Marshal(row)
	if err != nil {
		return raw
	}
	return out
}

// scan reads the board and sends what changed since the last scan.
func (w *watcher) scan() (bool, error) {
	sent := false
	if body, ok := w.get("/v1/projects"); ok && !bytes.Equal(body, w.projects) {
		w.projects = body
		if err := w.send(map[string]any{"type": "projects", "projects": json.RawMessage(body)}); err != nil {
			return sent, err
		}
		sent = true
	}
	if p := w.sub.Project; p != "" {
		did, err := w.requests(p)
		if err != nil {
			return sent, err
		}
		sent = sent || did
		if n := w.sub.Thread; n > 0 {
			path := "/v1/projects/" + p + "/requests/" + strconv.Itoa(n)
			event := map[string]any{"type": "thread", "project": p, "number": n}
			body, code := w.call(path)
			switch {
			case code == http.StatusOK:
				event["thread"] = json.RawMessage(body)
			case code == http.StatusNotFound:
				event["error"] = "not found"
				body = []byte("404")
			default:
				return sent, nil // try again at the next scan
			}
			if !bytes.Equal(body, w.thread) {
				w.thread = body
				if err := w.send(event); err != nil {
					return sent, err
				}
				sent = true
			}
		}
	}
	return sent, nil
}

// requests sends the open project's list: whole the first time, then only
// the rows that changed and the order. Unchanged rows reuse their cached
// latest-run JSON and digest by fileKey in O(1).
func (w *watcher) requests(project string) (bool, error) {
	entries, err := w.store.requestEntries(project)
	if err != nil {
		return false, nil
	}
	rows := make(map[int]string, len(entries))
	order := make([]int, 0, len(entries))
	reset := !w.listed
	var all []json.RawMessage
	if reset {
		all = make([]json.RawMessage, 0, len(entries))
	}
	var changed []json.RawMessage
	nextCache := make(map[int]cachedWatchRow, len(entries))
	for _, entry := range entries {
		number := entry.head.Number
		if number < 1 {
			continue
		}
		cached, hit := w.rowCache[number]
		if !hit || cached.key != entry.key {
			raw := latestRunOnly(json.RawMessage(entry.data))
			cached = cachedWatchRow{
				key:          entry.key,
				latestRunRaw: raw,
				digest:       WatchRowDigest(raw),
			}
		}
		nextCache[number] = cached
		rows[number] = cached.digest
		order = append(order, number)
		if reset {
			all = append(all, cached.latestRunRaw)
		} else if w.rows[number] != cached.digest {
			changed = append(changed, cached.latestRunRaw)
		}
	}
	w.rowCache = nextCache
	same := len(changed) == 0 && len(order) == len(w.order)
	for i := 0; same && i < len(order); i++ {
		same = order[i] == w.order[i]
	}
	if !reset && same {
		return false, nil
	}
	w.rows, w.order, w.listed = rows, order, true
	if reset {
		return true, w.send(map[string]any{"type": "requests", "project": project, "reset": true, "requests": all})
	}
	if changed == nil {
		changed = []json.RawMessage{}
	}
	return true, w.send(map[string]any{"type": "requests", "project": project, "order": order, "changed": changed})
}

// get reads one board API path the way board-call does.
func (w *watcher) get(path string) ([]byte, bool) {
	body, code := w.call(path)
	return body, code == http.StatusOK
}

func (w *watcher) call(path string) ([]byte, int) {
	r := httptest.NewRequest(http.MethodGet, "http://board.fennec"+path, nil)
	rec := httptest.NewRecorder()
	if w.handler == nil {
		w.handler = w.store.Handler()
	}
	w.handler.ServeHTTP(rec, r)
	return bytes.TrimSpace(rec.Body.Bytes()), rec.Code
}

func (w *watcher) send(event any) error {
	line, err := json.Marshal(event)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := w.out.Write(append(line, '\n')); err != nil {
		return err
	}
	if f, ok := w.out.(interface{ Flush() error }); ok {
		return f.Flush()
	}
	return nil
}
