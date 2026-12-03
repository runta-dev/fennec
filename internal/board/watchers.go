package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// Watchers (FEN-441). A watcher is one of the owner agent's own ingestions:
// a cheap check it asked for (a thread's status, a command's output, a
// timer) that the queue service runs on a cadence and that wakes the owner
// agent when its condition holds, until it retires itself. People see them
// as watchers, beside the board patrol.
//
// Each watcher is one declaration (Watcher): what it watches, how often it
// checks, when it wakes the owner agent, and when it retires. Since #494
// (FEN-441 follow-up) the owner agent creates one at once: a restrained
// notice in the channel (MainMessage.Proposal, state "started") says what
// it watches and why. The person stops it from the Triggers tab, in its
// detail page (StopWatcher; FEN-456 took the one-tap Stop off the notice,
// people tapped it by accident). Stopping it, like
// rejecting a card, is kept with the person's reason, written to the
// project's knowledge so the same watcher isn't started again, and
// recorded as negative feedback in the watcher ledger (LedgerFeedback),
// where FEN-442 weighs watchers by the person's feedback. Changing what a
// watcher does, its logic, or retiring it still go through a proposal card
// the person approves or rejects with one click.
//
// Declarations live in main/projects/<id>/watchers.json on the cloud, next
// to the channel. The format is meant to grow: Stats holds per-watcher
// numbers for the watcher ledger, and Ext keeps fields a later version
// adds, so an older binary rewriting the file does not drop them.

// Watch kinds.
const (
	// WatchThread looks at one thread's status.
	WatchThread = "thread"
	// WatchCommand runs a shell command on the cloud computer; its last
	// output line is an item count, as for ingestion.Command.
	WatchCommand = "command"
	// WatchTimer looks at nothing: each check is due, e.g. "look at FEN-12
	// again in 24 h".
	WatchTimer = "timer"
	// WatchScript (FEN-458) is any process that monitors something: a bash
	// one-liner, a node or python script, a go or rust binary; checked once
	// and exiting, or running for good (tailing a log, a websocket). The
	// condition lives in the script: it fires by printing a line (see
	// TriggerProtocol). thread, timer and command stay for older
	// declarations.
	WatchScript = "script"
)

// TriggerProtocol is how a script trigger talks to Fennec, for the owner
// agent's tool and the docs. Each stdout line is read as it comes.
const TriggerProtocol = `A script trigger talks to Fennec through its standard output, one line at a time; every other line (and stderr) is only its log.
- FIRE <summary>: wakes you now with that one line.
- Or a JSON object on one line: {"fire": "<summary>", "detail": "<more text>", "link": "<url>", "ref": "<thread, e.g. FEN-12>", "key": "<id of what fired>", "failures": ["<one failure per item>"], "data": {…}}. Only fire is required. key: the same key never fires twice in a row of recent fires (print the failing run's id and polling again stays quiet). failures: for a standing fix, each item is one failure to fix (a link after a tab is kept beside it); without it the summary is the one failure. data is handed to you as it is (keep it small).
- NEXT <span> (or {"next": "2h"}): after the script exits, start it again in that long (e.g. 30m, 6h); otherwise its every, or 10m.
- RETIRE <why> (or {"retire": "<why>"}): the trigger is done (a one-shot recheck that fired); it stops for good.
A script that exits 0 has finished one check and runs again later; one that keeps running is watched for good; one that exits non-zero has crashed and is restarted after a short backoff (15 s, doubling to 10 min). It runs on the cloud computer in its own folder (its files are there), with FENNEC_TRIGGER (its name), FENNEC_PROJECT, FENNEC_TRIGGER_STATE (a folder kept between runs), FENNEC_TRIGGER_SINCE and FENNEC_TRIGGER_LAST_FIRE (unix seconds, empty before the first fire) set, and fennec-terminal, gh, python3, node and go on its PATH. At most 10 fires an hour are delivered.`

// Wake conditions.
const (
	// WakeEvery wakes the owner agent on every check.
	WakeEvery = "every"
	// WakeChange wakes it when what is watched differs from the last check
	// (a thread's status, a command's output); the first check only
	// records it.
	WakeChange = "change"
	// WakeItems wakes it when a command counts more than zero items.
	WakeItems = "items"
	// WakeStatus wakes it when a thread enters one of Wake.Statuses.
	WakeStatus = "status"
	// WakeFire: a script trigger wakes it when the script fires.
	WakeFire = "fire"
)

// Watcher states.
const (
	WatcherProposed = "proposed"
	WatcherActive   = "active"
	WatcherRetired  = "retired"
	WatcherRejected = "rejected"
)

// Proposal states.
const (
	ProposalPending  = "pending"
	ProposalApproved = "approved"
	ProposalRejected = "rejected"
	// ProposalIgnored: an agenda card the person closed without approving
	// or answering it (FEN-477, #716).
	ProposalIgnored = "ignored"
	// ProposalStarted: a new watcher, started at once (#494); it is stopped
	// from the Triggers tab (FEN-456).
	ProposalStarted = "started"
	// ProposalStopped: the person stopped a started watcher.
	ProposalStopped = "stopped"
	// ProposalAuto: before #494, a low-risk watcher created directly; old
	// cards still carry it.
	ProposalAuto = "auto"
	// ProposalSuperseded: a newer proposal for the same watcher replaced it.
	ProposalSuperseded = "superseded"
)

// Proposal actions.
const (
	ProposeCreate = "create"
	ProposeUpdate = "update"
	ProposeRetire = "retire"
	// ProposeLogic changes how a watcher with versioned logic judges what
	// it sees (FEN-442, watcher_logic.go); the card carries the new logic.
	ProposeLogic = "logic"
)

// Limits.
var (
	// WatcherMinEvery is the shortest cadence a watcher may check at.
	WatcherMinEvery = 5 * time.Minute
	// ScriptMinEvery is the shortest "again after each exit" of a script
	// trigger; one that needs to react faster keeps running instead.
	ScriptMinEvery = time.Minute
)

// MaxWatchers caps a project's active and proposed watchers.
const MaxWatchers = 20

// Span is a duration written for people: "30m", "24h", "7d", "1d12h".
type Span time.Duration

func (d Span) D() time.Duration { return time.Duration(d) }

func (d Span) String() string {
	t := time.Duration(d)
	if t <= 0 {
		return ""
	}
	var b strings.Builder
	if days := t / (24 * time.Hour); days > 0 {
		fmt.Fprintf(&b, "%dd", days)
		t -= days * 24 * time.Hour
	}
	if h := t / time.Hour; h > 0 {
		fmt.Fprintf(&b, "%dh", h)
		t -= h * time.Hour
	}
	if m := t / time.Minute; m > 0 {
		fmt.Fprintf(&b, "%dm", m)
		t -= m * time.Minute
	}
	if t > 0 {
		fmt.Fprintf(&b, "%ds", t/time.Second)
	}
	return b.String()
}

