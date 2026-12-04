package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"fennec/internal/ingestion"
)

// Ingestions (FEN-334). Each project keeps, beside its channel, what its
// ingestions are doing: their health as the supervisor judges it, and a feed
// of events (a patrol finding, what the owner agent did about it, a health
// change). The desktop's Ingestions tab shows it; the channel only gets
// what the person needs to see, written by the owner agent.
//
// Findings reach the owner agent as quiet messages in the channel
// (MainMessage.Quiet): they wake it like a thread event does, but clients
// never see them (MainChannel.Visible).

// IngestionEvent is one line of a project's Ingestions feed.
type IngestionEvent struct {
	ID int       `json:"id"`
	At time.Time `json:"at"`
	// Ingestion names the source, e.g. "board-patrol".
	Ingestion string `json:"ingestion"`
	// Kind is "finding" (something abnormal was seen), "action" (what the
	// owner agent did about it), "health" (the ingestion's own health
	// changed) or "review" (the review list was posted).
	Kind   string `json:"kind"`
	Ref    string `json:"ref,omitempty"`
	Number int    `json:"number,omitempty"`
	Text   string `json:"text"`
	// Health is the new health, for a health event; From the one before.
	Health string `json:"health,omitempty"`
	From   string `json:"from,omitempty"`
	// Structured parts, so clients can word the event in the person's
	// language (Text is the English fallback): Code is the finding (stuck,
	// gone, permission, looping, conflict) or review_list; Minutes and Count
	// its numbers; Other the other thread of a conflict; Verb what the owner
	// agent (or the person) did: follow_up, retry, done, reopen, answer,
	// note, restart, probe; Detail its words.
	Code    string `json:"code,omitempty"`
	Minutes int    `json:"minutes,omitempty"`
	Count   int    `json:"count,omitempty"`
	Other   string `json:"other,omitempty"`
	Verb    string `json:"verb,omitempty"`
	Detail  string `json:"detail,omitempty"`
	// Until is the end time a "retired" event's watcher reached; clients
	// format it in the person's time zone (FEN-467).
	Until *time.Time `json:"until,omitempty"`
}

// IngestionRequest is the person asking for a restart or a probe from a
// client (FEN-334). The board API runs in another process than the
// supervisor, so the request waits in the feed until the thread service
// takes it (TakeIngestionRequests).
type IngestionRequest struct {
	Name   string    `json:"name"`
	Action string    `json:"action"` // restart or probe
	At     time.Time `json:"at"`
}

// IngestionKinds of events.
const (
	IngestionFinding = "finding"
	IngestionAction  = "action"
	IngestionHealth  = "health"
	IngestionReview  = "review"
)

// IngestionFeed is a project's ingestions and their events, oldest first.
type IngestionFeed struct {
	Ingestions []ingestion.Status `json:"ingestions"`
	Events     []IngestionEvent   `json:"events"`
	Next       int                `json:"next"`
	// Notified is the patrol's dedup memory: a key per thread with an open
	// finding (thread, status, last activity), so an unchanged finding is
	// not reported again. Not for clients.
	Notified map[string]string `json:"notified,omitempty"`
	// Requests wait for the thread service. Not for clients.
	Requests []IngestionRequest `json:"requests,omitempty"`
}

// ingestionKeep is how many events a project's feed keeps.
const ingestionKeep = 300

func (s Store) ingestionsPath(project string) string {
	return filepath.Join(s.MainDir(project), "ingestions.json")
}

func (s Store) ingestionsLock(project string) (func(), error) {
	dir := s.MainDir(project)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, ".ingestions.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return func() { syscall.Flock(int(file.Fd()), syscall.LOCK_UN); file.Close() }, nil
}

// Ingestions reads a project's feed, as stored (Notified included).
func (s Store) Ingestions(project string) (IngestionFeed, error) {
	var f IngestionFeed
	if err := checkMainProject(project); err != nil {
		return f, err
	}
	err := readJSON(s.ingestionsPath(project), &f)
	if errors.Is(err, ErrNotFound) {
		err = nil
	}
	if f.Ingestions == nil {
		f.Ingestions = []ingestion.Status{}
	}
	if f.Events == nil {
		f.Events = []IngestionEvent{}
	}
	if f.Next < 1 {
		f.Next = 1
	}
	return f, err
}