var spanPart = regexp.MustCompile(`^(\d+)(d|h|m|s)`)

// ParseSpan reads "7d", "24h", "1d12h", "90m" (and Go durations).
func ParseSpan(s string) (Span, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return 0, nil
	}
	var total time.Duration
	rest := s
	for rest != "" {
		m := spanPart.FindStringSubmatch(rest)
		if m == nil {
			d, err := time.ParseDuration(s)
			if err != nil || d < 0 {
				return 0, fmt.Errorf("%q is not a duration like 30m, 24h or 7d", s)
			}
			return Span(d), nil
		}
		n, _ := strconv.Atoi(m[1])
		unit := map[string]time.Duration{"d": 24 * time.Hour, "h": time.Hour, "m": time.Minute, "s": time.Second}[m[2]]
		total += time.Duration(n) * unit
		rest = rest[len(m[0]):]
	}
	return Span(total), nil
}

func (d Span) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

func (d *Span) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		var n int64
		if json.Unmarshal(b, &n) != nil {
			return err
		}
		*d = Span(time.Duration(n))
		return nil
	}
	v, err := ParseSpan(s)
	*d = v
	return err
}

// WatchSource is what a watcher looks at.
type WatchSource struct {
	Kind string `json:"kind"`
	// Ref is the thread (thread), e.g. "FEN-12".
	Ref string `json:"ref,omitempty"`
	// Run is the shell command (command), run with sh -c in Dir.
	Run string `json:"run,omitempty"`
	// Probe optionally checks the command's dependencies.
	Probe string `json:"probe,omitempty"`
	Dir   string `json:"dir,omitempty"`
	// Files (script) are the script's source files by name, written to its
	// folder on the cloud computer before it starts; Run starts them (sh -c
	// in that folder), or, empty, the only file is run itself (#! line).
	Files map[string]string `json:"files,omitempty"`
}

// WakeRule is when a watcher wakes the owner agent.
type WakeRule struct {
	On string `json:"on"`
	// Statuses (WakeStatus): thread statuses as people say them (review,
	// done, needs-you, failed, working).
	Statuses []string `json:"statuses,omitempty"`
	// Note is what the owner agent should do when woken; it is given back
	// with every wake.
	Note string `json:"note,omitempty"`
}

// RetireRule is when a watcher retires itself; several may be set, the
// first that holds retires it. A watcher with none runs until retired.
type RetireRule struct {
	// After this long since it became active.
	After Span `json:"after,omitempty"`
	// Until this time.
	Until *time.Time `json:"until,omitempty"`
	// Wakes: after it woke the owner agent this many times.
	Wakes int `json:"wakes,omitempty"`
	// ThreadDone: once its thread is done (thread watchers).
	ThreadDone bool `json:"thread_done,omitempty"`
}

// WatcherStats are a watcher's numbers, kept by the queue service. The
// watcher ledger builds on them.
type WatcherStats struct {
	Checks    int        `json:"checks,omitempty"`
	Wakes     int        `json:"wakes,omitempty"`
	Failures  int        `json:"failures,omitempty"`
	LastCheck *time.Time `json:"last_check,omitempty"`
	LastWake  *time.Time `json:"last_wake,omitempty"`
	LastItems int        `json:"last_items,omitempty"`
	// Seen is what the last check saw (a status, an output's hash), for
	// WakeChange and WakeStatus.
	Seen string `json:"seen,omitempty"`
	// Fixes are the threads a fix watcher filed, per failure (#546).
	Fixes []FixRecord `json:"fixes,omitempty"`
	// Keys are the latest fires' keys of a script trigger (FEN-458), so a
	// polled script reporting the same thing again doesn't fire again.
	Keys []string `json:"keys,omitempty"`
	// Next is when a script that asked for it (NEXT) runs again, kept so a
	// restart of the queue service doesn't run it early.
	Next *time.Time `json:"next,omitempty"`
	// Ext keeps numbers a later version adds.
	Ext map[string]json.RawMessage `json:"ext,omitempty"`
}

// ConnectionPart is one separately connected part of an external service
// (FEN-689): its name for people, in their language, and its state.
type ConnectionPart struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// MaxConnectionParts bounds the parts one status line has to name.
const MaxConnectionParts = 4

var connectionStates = []string{"connected", "reauth", "disconnected", "error"}

// overallConnection is the state that asks the most of the person: a part
// awaiting login makes the whole service need one.
func overallConnection(parts []ConnectionPart) string {
	for _, state := range []string{"reauth", "disconnected", "error"} {
		if slices.ContainsFunc(parts, func(part ConnectionPart) bool { return part.State == state }) {
			return state
		}
	}
	return "connected"
}

// keepConnection makes a whole-service connection change written without
// parts win over the parts it would otherwise be derived from (FEN-689):
// connected marks every part connected; another state drops the split,
// since which part it concerns is unknown.
func keepConnection(before, after *Watcher) {
	if after.Connection == before.Connection || len(after.ConnectionParts) == 0 || !slices.Equal(after.ConnectionParts, before.ConnectionParts) {
		return
	}
	if after.Connection == "connected" {
		parts := slices.Clone(after.ConnectionParts)
		for i := range parts {
			parts[i].State = "connected"
		}
		after.ConnectionParts = parts
		return
	}
	after.ConnectionParts = nil
}

// SetConnection sets a declaration's whole connection state as
// UpdateWatcher would, keeping its parts consistent.
func (w *Watcher) SetConnection(state string) {
	before := *w
	w.Connection = state
	keepConnection(&before, w)
}

// Watcher is one declaration.
type Watcher struct {
	Service      string `json:"service,omitempty"`
	ServiceTitle string `json:"service_title,omitempty"`
	// Name identifies it in the project: lowercase letters, digits, dashes.
	Name string `json:"name"`
	// Title and What are for people, in their language: its name, and what
	// it watches in plain words.
	Title string `json:"title"`
	What  string `json:"what,omitempty"`
	// Icon is the SVG the owner agent drew for it (FEN-445), as
	// SanitizeWatcherIcon rebuilt it; empty shows the default glyph.
	Icon string `json:"icon,omitempty"`
	// Connection is an optional external-service connection state (FEN-555):
	// connected, reauth, disconnected, or error; empty for non-external tasks.
	Connection     string `json:"connection,omitempty"`
	ConnectionNote string `json:"connection_note,omitempty"`
	// ConnectionParts split a service whose parts connect separately
	// (FEN-689), e.g. Discord's bot online while personal DMs await login;
	// Connection is then derived from them.
	ConnectionParts []ConnectionPart `json:"connection_parts,omitempty"`
	Watch           WatchSource      `json:"watch"`
	// Every is how often it checks; First, how long after it becomes active
	// it checks the first time (default: Every).
	Every  Span       `json:"every"`
	First  Span       `json:"first,omitempty"`
	Wake   WakeRule   `json:"wake"`
	Retire RetireRule `json:"retire"`
	// Why the owner agent wants it, and how often it expects to be woken,
	// in the person's words, as the proposal card shows them.
	Why    string `json:"why,omitempty"`
	Expect string `json:"expect,omitempty"`
	// From is the thread this watcher was learned from (#546): a one-off
	// request that will come back, made standing, e.g. "FEN-257" for "fix
	// CI". The notice says so.
	From string `json:"from,omitempty"`
	// Fix makes it a standing fix (#546): when it fires, the queue service
	// files a thread to fix what it saw (fix.go), without waking the owner
	// agent, unless a thread already works on the same failure.
	Fix *FixRule `json:"fix,omitempty"`
	// Focus is the agenda's milestone this trigger measures (FEN-471; its
	// line in Now since FEN-484):
	// it fires when the number moves.
	Focus string `json:"focus,omitempty"`

	State     string     `json:"state"`
	Created   time.Time  `json:"created"`
	Activated *time.Time `json:"activated,omitempty"`
	// Changed is when what it does last changed (created, or a change the
	// person approved): it checks at once then, whatever its schedule
	// said (FEN-458).
	Changed *time.Time `json:"changed,omitempty"`
	Retired *time.Time `json:"retired,omitempty"`
	// RetiredWhy says why it retired: a rule ("after 1 wake"), or the
	// person approving its retirement.
	RetiredWhy string `json:"retired_why,omitempty"`
	// Proposal is the channel message of its latest proposal.
	Proposal int `json:"proposal,omitempty"`
	// Auto: created directly as low-risk, not approved.
	Auto bool `json:"auto,omitempty"`
	// Rev counts changes to the declaration, so the queue service knows
	// when to register it again.
	Rev   int          `json:"rev"`
	Stats WatcherStats `json:"stats"`
	// Ext keeps fields a later version adds.
	Ext map[string]json.RawMessage `json:"ext,omitempty"`
}

// WatcherRejection is a proposal the person turned down.
type WatcherRejection struct {
	Proposal int       `json:"proposal"`
	Action   string    `json:"action"`
	Name     string    `json:"name"`
	Title    string    `json:"title"`
	What     string    `json:"what,omitempty"`
	Watch    string    `json:"watch"`
	Reason   string    `json:"reason,omitempty"`
	By       string    `json:"by,omitempty"`
	At       time.Time `json:"at"`
	// Stopped: the person stopped it after it started (#494), rather than
	// rejecting a proposal.
	Stopped bool `json:"stopped,omitempty"`
}

// WatcherFile is a project's watchers.json.
type WatcherFile struct {
	Watchers []Watcher          `json:"watchers"`
	Rejected []WatcherRejection `json:"rejected,omitempty"`
}

// WatcherProposal is a proposal card's content, on an owner agent's
// message: the message's Body is why, in the person's language.
type WatcherProposal struct {
	Action string `json:"action"`
	// Watcher is the declaration as proposed (for retire, as it stands).
	Watcher Watcher `json:"watcher"`
	State   string  `json:"state"`
	// Decided: who and when, and the reason given for a rejection.
	By     string     `json:"by,omitempty"`
	At     *time.Time `json:"at,omitempty"`
	Reason string     `json:"reason,omitempty"`
	// Logic is the change a logic proposal makes (FEN-442).
	Logic *LogicChange `json:"logic,omitempty"`
	// Demand is a proposed thread (FEN-451, action "request"): what to do,
	// from which evidence; the message Body is the one line of what to do.
	Demand *DemandIdea `json:"demand,omitempty"`
	// Agenda is the weekly agenda card (FEN-471, action "agenda").
	Agenda *AgendaWeek `json:"agenda,omitempty"`
	// Decision is a question for the person about a thread (FEN-545,
	// action "decision"): Approve sends its answer to the thread.
	Decision *Decision `json:"decision,omitempty"`
}

// Find returns the watcher named name.
func (f *WatcherFile) Find(name string) *Watcher {
	for i := range f.Watchers {
		if f.Watchers[i].Name == name {
			return &f.Watchers[i]
		}
	}
	return nil
}

// NextCheck is when the watcher checks next: Every after its last check,
// or First (default Every) after it became active; zero when it never was.
func (w Watcher) NextCheck() time.Time {
	// FEN-458: a change the person approved takes effect at once, whatever
	// the old schedule said (an approved "every 10 min" waited for the old
	// "first in 6 h"). A new script trigger runs at once too; a new older
	// kind keeps its first delay below.
	if w.Changed != nil && (w.Stats.LastCheck == nil || w.Changed.After(*w.Stats.LastCheck)) &&
		(w.Watch.Kind == WatchScript || w.Activated == nil || w.Changed.After(*w.Activated)) {
		return *w.Changed
	}
	// A script that said NEXT.
	if w.Stats.Next != nil {
		return *w.Stats.Next
	}
	if w.Stats.LastCheck != nil {
		return w.Stats.LastCheck.Add(w.Every.D())
	}
	if w.Activated != nil {
		first := w.First.D()
		if first == 0 {
			first = w.Every.D()
		}
		return w.Activated.Add(first)
	}
	return time.Time{}
}

// Active lists the active watchers.
func (f WatcherFile) Active() []Watcher {
	var out []Watcher
	for _, w := range f.Watchers {
		if w.State == WatcherActive {
			out = append(out, w)
		}
	}
	return out
}

var watcherName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// reservedWatcherNames are the built-in ingestions' names.
var reservedWatcherNames = []string{"board-patrol", "owner-agent", "settings"}