// ForClients drops what only the patrol uses.
func (f IngestionFeed) ForClients() IngestionFeed {
	f.Notified = nil
	f.Requests = nil
	return f
}

func (s Store) changeIngestions(project string, change func(*IngestionFeed) error) (IngestionFeed, error) {
	if err := checkMainProject(project); err != nil {
		return IngestionFeed{}, err
	}
	unlock, err := s.ingestionsLock(project)
	if err != nil {
		return IngestionFeed{}, err
	}
	defer unlock()
	f, err := s.Ingestions(project)
	if err != nil {
		return f, err
	}
	if err = change(&f); err != nil {
		return f, err
	}
	if len(f.Events) > ingestionKeep {
		f.Events = append([]IngestionEvent(nil), f.Events[len(f.Events)-ingestionKeep:]...)
	}
	if err = writeJSON(s.ingestionsPath(project), f); err != nil {
		return f, err
	}
	notifyChanged()
	return f, nil
}

// AddIngestionEvent appends an event to a project's feed.
func (s Store) AddIngestionEvent(project string, e IngestionEvent) (IngestionEvent, error) {
	e.Text = strings.TrimSpace(e.Text)
	if e.Text == "" || e.Ingestion == "" || e.Kind == "" {
		return e, ErrInvalid
	}
	if len(e.Text) > 2000 {
		e.Text = oneLineText(e.Text, 600)
	}
	_, err := s.changeIngestions(project, func(f *IngestionFeed) error {
		e.ID = f.Next
		f.Next++
		if e.At.IsZero() {
			e.At = s.now()
		}
		f.Events = append(f.Events, e)
		return nil
	})
	return e, err
}

// SetIngestionStatus stores an ingestion's status as the supervisor last
// judged it.
func (s Store) SetIngestionStatus(project string, st ingestion.Status) error {
	_, err := s.changeIngestions(project, func(f *IngestionFeed) error {
		for i := range f.Ingestions {
			if f.Ingestions[i].Name == st.Name {
				st.Runs = mergeRuns(f.Ingestions[i].Runs, st.Runs)
				if st.Last == nil && len(st.Runs) > 0 {
					last := st.Runs[len(st.Runs)-1]
					st.Last = &last
				}
				f.Ingestions[i] = st
				return nil
			}
		}
		f.Ingestions = append(f.Ingestions, st)
		sort.Slice(f.Ingestions, func(i, j int) bool { return f.Ingestions[i].Name < f.Ingestions[j].Name })
		return nil
	})
	return err
}

// ingestionRunsKept is how many runs a stored status keeps.
const ingestionRunsKept = 20