// Normalize fills defaults and checks the declaration.
func (w *Watcher) Normalize() error {
	w.Name = strings.TrimSpace(strings.ToLower(w.Name))
	w.Title = strings.TrimSpace(w.Title)
	w.What = strings.TrimSpace(w.What)
	w.Service = strings.ToLower(strings.TrimSpace(w.Service))
	w.ServiceTitle = strings.TrimSpace(w.ServiceTitle)
	if len(w.Service) > 80 || strings.ContainsAny(w.Service, " /\\\n\r\t") {
		return errors.New("service: use a short stable ID without spaces or slashes")
	}
	if utf8.RuneCountInString(w.ServiceTitle) > 80 {
		return errors.New("service_title: at most 80 characters")
	}
	w.Connection = strings.TrimSpace(strings.ToLower(w.Connection))
	w.ConnectionNote = strings.TrimSpace(w.ConnectionNote)
	switch w.Connection {
	case "", "connected", "reauth", "disconnected", "error":
	default:
		return fmt.Errorf("connection: unsupported state %q (connected, reauth, disconnected, error)", w.Connection)
	}
	if utf8.RuneCountInString(w.ConnectionNote) > 300 {
		return errors.New("connection_note: at most 300 characters")
	}
	if len(w.ConnectionParts) > MaxConnectionParts {
		return fmt.Errorf("connection_parts: at most %d", MaxConnectionParts)
	}
	for i := range w.ConnectionParts {
		part := &w.ConnectionParts[i]
		part.Name = strings.TrimSpace(part.Name)
		part.State = strings.TrimSpace(strings.ToLower(part.State))
		if part.Name == "" || utf8.RuneCountInString(part.Name) > 30 {
			return errors.New("connection_parts: each name is a short phrase, at most 30 characters")
		}
		if !slices.Contains(connectionStates, part.State) {
			return fmt.Errorf("connection_parts: unsupported state %q (connected, reauth, disconnected, error)", part.State)
		}
	}
	if len(w.ConnectionParts) > 0 {
		w.Connection = overallConnection(w.ConnectionParts)
	}
	// An icon that doesn't pass is dropped, not an error: the default
	// glyph shows (the owner agent's tool reports why before this).
	if icon, err := SanitizeWatcherIcon(w.Icon); err == nil {
		w.Icon = icon
	} else {
		w.Icon = ""
	}
	w.Watch.Kind = strings.TrimSpace(strings.ToLower(w.Watch.Kind))
	w.Watch.Ref = strings.TrimSpace(w.Watch.Ref)
	w.Watch.Run = strings.TrimSpace(w.Watch.Run)
	w.Watch.Probe = strings.TrimSpace(w.Watch.Probe)
	w.Wake.On = strings.TrimSpace(strings.ToLower(w.Wake.On))
	w.Wake.Note = strings.TrimSpace(w.Wake.Note)
	switch {
	case !watcherName.MatchString(w.Name):
		return errors.New("name: lowercase letters, digits and dashes, at most 48")
	case slices.Contains(reservedWatcherNames, w.Name):
		return fmt.Errorf("name %q is taken by a built-in watcher", w.Name)
	case w.Title == "" || utf8.RuneCountInString(w.Title) > 80:
		return errors.New("title: one short line, at most 80 characters")
	case utf8.RuneCountInString(w.What) > 300 || utf8.RuneCountInString(w.Why) > 2000 || utf8.RuneCountInString(w.Expect) > 120 || utf8.RuneCountInString(w.Wake.Note) > 2000:
		return errors.New("what (300), why (2000), expect (120) or wake.note (2000) is too long")
	}
	switch w.Watch.Kind {
	case WatchThread:
		if w.Watch.Ref == "" {
			return errors.New("watch.ref: the thread, e.g. FEN-12")
		}
		w.Watch.Run, w.Watch.Probe, w.Watch.Dir = "", "", ""
	case WatchCommand:
		if w.Watch.Run == "" || len(w.Watch.Run) > 4000 {
			return errors.New("watch.run: the shell command (at most 4000 bytes)")
		}
		w.Watch.Ref = ""
	case WatchTimer:
		w.Watch = WatchSource{Kind: WatchTimer}
	case WatchScript:
		if err := w.Watch.normalizeScript(); err != nil {
			return err
		}
	default:
		return errors.New("watch.kind is script (or, for older triggers, thread, command or timer)")
	}
	if w.Watch.Files == nil || w.Watch.Kind != WatchScript {
		w.Watch.Files = nil
	}
	switch {
	case w.Watch.Kind == WatchScript:
		// Only a hint: the script may say NEXT, or never exit.
		if w.Every != 0 && w.Every.D() < ScriptMinEvery {
			return fmt.Errorf("every: at least %s", Span(ScriptMinEvery))
		}
	case w.Every.D() < WatcherMinEvery:
		return fmt.Errorf("every: at least %s", Span(WatcherMinEvery))
	}
	if w.First < 0 {
		w.First = 0
	}
	if w.Wake.On == "" {
		w.Wake.On = map[string]string{WatchThread: WakeChange, WatchCommand: WakeItems, WatchTimer: WakeEvery, WatchScript: WakeFire}[w.Watch.Kind]
	}
	if w.Watch.Kind == WatchScript && w.Wake.On != WakeFire {
		return errors.New("a script trigger wakes you when it fires (FIRE); its condition is in the script")
	}
	switch w.Wake.On {
	case WakeFire:
		if w.Watch.Kind != WatchScript {
			return errors.New("wake.on=fire is for script triggers")
		}
	case WakeEvery, WakeChange:
	case WakeItems:
		if w.Watch.Kind != WatchCommand {
			return errors.New("wake.on=items is for command watchers")
		}
	case WakeStatus:
		if w.Watch.Kind != WatchThread {
			return errors.New("wake.on=status is for thread watchers")
		}
		statuses, err := ThreadStatuses(w.Wake.Statuses)
		if err != nil || len(statuses) == 0 {
			return errors.New("wake.statuses: review, done, needs-you, failed, working...")
		}
	default:
		return errors.New("wake.on is every, change, items or status")
	}
	if w.Wake.On != WakeStatus {
		w.Wake.Statuses = nil
	}
	if w.Watch.Kind == WatchTimer && w.Wake.On != WakeEvery {
		return errors.New("a timer wakes on every check (wake.on=every)")
	}
	if w.Retire.Wakes < 0 || w.Retire.After < 0 {
		return errors.New("retire: wakes and after can't be negative")
	}
	if w.Retire.ThreadDone && w.Watch.Kind != WatchThread {
		return errors.New("retire.thread_done is for thread watchers")
	}
	w.From = strings.TrimSpace(w.From)
	if utf8.RuneCountInString(w.From) > 40 {
		return errors.New("from: the thread it was learned from, e.g. FEN-12")
	}
	if w.Fix != nil {
		if err := w.Fix.normalize(); err != nil {
			return err
		}
		if w.Watch.Kind != WatchScript && (w.Watch.Kind != WatchCommand || w.Wake.On != WakeItems) {
			return errors.New("fix is for script triggers (each fire's failures are filed) or command watchers that wake on items")
		}
	}
	return nil
}

// Life is the longest a watcher can live by its own retire rules, from
// when it becomes active, or 0 when nothing bounds it.
func (w Watcher) Life(now time.Time) time.Duration {
	var life time.Duration
	bound := func(d time.Duration) {
		if d > 0 && (life == 0 || d < life) {
			life = d
		}
	}
	bound(w.Retire.After.D())
	if w.Retire.Until != nil {
		bound(max(w.Retire.Until.Sub(now), time.Second))
	}
	// Waking on every check, n wakes take First + (n-1) × Every.
	if w.Retire.Wakes > 0 && (w.Wake.On == WakeEvery || w.Watch.Kind == WatchTimer) {
		first := w.First.D()
		if first == 0 {
			first = w.Every.D()
		}
		bound(first + time.Duration(w.Retire.Wakes-1)*w.Every.D())
	}
	return life
}

// WatchLine says in a few words what a declaration watches, for logs,
// knowledge and the owner agent.
func (w Watcher) WatchLine() string {
	switch w.Watch.Kind {
	case WatchThread:
		return "thread " + w.Watch.Ref
	case WatchCommand:
		return "command `" + oneLine(w.Watch.Run, 200) + "`"
	case WatchScript:
		line := "script"
		if names := w.Watch.FileNames(); len(names) > 0 {
			line += " " + strings.Join(names, ", ")
		}
		if w.Watch.Run != "" {
			line += " run as `" + oneLine(w.Watch.Run, 160) + "`"
		}
		if w.Every > 0 {
			line += ", again " + w.Every.String() + " after each exit"
		}
		return line
	}
	return "timer"
}

// RetireLine says when it retires, for the owner agent; a time is in loc,
// the person's time zone.
func (w Watcher) RetireLine(loc *time.Location) string {
	var parts []string
	if w.Retire.Wakes > 0 {
		parts = append(parts, fmt.Sprintf("after %d wake(s)", w.Retire.Wakes))
	}
	if w.Retire.After > 0 {
		parts = append(parts, "after "+w.Retire.After.String())
	}
	if w.Retire.Until != nil {
		parts = append(parts, "at "+LocalTime(*w.Retire.Until, loc, "2006-01-02 15:04"))
	}
	if w.Retire.ThreadDone {
		parts = append(parts, "when its thread is done")
	}
	if len(parts) == 0 {
		return "never (until retired)"
	}
	return strings.Join(parts, " or ")
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (s Store) watchersPath(project string) string {
	return filepath.Join(s.MainDir(project), "watchers.json")
}

func (s Store) watchersLock(project string) (func(), error) {
	dir := s.MainDir(project)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, ".watchers.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return func() { syscall.Flock(int(file.Fd()), syscall.LOCK_UN); file.Close() }, nil
}

// Watchers reads a project's watchers.
func (s Store) Watchers(project string) (WatcherFile, error) {
	if err := checkMainProject(project); err != nil {
		return WatcherFile{}, err
	}
	var f WatcherFile
	data, err := os.ReadFile(s.watchersPath(project))
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return f, err
	}
	for index := range f.Watchers {
		watcher := &f.Watchers[index]
		if watcher.Service == "" {
			watcher.Service, watcher.ServiceTitle = monitorService(*watcher)
		}
	}
	return f, nil
}

// WatchersStamp changes whenever a project's watchers.json does (size and
// mtime), so the queue service rereads it only then.
func (s Store) WatchersStamp(project string) string {
	info, err := os.Stat(s.watchersPath(project))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d-%d", info.Size(), info.ModTime().UnixNano())
}

func (s Store) changeWatchers(project string, change func(*WatcherFile) error) (WatcherFile, error) {
	if err := checkMainProject(project); err != nil {
		return WatcherFile{}, err
	}
	unlock, err := s.watchersLock(project)
	if err != nil {
		return WatcherFile{}, err
	}
	defer unlock()
	f, err := s.Watchers(project)
	if err != nil {
		return f, err
	}
	if err := change(&f); err != nil {
		return f, err
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return f, err
	}
	return f, writeAtomic(s.watchersPath(project), append(data, '\n'))
}

// writeAtomic writes path through a temporary file and a rename.
func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(0600)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// WatcherSignature is what makes two watchers "the same thing" for
// rejections: its kind and target.
func (w Watcher) signature() string {
	switch w.Watch.Kind {
	case WatchThread:
		return "thread:" + strings.ToUpper(w.Watch.Ref)
	case WatchCommand:
		return "command:" + strings.Join(strings.Fields(w.Watch.Run), " ")
	case WatchScript:
		return "script:" + w.Watch.ScriptHash()
	}
	return "timer:" + w.Name
}

// RejectedLike returns the person's earlier rejection of a proposal like
// this one (same action and target, or same name), if any.
func (f WatcherFile) RejectedLike(action string, w Watcher) *WatcherRejection {
	sig := w.signature()
	for i := len(f.Rejected) - 1; i >= 0; i-- {
		r := f.Rejected[i]
		if r.Action == action && (r.Watch == sig || r.Name == w.Name) {
			return &f.Rejected[i]
		}
	}
	return nil
}

// ProposeWatcher posts a proposal card for the person, as the owner agent's
// message: body is why, in the person's language. For create, w is the full
// declaration; for update, w is the whole new declaration (the caller
// merged it); for retire, only its Name counts. A create needs no approval
// (#494): the watcher starts at once and the message is its notice; the
// person stops it from the Triggers tab (StopWatcher). seen is passed on
// like a reply's (MainReply.Seen).
func (s Store) ProposeWatcher(project, action string, w Watcher, body string, seen int) (MainMessage, error) {
	body = strings.TrimSpace(body)
	if body == "" || len(body) > MainMaxBody || !utf8.ValidString(body) {
		return MainMessage{}, fmt.Errorf("%w: the card needs why, in the person's language", ErrInvalid)
	}
	now := s.now()
	var m MainMessage
	_, err := s.changeWatchers(project, func(f *WatcherFile) error {
		cur := f.Find(w.Name)
		switch action {
		case ProposeCreate:
			if err := w.Normalize(); err != nil {
				return fmt.Errorf("%w: %v", ErrInvalid, err)
			}
			if cur != nil && (cur.State == WatcherActive || cur.State == WatcherProposed) {
				return fmt.Errorf("%w: watcher %q already exists (%s); update or retire it", ErrInvalid, w.Name, cur.State)
			}
			live := 0
			for _, x := range f.Watchers {
				if x.State == WatcherActive || x.State == WatcherProposed {
					live++
				}
			}
			if live >= MaxWatchers {
				return fmt.Errorf("%w: this project already has %d watchers; retire one first", ErrInvalid, live)
			}
		case ProposeUpdate:
			if cur == nil || cur.State != WatcherActive {
				return fmt.Errorf("%w: no active watcher %q", ErrInvalid, w.Name)
			}
			if err := w.Normalize(); err != nil {
				return fmt.Errorf("%w: %v", ErrInvalid, err)
			}
		case ProposeRetire:
			if cur == nil || cur.State != WatcherActive {
				return fmt.Errorf("%w: no active watcher %q", ErrInvalid, w.Name)
			}
			w = *cur
		default:
			return fmt.Errorf("%w: action is create, update or retire", ErrInvalid)
		}
		w.Created, w.Stats, w.State = now, WatcherStats{}, WatcherProposed
		if cur != nil && action != ProposeCreate {
			w.Created, w.Stats, w.Activated, w.Rev, w.Auto, w.Ext = cur.Created, cur.Stats, cur.Activated, cur.Rev, cur.Auto, cur.Ext
		}
		p := &WatcherProposal{Action: action, Watcher: w, State: ProposalPending}
		if action == ProposeCreate {
			p.State, p.At = ProposalStarted, &now
		}
		var err error
		m, err = s.postProposal(project, body, p, seen)
		if err != nil {
			return err
		}
		// An older card still waiting for the same watcher is replaced.
		if cur != nil && cur.Proposal > 0 && cur.Proposal != m.ID {
			s.supersede(project, cur.Proposal)
		}
		switch {
		case action == ProposeCreate:
			w.State, w.Activated, w.Changed, w.Proposal, w.Rev = WatcherActive, &now, &now, m.ID, 1
			upsertWatcher(f, w)
		default:
			// Update and retire leave the active watcher as it is until
			// approved; only the card is new.
			cur.Proposal = m.ID
		}
		return nil
	})
	return m, err
}