// mergeRuns is the runs stored before and the supervisor's, oldest first,
// the latest ingestionRunsKept. The supervisor keeps its runs in memory, so
// after the thread service restarts (every deploy) it only has the runs
// since; the stored ones stay (FEN-466: 11 checks showed as one).
func mergeRuns(stored, now []ingestion.Heartbeat) []ingestion.Heartbeat {
	// By the instant: a time read back from JSON has no monotonic clock
	// and may have another location than the same time in memory.
	seen := map[int64]bool{}
	var out []ingestion.Heartbeat
	for _, list := range [][]ingestion.Heartbeat{stored, now} {
		for _, b := range list {
			if b.At.IsZero() || seen[b.At.UnixNano()] {
				continue
			}
			seen[b.At.UnixNano()] = true
			out = append(out, b)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	if n := len(out); n > ingestionRunsKept {
		out = out[n-ingestionRunsKept:]
	}
	return out
}

// DedupFindings takes the patrol's open findings, keyed by thread with their
// dedup key (thread, status, last activity), and returns the threads whose
// finding is new or changed since the last call. Threads no longer listed
// are forgotten, so the same trouble coming back later is reported again.
func (s Store) DedupFindings(project string, current map[string]string) ([]string, error) {
	var fresh []string
	_, err := s.changeIngestions(project, func(f *IngestionFeed) error {
		for thread, key := range current {
			if f.Notified[thread] != key {
				fresh = append(fresh, thread)
			}
		}
		f.Notified = current
		if len(f.Notified) == 0 {
			f.Notified = nil
		}
		return nil
	})
	sort.Strings(fresh)
	return fresh, err
}

// OwnerWake says why an ingestion woke the owner agent; it rides on a quiet
// channel message, whose Body has the details for the agent.
type OwnerWake struct {
	Demand    bool   `json:"demand,omitempty"`
	Ingestion string `json:"ingestion"`
	// Kind: "stuck", "gone", "permission", "looping", "conflict" (patrol
	// findings about a running thread) or "health" (the ingestion itself is
	// down or suspicious).
	Kind   string `json:"kind"`
	Ref    string `json:"ref,omitempty"`
	Number int    `json:"number,omitempty"`
	// Finding is the short form shown in the Ingestions feed, e.g.
	// "stuck 12 min"; the owner agent's action is appended to it.
	Finding string `json:"finding"`
	// The finding's numbers, for the Ingestions feed (IngestionEvent).
	Minutes     int      `json:"minutes,omitempty"`
	Count       int      `json:"count,omitempty"`
	Other       string   `json:"other,omitempty"`
	Connections []string `json:"connections,omitempty"`
	// FEN-442: the version of the watcher's logic that found it, and the
	// command still running in the thread's session then ("" for none),
	// so what the finding leads to can be judged later.
	Version int    `json:"version,omitempty"`
	Running string `json:"running,omitempty"`
	// Hush: the person has found this watcher's work unhelpful lately
	// (its weight is low): act if needed, but post no reply about it of
	// your own; the watcher review sums it up (FEN-442).
	Hush bool `json:"hush,omitempty"`
}

// WakeOwner hands a project's owner agent an ingestion finding: a quiet
// message in its channel that starts a run like a thread event does, but
// that the person never sees.
func (s Store) WakeOwner(project string, w OwnerWake, body string) (MainMessage, error) {
	return s.WakeOwnerWith(project, w, body, nil)
}

// WakeOwnerWith is WakeOwner with files on the message (FEN-711: what a
// routine fetched, such as a Discord message's attachments): the owner
// agent sees its images and can post them by ID. They must already be in
// the store (ImportExternalFile).
func (s Store) WakeOwnerWith(project string, w OwnerWake, body string, attachments []Attachment) (MainMessage, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return MainMessage{}, ErrInvalid
	}
	// FEN-442: a down-weighted watcher wakes the owner agent hushed, less
	// often, or not at all (held: no message, no error).
	if weighed(w) {
		deliver, hush := s.wakeGate(project, w.Ingestion)
		if !deliver {
			return MainMessage{}, nil
		}
		w.Hush = hush
	}
	if len(body) > MainMaxBody {
		cut := MainMaxBody - 3
		for cut > 0 && !utf8RuneStart(body[cut]) {
			cut--
		}
		body = body[:cut] + "…"
	}
	var m MainMessage
	_, err := s.changeMain(project, func(c *MainChannel) error {
		m = MainMessage{ID: c.Next, Author: MainEventAuthor, System: true, Quiet: true, Wake: &w, Body: body, Attachments: attachments, At: s.now()}
		c.Next++
		c.Messages = append(c.Messages, m)
		return nil
	})
	if err == nil {
		// FEN-442: every wake counts in the watcher's ledger.
		if e := s.LedgerFired(project, w.Ingestion); e != nil {
			log.Printf("watcher ledger %s/%s: %v", project, w.Ingestion, e)
		}
	}
	return m, err
}

// Visible is the channel as people see it: without the quiet messages that
// only wake the owner agent, routine thread events (#570, #572), and
// consecutive duplicate thread status events (FEN-548).
func (c MainChannel) Visible() MainChannel {
	shown := make([]MainMessage, 0, len(c.Messages))
	for _, m := range c.Messages {
		if m.Quiet {
			continue
		}
		if m.System && m.Event != nil && m.Event.Trigger != "" {
			continue
		}
		if message, visible := visibleMainMessage(m); visible {
			shown = append(shown, message)
		}
	}
	c.Messages = collapseConsecutiveThreadEvents(shown)
	return c
}

// VisibleMain is Visible with historical routine-opened thread events filtered
// out by checking each event's request trigger (FEN-548).
func (s Store) VisibleMain(project string, c MainChannel) MainChannel {
	c = c.Visible()
	checked := map[int]bool{}
	shown := make([]MainMessage, 0, len(c.Messages))
	for _, m := range c.Messages {
		if m.System && m.Event != nil && m.Event.Number > 0 {
			isTrigger, ok := checked[m.Event.Number]
			if !ok {
				if req, err := s.Request(project, m.Event.Number); err == nil {
					isTrigger = req.Trigger != ""
				}
				checked[m.Event.Number] = isTrigger
			}
			if isTrigger {
				continue
			}
		}
		shown = append(shown, m)
	}
	c.Messages = collapseConsecutiveThreadEvents(shown)
	return c
}

// VisibleMainPage returns the same result as s.VisibleMain(project, c).Page(before, limit),
// but for the newest page (before == 0) scans backwards and stops once limit+1
// visible messages are found so it avoids reading historical request files for
// older messages that will be sliced away (FEN-582).
func (s Store) VisibleMainPage(project string, c MainChannel, before, limit int) MainChannel {
	if before > 0 {
		return s.VisibleMain(project, c).Page(before, limit)
	}
	limit = max(1, min(limit, MainPageMax))
	checked := map[int]bool{}
	seenInRun := map[int]bool{}
	rev := make([]MainMessage, 0, limit+1)
	for i := len(c.Messages) - 1; i >= 0; i-- {
		m := c.Messages[i]
		if m.Quiet {
			continue
		}
		if m.System && m.Event != nil && m.Event.Trigger != "" {
			continue
		}
		msg, visible := visibleMainMessage(m)
		if !visible {
			continue
		}
		if msg.System && msg.Event != nil && msg.Event.Number > 0 {
			isTrigger, ok := checked[msg.Event.Number]
			if !ok {
				if req, err := s.Request(project, msg.Event.Number); err == nil {
					isTrigger = req.Trigger != ""
				}
				checked[msg.Event.Number] = isTrigger
			}
			if isTrigger {
				continue
			}
			if seenInRun[msg.Event.Number] {
				continue
			}
			seenInRun[msg.Event.Number] = true
		} else {
			clear(seenInRun)
		}
		rev = append(rev, msg)
		if len(rev) > limit {
			break
		}
	}
	c.Older = len(rev) > limit
	if c.Older {
		rev = rev[:limit]
	}
	for l, r := 0, len(rev)-1; l < r; l, r = l+1, r-1 {
		rev[l], rev[r] = rev[r], rev[l]
	}
	c.Messages = rev
	c.Ends = nil
	return c
}

// VisibleMainAfter filters only the messages returned by c.After(after) so
// empty or small delta reads avoid reading historical request files (FEN-582).
func (s Store) VisibleMainAfter(project string, c MainChannel, after int) MainChannel {
	if after <= 0 {
		return s.VisibleMain(project, c)
	}
	return s.VisibleMain(project, c.After(after))
}

// AttachMain adds images to a message already in the channel: an owner
// agent's reply showing a thread's screenshots (FEN-334). Each image must
// already be on this computer.
func (s Store) AttachMain(project string, id int, images []Attachment) error {
	valid, err := s.validateAttachments(images)
	if err != nil {
		return err
	}
	_, err = s.changeMain(project, func(c *MainChannel) error {
		for i := range c.Messages {
			if c.Messages[i].ID == id {
				c.Messages[i].Attachments = append(c.Messages[i].Attachments, valid...)
				return nil
			}
		}
		return ErrNotFound
	})
	return err
}

// RequestIngestion queues a restart or probe of one of a project's
// ingestions for the thread service.
func (s Store) RequestIngestion(project, name, action string) error {
	if action != "restart" && action != "probe" && action != "resume" {
		return ErrInvalid
	}
	_, err := s.changeIngestions(project, func(f *IngestionFeed) error {
		for _, st := range f.Ingestions {
			if st.Name == name {
				f.Requests = append(f.Requests, IngestionRequest{Name: name, Action: action, At: s.now()})
				return nil
			}
		}
		return ErrNotFound
	})
	return err
}

// TakeIngestionRequests hands the waiting requests to the thread service.
func (s Store) TakeIngestionRequests(project string) ([]IngestionRequest, error) {
	f, err := s.Ingestions(project)
	if err != nil || len(f.Requests) == 0 {
		return nil, err
	}
	var taken []IngestionRequest
	_, err = s.changeIngestions(project, func(f *IngestionFeed) error {
		taken, f.Requests = f.Requests, nil
		return nil
	})
	return taken, err
}

// IngestionList is what the Ingestions tab lists (FEN-334): each
// ingestion's health and last run only, as the supervisor last stored it.
// Nothing is probed or checked to answer it; logs, runs and events come
// with IngestionDetail when one is opened.
type IngestionList struct {
	Integrations []MonitorIntegration `json:"integrations,omitempty"`
	Ingestions   []ingestion.Status   `json:"ingestions"`
	// Caught is each ingestion's latest finding and what was done about it
	// (FEN-388), so its card can say "FEN-362 was stuck; sent a follow-up"
	// without reading the whole feed. Absent when it never found anything.
	Caught map[string]IngestionCatch `json:"caught,omitempty"`
	// Ledger is each watcher's counts (FEN-442): how often it woke the
	// owner agent, how often that led somewhere, and the person's answers
	// to proposals about it.
	Ledger map[string]WatcherLedger `json:"ledger,omitempty"`
	// Faces is how each declared watcher shows in the list (FEN-445): what
	// it watches in plain words, and the icon the owner agent drew.
	// Built-in ones (board patrol) are worded and drawn by the clients.
	Faces map[string]WatcherFace `json:"faces,omitempty"`
}

type IngestionRow struct {
	Builtin bool             `json:"builtin"`
	Name    string           `json:"name"`
	Title   string           `json:"title"`
	Health  ingestion.Health `json:"health"`
}

type IngestionSummary struct {
	Integrations []MonitorIntegration      `json:"integrations,omitempty"`
	Ingestions   []IngestionRow            `json:"ingestions"`
	Caught       map[string]IngestionCatch `json:"caught,omitempty"`
	Faces        map[string]WatcherFace    `json:"faces,omitempty"`
}

func (l IngestionList) Summary() IngestionSummary {
	out := IngestionSummary{
		Integrations: l.Integrations,
		Ingestions:   make([]IngestionRow, 0, len(l.Ingestions)),
		Faces:        l.Faces,
	}
	for _, status := range l.Ingestions {
		out.Ingestions = append(out.Ingestions, IngestionRow{
			Builtin: status.Builtin, Name: status.Name, Title: status.Title, Health: status.Health,
		})
	}
	if len(l.Caught) > 0 {
		out.Caught = make(map[string]IngestionCatch, len(l.Caught))
		for name, caught := range l.Caught {
			mark := IngestionCatch{Finding: IngestionEvent{ID: caught.Finding.ID}}
			if caught.Action != nil {
				mark.Action = &IngestionEvent{ID: caught.Action.ID}
			}
			out.Caught[name] = mark
		}
	}
	return out
}

// WatcherFace is a declared watcher's description and icon for its row.
type WatcherFace struct {
	Service      string `json:"service,omitempty"`
	ServiceTitle string `json:"service_title,omitempty"`
	What         string `json:"what,omitempty"`
	Icon         string `json:"icon,omitempty"`
	// State is the declaration's (active, retired, …): the detail page
	// offers Stop only while it is active (FEN-456).
	State string `json:"state,omitempty"`
	// Script is what the trigger runs, shown read-only under the detail
	// page's "View implementation" (FEN-456): today a command trigger's
	// command; FEN-458's script triggers put their source here.
	Script string `json:"script,omitempty"`
	// Connection and ConnectionNote report an external service's connection
	// state (connected, reauth, disconnected, error) when applicable (FEN-555).
	Connection     string `json:"connection,omitempty"`
	ConnectionNote string `json:"connection_note,omitempty"`
	// Events is "not_applicable" when the integration has no event push (FEN-882).
	Events string `json:"events,omitempty"`
	// ConnectionParts: which parts work and which await login (FEN-689).
	ConnectionParts []ConnectionPart `json:"connection_parts,omitempty"`
}

// scriptFaceMax bounds a script shown in the list (prefetched every few
// seconds); a longer one is cut, and the owner agent's action=show has it all.
const scriptFaceMax = 8 << 10

// scriptFace is a script trigger's source as the detail page shows it: the
// command that starts it, then each file under its name (FEN-458).
func scriptFace(src WatchSource) string {
	var b strings.Builder
	if src.Run != "" {
		b.WriteString("$ " + src.Run + "\n")
	}
	for _, n := range src.FileNames() {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "# %s\n%s\n", n, strings.TrimRight(src.Files[n], "\n"))
	}
	out := strings.TrimRight(b.String(), "\n")
	if len(out) > scriptFaceMax {
		cut := scriptFaceMax
		for cut > 0 && !utf8.RuneStart(out[cut]) {
			cut--
		}
		out = out[:cut] + "\n…"
	}
	return out
}