func upsertWatcher(f *WatcherFile, w Watcher) {
	if cur := f.Find(w.Name); cur != nil {
		*cur = w
		return
	}
	f.Watchers = append(f.Watchers, w)
}

// postProposal posts the card; s's watchers lock is held.
func (s Store) postProposal(project, body string, p *WatcherProposal, seen int) (MainMessage, error) {
	var m MainMessage
	_, err := s.changeMain(project, func(c *MainChannel) error {
		m = MainMessage{ID: c.Next, Author: "owner", Agent: true, Body: body, At: s.now(), Proposal: p}
		c.Next++
		c.Messages = append(c.Messages, m)
		if seen > 0 && seen >= c.Handled {
			c.Working = false
		}
		return nil
	})
	return m, err
}

// supersede marks an older card that still waits as replaced.
func (s Store) supersede(project string, id int) {
	s.changeMain(project, func(c *MainChannel) error {
		for i := range c.Messages {
			if p := c.Messages[i].Proposal; c.Messages[i].ID == id && p != nil && p.State == ProposalPending {
				p.State = ProposalSuperseded
			}
		}
		return nil
	})
}

// closePendingWatcherProposals closes pending proposals targeting a watcher
// that is no longer active (e.g. retired by its script or stopped by the person),
// so stale Approve/Reject cards do not remain actionable.
func (s Store) closePendingWatcherProposals(project, name string) {
	if name == "" {
		return
	}
	s.changeMain(project, func(c *MainChannel) error {
		for i := range c.Messages {
			p := c.Messages[i].Proposal
			if p == nil || p.State != ProposalPending || p.Demand != nil || p.Decision != nil || p.Agenda != nil {
				continue
			}
			if p.Watcher.Name == name {
				p.State = ProposalClosed
			}
		}
		return nil
	})
}

// Decisions.
const (
	DecideApprove = "approve"
	DecideReject  = "reject"
	// DecideStop stops a watcher started without approval (#494). Since
	// FEN-456 the desktop asks it through StopWatcher, from the trigger's
	// detail page; old clients may still send it for a notice.
	DecideStop = "stop"
	// DecideIgnore closes an agenda card without approving it (FEN-477,
	// #716); other cards are approved or rejected.
	DecideIgnore = "ignore"
)

// FeedbackStopped is the ledger's feedback kind for a watcher the person
// stopped (#494); it counts −1 in its weight (FEN-442).
const FeedbackStopped = "stopped"

// ErrDecided: the proposal was already decided (or replaced).
var ErrDecided = fmt.Errorf("%w: this proposal was already decided", ErrConflict)

// DecideWatcher records the person's decision on proposal card id:
// approving applies it; rejecting keeps the reason and writes it to the
// project's knowledge. A rejected card may be given its reason afterwards
// (reject again with a reason). It returns the updated card.
func (s Store) DecideWatcher(project string, id int, decision, by, reason string) (MainMessage, error) {
	return s.submitProposalAction(project, id, FormSubmission{Action: decision, Author: by, Reason: reason})
}

func (s Store) decideWatcher(project string, id int, decision, by, reason string) (MainMessage, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > 1000 {
		return MainMessage{}, fmt.Errorf("%w: reason is too long", ErrInvalid)
	}
	if decision != DecideApprove && decision != DecideReject && decision != DecideStop && decision != DecideIgnore {
		return MainMessage{}, fmt.Errorf("%w: decision is approve, reject, stop or ignore", ErrInvalid)
	}
	// FEN-451: a card proposing a thread is decided on its own.
	if c, err := s.Main(project); err == nil {
		for _, m := range c.Messages {
			if m.ID == id && m.Proposal != nil && m.Proposal.Demand != nil {
				return s.decideDemand(project, id, decision, by, reason)
			}
			// FEN-545: so is a decision message.
			if m.ID == id && m.Proposal != nil && m.Proposal.Decision != nil {
				return s.decideDecision(project, id, decision, by, reason)
			}
			// FEN-471: so is the weekly agenda card.
			if m.ID == id && m.Proposal != nil && m.Proposal.Agenda != nil {
				return s.decideAgenda(project, id, decision, by, strings.TrimSpace(reason))
			}
		}
	}
	if decision == DecideIgnore {
		return MainMessage{}, fmt.Errorf("%w: only an agenda card is ignored", ErrInvalid)
	}
	now := s.now()
	var out MainMessage
	var rejections []WatcherRejection
	deciding, stopping := false, false
	f, err := s.changeWatchers(project, func(f *WatcherFile) error {
		c, err := s.Main(project)
		if err != nil {
			return err
		}
		var card *MainMessage
		for i := range c.Messages {
			if c.Messages[i].ID == id && c.Messages[i].Proposal != nil {
				card = &c.Messages[i]
			}
		}
		if card == nil {
			return ErrNotFound
		}
		p := *card.Proposal
		deciding = p.State == ProposalPending
		stopping = p.State == ProposalStarted && decision == DecideStop
		switch {
		case (p.State == ProposalRejected || p.State == ProposalStopped) && decision != DecideApprove:
			// The reason, given after the click; a repeated click without
			// one keeps it.
			if reason == "" {
				reason = p.Reason
			}
			p.Reason = reason
			for i := range f.Rejected {
				if f.Rejected[i].Proposal == id {
					f.Rejected[i].Reason = reason
				}
			}
		case stopping:
			// #494: the person stops a watcher that started without asking.
			// Like a rejection it is kept, so the same one isn't started
			// again, and it counts against the watcher in the ledger.
			w := p.Watcher
			if cur := f.Find(w.Name); cur != nil && cur.State == WatcherActive && cur.Proposal == id {
				cur.State, cur.Retired, cur.RetiredWhy, cur.Rev = WatcherRetired, &now, "stopped by the person", cur.Rev+1
			}
			p.State, p.Reason = ProposalStopped, reason
			f.Rejected = append(f.Rejected, WatcherRejection{Proposal: id, Action: ProposeCreate, Name: w.Name, Title: w.Title,
				What: w.What, Watch: w.signature(), Reason: reason, By: by, At: now, Stopped: true})
			if n := len(f.Rejected); n > 100 {
				f.Rejected = f.Rejected[n-100:]
			}
		case p.State != ProposalPending || decision == DecideStop:
			return ErrDecided
		case decision == DecideApprove && p.Action == ProposeLogic:
			// FEN-442: a new version of the watcher's logic, history kept.
			if p.Logic == nil {
				return ErrInvalid
			}
			v, err := s.ApplyWatcherLogic(project, p.Watcher.Name, p.Logic.Logic, id, by, card.Body)
			if err != nil {
				return err
			}
			p.Logic.Version = v
			p.State = ProposalApproved
		case decision == DecideApprove:
			if err := applyProposal(f, p, id, now); err != nil {
				if errors.Is(err, ErrDecided) {
					// Watcher was already retired/stopped while this card was pending:
					// close the stale card so clients stop showing Approve/Reject.
					p.State = ProposalClosed
				} else {
					return err
				}
			} else {
				p.State = ProposalApproved
			}
		default:
			p.State, p.Reason = ProposalRejected, reason
			w := p.Watcher
			if cur := f.Find(w.Name); cur != nil && p.Action == ProposeCreate && cur.State == WatcherProposed && cur.Proposal == id {
				cur.State = WatcherRejected
			}
			f.Rejected = append(f.Rejected, WatcherRejection{Proposal: id, Action: p.Action, Name: w.Name, Title: w.Title,
				What: w.What, Watch: w.signature(), Reason: reason, By: by, At: now})
			if n := len(f.Rejected); n > 100 {
				f.Rejected = f.Rejected[n-100:]
			}
		}
		if p.By == "" {
			p.By, p.At = by, &now
		}
		_, err = s.changeMain(project, func(c *MainChannel) error {
			for i := range c.Messages {
				if c.Messages[i].ID == id {
					c.Messages[i].Proposal = &p
					out = c.Messages[i]
				}
			}
			return nil
		})
		return err
	})
	if err != nil {
		return out, err
	}
	rejections = f.Rejected
	// FEN-442: the person's answer counts in the watcher's ledger (a reason
	// given after the click is not a second answer).
	if deciding && out.Proposal != nil && (out.Proposal.State == ProposalApproved || out.Proposal.State == ProposalRejected) {
		if err := s.LedgerProposal(project, out.Proposal.Watcher.Name, decision == DecideApprove, reason); err != nil {
			log.Printf("watcher ledger %s: %v", project, err)
		}
	}
	if stopping && out.Proposal != nil {
		s.closePendingWatcherProposals(project, out.Proposal.Watcher.Name)
		// FEN-442's weight: a stop is the person's clearest "no" to a
		// watcher (it is retired already, so a pause doesn't matter here).
		if _, err := s.LedgerFeedback(project, out.Proposal.Watcher.Name, FeedbackStopped, -1, reason); err != nil {
			log.Printf("watcher ledger %s: %v", project, err)
		}
	}
	if out.Proposal != nil && out.Proposal.Action == ProposeRetire && out.Proposal.State == ProposalApproved {
		s.closePendingWatcherProposals(project, out.Proposal.Watcher.Name)
	}
	if decision != DecideApprove {
		if err := s.writeRejectionKnowledge(project, rejections); err != nil {
			return out, fmt.Errorf("rejection kept, but its knowledge entry failed: %w", err)
		}
		if reason != "" {
			s.tasteFromRejection(project, id, rejections, by)
		}
	}
	return out, nil
}

// tasteFromRejection records a rejected proposal's reason in TASTE.md
// (FEN-449): the person's reason says how they like things, beyond this
// one watcher. Best effort: the rejection itself is already kept.
func (s Store) tasteFromRejection(project string, id int, list []WatcherRejection, by string) {
	for _, r := range list {
		if r.Proposal != id || r.Reason == "" {
			continue
		}
		line := fmt.Sprintf("- Rejected the watcher \"%s\": %s (%s)", oneLine(r.Title, 120), oneLine(r.Reason, 400), r.At.UTC().Format("2006-01-02"))
		_, _, err := s.EditKnowledge(project, KnowledgeEdit{ID: TasteDoc, Action: KnowledgeAppend, Section: "Rejected proposals",
			Text: line, Why: fmt.Sprintf("%s rejected watcher proposal #%d with this reason", by, id), By: "fennec"})
		if err != nil && !errors.Is(err, ErrConflict) {
			log.Printf("knowledge %s: taste from rejection #%d: %v", project, id, err)
		}
	}
}

// applyProposal carries out an approved proposal.
func applyProposal(f *WatcherFile, p WatcherProposal, id int, now time.Time) error {
	w := p.Watcher
	cur := f.Find(w.Name)
	switch p.Action {
	case ProposeCreate:
		if cur == nil || cur.State != WatcherProposed {
			return fmt.Errorf("%w: watcher %q is no longer proposed", ErrDecided, w.Name)
		}
		cur.State, cur.Activated, cur.Proposal, cur.Rev = WatcherActive, &now, id, cur.Rev+1
	case ProposeUpdate:
		if cur == nil || cur.State != WatcherActive {
			return fmt.Errorf("%w: watcher %q is no longer active", ErrDecided, w.Name)
		}
		stats, activated, rev, ext := cur.Stats, cur.Activated, cur.Rev, cur.Ext
		*cur = w
		cur.State, cur.Stats, cur.Activated, cur.Rev, cur.Proposal, cur.Ext = WatcherActive, stats, activated, rev+1, id, ext
		// A changed target starts its comparison over, and the change
		// takes effect now: the next check is at once, not at the old
		// schedule's (FEN-458: an approved "every 10 min" still waited for
		// its "first in 6 h").
		cur.Stats.Seen, cur.Stats.Next, cur.Changed, cur.First = "", nil, &now, 0
	case ProposeRetire:
		if cur == nil || cur.State != WatcherActive {
			return fmt.Errorf("%w: watcher %q is no longer active", ErrDecided, w.Name)
		}
		cur.State, cur.Retired, cur.RetiredWhy, cur.Rev = WatcherRetired, &now, "retired by the person's approval", cur.Rev+1
	}
	return nil
}