// WithFaces adds the declared watchers' descriptions and icons.
func (l IngestionList) WithFaces(f WatcherFile) IngestionList {
	return l.withFaces(f, true)
}

func (l IngestionList) withFaces(f WatcherFile, scripts bool) IngestionList {
	return l.withFacesAndTools(f, scripts, nil)
}

func (l IngestionList) withFacesAndTools(f WatcherFile, scripts bool, localTools map[string][]string) IngestionList {
	for index, st := range l.Ingestions {
		w := f.Find(st.Name)
		l.Ingestions[index].Builtin = w == nil
		if w == nil {
			continue
		}
		if l.Faces == nil {
			l.Faces = map[string]WatcherFace{}
		}
		// Rebuilt on the way out, so a drawing stored under an older house
		// style (FEN-445: stroke 2.25) shows in today's.
		icon, err := SanitizeWatcherIcon(w.Icon)
		if err != nil {
			icon = ""
		}
		service, serviceTitle := monitorService(*w)
		face := WatcherFace{Service: service, ServiceTitle: serviceTitle, What: w.What, Icon: icon, State: w.State, Connection: w.Connection, ConnectionNote: w.ConnectionNote, Events: w.Events, ConnectionParts: w.ConnectionParts}
		if scripts {
			switch w.Watch.Kind {
			case WatchCommand:
				face.Script = w.Watch.Run
			case WatchScript:
				face.Script = scriptFace(w.Watch)
			}
		}
		l.Faces[st.Name] = face
	}
	return l.groupIntegrationsWithTools(localTools)
}