// StopWatcher stops an active watcher the owner agent declared, by name:
// the person's Stop in the trigger's detail page (FEN-456). When its
// "started" notice is still in the channel it is stopped exactly like the
// notice's old Stop (DecideWatcher), so the notice reads "stopped" and offers
// "Say why"; otherwise it is retired and kept like one. Either way the same
// watcher isn't started again and the stop counts against it in the ledger.
func (s Store) StopWatcher(project, name, by string) error {
	f, err := s.Watchers(project)
	if err != nil {
		return err
	}
	w := f.Find(name)
	if w == nil {
		return ErrNotFound
	}
	if w.State != WatcherActive {
		return fmt.Errorf("%w: trigger %q is not running", ErrDecided, name)
	}
	if w.Proposal > 0 {
		if c, err := s.Main(project); err == nil {
			for _, m := range c.Messages {
				if m.ID == w.Proposal && m.Proposal != nil && m.Proposal.State == ProposalStarted && m.Proposal.Watcher.Name == name {
					_, err := s.DecideWatcher(project, m.ID, DecideStop, by, "")
					return err
				}
			}
		}
	}
	now := s.now()
	stopped := false
	f, err = s.changeWatchers(project, func(f *WatcherFile) error {
		cur := f.Find(name)
		if cur == nil || cur.State != WatcherActive {
			return fmt.Errorf("%w: trigger %q is not running", ErrDecided, name)
		}
		cur.State, cur.Retired, cur.RetiredWhy, cur.Rev = WatcherRetired, &now, "stopped by the person", cur.Rev+1
		f.Rejected = append(f.Rejected, WatcherRejection{Proposal: cur.Proposal, Action: ProposeCreate, Name: cur.Name, Title: cur.Title,
			What: cur.What, Watch: cur.signature(), By: by, At: now, Stopped: true})
		if n := len(f.Rejected); n > 100 {
			f.Rejected = f.Rejected[n-100:]
		}
		stopped = true
		return nil
	})
	if err != nil || !stopped {
		return err
	}
	s.closePendingWatcherProposals(project, name)
	if _, err := s.LedgerFeedback(project, name, FeedbackStopped, -1, ""); err != nil {
		log.Printf("watcher ledger %s: %v", project, err)
	}
	return s.writeRejectionKnowledge(project, f.Rejected)
}

// RetireWatcher retires an active watcher by its own rule (or the owner
// agent's low-risk watcher), with why.
func (s Store) RetireWatcher(project, name, why string) (bool, error) {
	done := false
	_, err := s.changeWatchers(project, func(f *WatcherFile) error {
		w := f.Find(name)
		if w == nil || w.State != WatcherActive {
			return nil
		}
		now := s.now()
		w.State, w.Retired, w.RetiredWhy, w.Rev, done = WatcherRetired, &now, why, w.Rev+1, true
		return nil
	})
	if err == nil && done {
		s.closePendingWatcherProposals(project, name)
	}
	return done, err
}

// UpdateWatcher changes an active watcher's fields that change neither
// what it watches nor how often it wakes (title, what, why, expect,
// wake.note), without a proposal.
func (s Store) UpdateWatcher(project, name string, change func(*Watcher)) (Watcher, error) {
	var out Watcher
	connectionChanged := false
	_, err := s.changeWatchers(project, func(f *WatcherFile) error {
		w := f.Find(name)
		if w == nil || w.State != WatcherActive {
			return fmt.Errorf("%w: no active watcher %q", ErrInvalid, name)
		}
		next := *w
		next.ConnectionParts = slices.Clone(w.ConnectionParts)
		change(&next)
		keepConnection(w, &next)
		if err := next.Normalize(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		connectionChanged = next.Connection != w.Connection
		*w = next
		out = next
		return nil
	})
	if err == nil && connectionChanged {
		_, err = s.FollowUpRoutineConnections(project, "board-patrol", s.now())
	}
	return out, err
}

// RecordWatcherCheck stores one check's result: stats, what it saw, and
// whether it woke the owner agent.
func (s Store) RecordWatcherCheck(project, name string, items int, seen string, woke bool, failed bool) (Watcher, error) {
	var out Watcher
	_, err := s.changeWatchers(project, func(f *WatcherFile) error {
		w := f.Find(name)
		if w == nil {
			return ErrNotFound
		}
		now := s.now()
		w.Stats.Checks++
		w.Stats.LastCheck = &now
		if failed {
			w.Stats.Failures++
		} else {
			w.Stats.LastItems, w.Stats.Seen = items, seen
		}
		if woke {
			w.Stats.Wakes++
			w.Stats.LastWake = &now
		}
		out = *w
		return nil
	})
	return out, err
}

// rejectionConcept is the knowledge entry listing rejected proposals.
const rejectionConcept = "watcher-proposals-rejected"

// writeRejectionKnowledge renders the project's rejected watcher proposals
// as one OKF concept, from watchers.json (the source of truth).
func (s Store) writeRejectionKnowledge(project string, list []WatcherRejection) error {
	dir := s.knowledgeDir(project)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("---\ntype: Decision\ntitle: Trigger proposals the person rejected\n")
	b.WriteString("description: Watchers the owner agent proposed or started and the person turned down or stopped, with their reasons, so similar proposals are not made again. Written by Fennec (FEN-441) on each rejection.\n")
	b.WriteString("tags: [owner-agent, watchers]\nsources: [FEN-441]\ngenerated_by: fennec\n---\n\n")
	b.WriteString("# Trigger proposals the person rejected\n\n")
	b.WriteString("Don't propose or start these again, or anything like them, unless the person asks. \"stopped\" ones were started and the person stopped them. Newest first.\n\n")
	for i := len(list) - 1; i >= 0; i-- {
		r := list[i]
		reason := r.Reason
		if reason == "" {
			reason = "(no reason given)"
		}
		what := r.Title
		if r.What != "" {
			what += " — " + r.What
		}
		action := r.Action
		if r.Stopped {
			action = "stopped"
		}
		fmt.Fprintf(&b, "- %s · %s %s (%s, %s): %s\n", r.At.UTC().Format("2006-01-02"), action, oneLine(what, 200), r.Name, oneLine(r.Watch, 120), oneLine(reason, 400))
	}
	return writeAtomic(filepath.Join(dir, rejectionConcept+".md"), []byte(b.String()))
}