// Declared makes the feed follow the project's declared watchers
// (FEN-457). The supervisor learns of a new watcher at its minute sync and
// used to store it only after a first check, which may be hours away
// (`first`), so the Triggers tab missed a trigger the channel had just
// announced. Now an active watcher with no stored status yet is listed at
// once as starting, with its first check time; and a stopped or retired
// one leaves at once instead of keeping its last stored status forever.
// Built-in ingestions (board patrol, reviews) are not declared and stay.
func (f IngestionFeed) Declared(project string, w WatcherFile) IngestionFeed {
	active := map[string]Watcher{}
	gone := map[string]bool{}
	for _, r := range w.Rejected {
		gone[r.Name] = true
	}
	for _, d := range w.Watchers {
		if d.State == WatcherActive {
			active[d.Name] = d
		} else {
			gone[d.Name] = true
		}
	}
	out := make([]ingestion.Status, 0, len(f.Ingestions)+len(active))
	for _, st := range f.Ingestions {
		d, ok := active[st.Name]
		if !ok {
			if !gone[st.Name] {
				out = append(out, st)
			}
			continue
		}
		// A status from before this watcher was activated belongs to an
		// earlier one under the same name.
		if d.Activated != nil && st.Since.Before(*d.Activated) {
			continue
		}
		if st.Next.IsZero() {
			st.Next = d.NextCheck()
		}
		out = append(out, st)
		delete(active, st.Name)
	}
	for _, d := range active {
		st := ingestion.Status{Name: d.Name, Project: project, Title: d.Title, Cadence: d.Every.D(),
			Health: ingestion.Starting, Next: d.NextCheck()}
		if st.Title == "" {
			st.Title = d.Name
		}
		if d.Activated != nil {
			st.Since = *d.Activated
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	f.Ingestions = out
	return f
}

func (f IngestionFeed) WithRetired(project string, declarations WatcherFile, stored IngestionFeed) IngestionFeed {
	for _, declaration := range declarations.Watchers {
		if declaration.State != WatcherRetired {
			continue
		}
		status := ingestion.Status{Name: declaration.Name, Project: project, Title: declaration.Title}
		for _, previous := range stored.Ingestions {
			if previous.Name == declaration.Name {
				status = previous
				break
			}
		}
		f.Ingestions = append(f.Ingestions, status)
	}
	sort.SliceStable(f.Ingestions, func(left, right int) bool { return f.Ingestions[left].Name < f.Ingestions[right].Name })
	return f
}

// IngestionCatch is a finding and the owner agent's action on the same
// thread and finding right after it, if any.
type IngestionCatch struct {
	Finding IngestionEvent  `json:"finding"`
	Action  *IngestionEvent `json:"action,omitempty"`
}

// catchWindow is how long after a finding an action on the same thread and
// finding still counts as its answer (the desktop merges rows the same way).
const catchWindow = 30 * time.Minute

// List is the feed cut down to IngestionList.
func (f IngestionFeed) List() IngestionList {
	out := IngestionList{Ingestions: make([]ingestion.Status, 0, len(f.Ingestions))}
	for _, st := range f.Ingestions {
		st.Logs, st.Runs, st.Output = nil, nil, ""
		if st.Name == DemandReviewName {
			continue
		}
		out.Ingestions = append(out.Ingestions, st)
		if c, ok := f.latestCatch(st.Name); ok {
			if out.Caught == nil {
				out.Caught = map[string]IngestionCatch{}
			}
			out.Caught[st.Name] = c
		}
	}
	return out
}

// latestCatch is an ingestion's newest finding, with the first owner agent
// action about the same thread and finding within catchWindow after it.
func (f IngestionFeed) latestCatch(name string) (IngestionCatch, bool) {
	for i := len(f.Events) - 1; i >= 0; i-- {
		e := f.Events[i]
		if e.Ingestion != name || e.Kind != IngestionFinding {
			continue
		}
		c := IngestionCatch{Finding: e}
		for _, a := range f.Events[i+1:] {
			if a.Kind == IngestionAction && a.Ref == e.Ref && a.Code == e.Code && !a.At.Before(e.At) && a.At.Sub(e.At) <= catchWindow {
				c.Action = &a
				break
			}
		}
		return c, true
	}
	return IngestionCatch{}, false
}

// IngestionDetail is one ingestion with its events, newest page first
// (the events before an id, at most a limit; More says older ones exist).
type IngestionDetail struct {
	Face   *WatcherFace     `json:"face,omitempty"`
	Status ingestion.Status `json:"status"`
	Events []IngestionEvent `json:"events"`
	More   bool             `json:"more"`
	// Ledger is its counts and, for the watcher review, Reviews its latest
	// reviews, newest first (FEN-442).
	Ledger  *WatcherLedger  `json:"ledger,omitempty"`
	Reviews []WatcherReview `json:"reviews,omitempty"`
	// Logic is its versioned logic and what its actions led to, when it
	// has any (FEN-442).
	Logic *LogicSummary `json:"logic,omitempty"`
}

// LogicSummary is a watcher's logic in force and its outcomes per version.
type LogicSummary struct {
	Active   int                  `json:"active"`
	Describe string               `json:"describe,omitempty"`
	Tally    map[int]VersionTally `json:"tally,omitempty"`
}

// WithLogic adds the watcher's logic and outcomes.
func (d IngestionDetail) WithLogic(f WatcherLogicFile) IngestionDetail {
	tally := f.Tally(d.Status.Name)
	h := f.Logic[d.Status.Name]
	if h == nil && len(tally) == 0 {
		return d
	}
	sum := &LogicSummary{Active: 1, Tally: tally}
	if h != nil {
		sum.Active = h.Active
		if v, ok := h.ActiveLogic(); ok {
			var l PatrolLogic
			if json.Unmarshal(v.Logic, &l) == nil {
				sum.Describe = l.Describe()
			}
		}
	} else if d.Status.Name == "board-patrol" {
		sum.Describe = DefaultPatrolLogic.Describe()
	}
	d.Logic = sum
	return d
}

// WithLedger adds the watchers' counts from a project's ledger.
func (l IngestionList) WithLedger(b WatcherBook) IngestionList {
	for _, st := range l.Ingestions {
		if e := b.Ledger[st.Name]; e != nil {
			if l.Ledger == nil {
				l.Ledger = map[string]WatcherLedger{}
			}
			l.Ledger[st.Name] = routineLedger(st.Name, *e, b)
		}
	}
	return l
}

// detailReviews is how many reviews the watcher review's modal gets.
const detailReviews = 20

// WithLedger adds the watcher's counts and, for the watcher review, its
// latest reviews.
func (d IngestionDetail) WithLedger(b WatcherBook) IngestionDetail {
	if e := b.Ledger[d.Status.Name]; e != nil {
		c := routineLedger(d.Status.Name, *e, b)
		d.Ledger = &c
	}
	if d.Status.Name == WatcherReviewName {
		for i := len(b.Reviews) - 1; i >= 0 && len(d.Reviews) < detailReviews; i-- {
			d.Reviews = append(d.Reviews, b.Reviews[i])
		}
	}
	return d
}

func routineLedger(name string, ledger WatcherLedger, book WatcherBook) WatcherLedger {
	if name == AgendaName && book.Agenda != nil {
		acted := 0
		for _, session := range book.Agenda.Sessions {
			if session.Outcome == "acted" {
				acted++
			}
		}
		ledger.Acted = max(ledger.Acted, acted)
	}
	return ledger
}

// ingestionPage is how many events a page of IngestionDetail holds.
const ingestionPage = 100

// Detail is one ingestion of the feed with its events: its own and, for the
// board patrol, the owner agent's actions and review lists, oldest first;
// before > 0 keeps only those with a smaller id.
func (f IngestionFeed) Detail(name string, before, limit int) (IngestionDetail, error) {
	var d IngestionDetail
	found := false
	for _, st := range f.Ingestions {
		if st.Name == name {
			d.Status, found = st, true
		}
	}
	if !found {
		return d, ErrNotFound
	}
	if limit <= 0 || limit > ingestionPage {
		limit = ingestionPage
	}
	var mine []IngestionEvent
	for _, e := range f.Events {
		if (e.Ingestion == name || (name == AgendaName && e.Ingestion == DemandReviewName) || (name == "board-patrol" && e.Ingestion == "owner-agent")) && (before <= 0 || e.ID < before) {
			mine = append(mine, e)
		}
	}
	if len(mine) > limit {
		mine, d.More = mine[len(mine)-limit:], true
	}
	d.Events = mine
	if d.Events == nil {
		d.Events = []IngestionEvent{}
	}
	return d, nil
}
