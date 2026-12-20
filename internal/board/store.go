// Package board keeps projects, their requests and agent-written knowledge on
// the cloud computer, under ~/.fen/board. People post requests from Fennec;
// a request starts its agent as soon as it is filed (start.go, FEN-332);
// agents answer with `fennec-terminal reply`.
package board

import (
	"encoding/json"
	"errors"
	"fennec/internal/telemetry"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// Request statuses.
const (
	Working  = "working"
	NeedsYou = "you"
	// Review: the agent reported its work finished. Only the user's mark
	// done moves it to Resolved; a reply sends it back to the agent.
	Review   = "review"
	Resolved = "resolved"
	Failed   = "failed"
	Unknown  = "unknown"
	// Done is an agent's outcome, not a status: it closes the request
	// (Resolved) with a reason, for requests that needed no code change
	// (Store.Close, FEN-220).
	Done = "done"
)

// Closure records an agent closing a request itself (Store.Close): which
// agent and run, why and when. Clients show it at the end of the thread while
// the request is Resolved; reopening or a new message clears it.
type Closure struct {
	By     string    `json:"by"`
	Run    string    `json:"run,omitempty"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
	ErrConflict = errors.New("conflict")
)

// Dispatch modes (Project.Dispatch, FEN-491).
const (
	DispatchSingle   = "single"
	DispatchMultiple = "multiple"
)

// FixedAgent is the agent every thread goes to in Dispatch "single": Agent,
// else the first turned-on worker. "" when the project shares work.
func (p Project) FixedAgent() string {
	if p.Dispatch != DispatchSingle {
		return ""
	}
	if Agents[p.Agent] {
		return p.Agent
	}
	return p.FirstWorker()
}

// Pool is what Dispatch "multiple" picks among: the chosen Agents, else
// (projects from before #896) the turned-on workers.
func (p Project) Pool() []string {
	if len(p.Agents) > 0 {
		return slices.Clone(p.Agents)
	}
	var out []string
	for _, w := range p.Workers {
		if w.On && Agents[w.Agent] && !slices.Contains(out, w.Agent) {
			out = append(out, w.Agent)
		}
	}
	return out
}

// DefaultAgent is the agent of a request that asked for none: the single
// agent, else the first of the pool.
func (p Project) DefaultAgent() string {
	if fixed := p.FixedAgent(); fixed != "" {
		return fixed
	}
	if pool := p.Pool(); len(pool) > 0 {
		return pool[0]
	}
	return ""
}

// FirstWorker is the first turned-on worker, the agent of a request that
// asked for none.
func (p Project) FirstWorker() string {
	for _, w := range p.Workers {
		if w.On && Agents[w.Agent] {
			return w.Agent
		}
	}
	return ""
}

// Agents that can work on requests (the cloud runtime's launchable agents).
var Agents = map[string]bool{"claude": true, "codex": true, "pi": true, "opencode": true, "kimi": true, "zcode": true, "cursor": true, "grok": true, "agy": true}

type Worker struct {
	Agent string `json:"agent"`
	Model string `json:"model,omitempty"`
	On    bool   `json:"on"`
}

type Project struct {
	Deleted     bool   `json:"deleted,omitempty"`
	Archived    bool   `json:"archived,omitempty"`
	ID          string `json:"id"`
	Org         string `json:"org,omitempty"`
	Key         string `json:"key"`
	Next        int    `json:"next"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Repository  string `json:"repository,omitempty"`
	Color       string `json:"color"`
	Icon        string `json:"icon,omitempty"`
	// IconDark is the icon for dark appearance (FEN-474: an agent-drawn
	// glyph comes in a light and a dark version); empty uses Icon.
	IconDark string `json:"icon_dark,omitempty"`
	// Tags are gone since FEN-326; DropTags removes the old "tags" key.
	// Queue (the old concurrency limit) and Slots (its per-location shares)
	// are gone since FEN-306, Paused and Order (holding and ordering queued
	// requests) since FEN-332: a request starts when it is filed. Files that
	// still carry these keys load as before; the keys are ignored and
	// dropped on the next write.
	Workers []Worker `json:"workers"`
	// Dispatch is how the owner agent picks the agent of a thread it files
	// (FEN-491): "single" sends every thread to Agent; "" or "multiple"
	// (the default) shares work among the selected workers by running
	// thread count, avoiding tight subscriptions (owner.pickAgent).
	Dispatch string `json:"dispatch,omitempty"`
	// Agent is the single agent of Dispatch "single"; empty or not a
	// launchable agent uses the first turned-on worker.
	Agent string `json:"agent,omitempty"`
	// Agents are the agents Dispatch "multiple" picks among, in the order
	// the person chose them (FEN-491, #896): threads never go outside
	// them. Empty (projects from before) picks among the turned-on workers.
	Agents []string `json:"agents,omitempty"`
	// Position is where the project sits in the project list, from 1; 0 is
	// unplaced, after the placed ones by creation time (FEN-281: dragged in
	// the desktop rail).
	Position int `json:"position,omitempty"`
	// TimeZone is the person's IANA time zone, as their clients last
	// reported it (FEN-469, timezone.go); empty is UTC.
	TimeZone string `json:"time_zone,omitempty"`
	// CreatedBy is the display name of the person who created the project,
	// used for the new-project onboarding greeting (FEN-727).
	CreatedBy string `json:"created_by,omitempty"`
	// Language is the client's UI language when the project was created
	// (e.g. "zh-CN", "en-US"), used for onboarding before channel messages
	// exist (FEN-727).
	Language string    `json:"language,omitempty"`
	Created  time.Time `json:"created"`
}

type Message struct {
	Previews    []PreviewReference `json:"previews,omitempty"`
	FollowUp    bool               `json:"follow_up,omitempty"`
	Attachments []Attachment       `json:"attachments,omitempty"`
	UID         string             `json:"uid,omitempty"`
	RunID       string             `json:"run_id,omitempty"`
	ID          int                `json:"id"`
	Author      string             `json:"author"`
	Agent       string             `json:"agent,omitempty"`
	// External is set on Feedback: a message from someone outside the
	// project (FEN-222, see feedback.go). Author then holds their name.
	External *External `json:"external,omitempty"`
	Body     string    `json:"body"`
	At       time.Time `json:"at"`
	// Permission marks a person's answer to an agent's permission prompt
	// (THI-197). Clients that know it draw a status line from it; Body keeps
	// a plain-text version for the rest.
	Permission *PermissionAnswer `json:"permission,omitempty"`
	// Release and FeedbackReply are the agent's proof lines on a Feedback
	// request (FEN-230): the version it published with the fix, and its reply
	// to the request's feedback authors. See feedback_rules.go.
	Release       string         `json:"release,omitempty"`
	FeedbackReply *FeedbackReply `json:"feedback_reply,omitempty"`
	// InSession marks a message the person typed straight into the agent's
	// session rather than the thread (FEN-279, see typed.go).
	InSession bool `json:"in_session,omitempty"`
	// Key is the idempotency key of the agent command that posted the
	// message (`thread reply` / `thread progress`, FEN-937): a retry of that
	// command adds nothing, while the same words sent again are a new message.
	Key string `json:"key,omitempty"`
	// Trace is set on an agent's reply on a traced request: the request's
	// trace with the run of the session that replied, so clients can report
	// client_reply_received for threads as they do for the channel (FEN-1028).
	Trace *telemetry.Trace `json:"trace,omitempty"`
}

// replyTrace is the trace for an agent reply from session, or nil when the
// request was created without one.
func (r Request) replyTrace(session string) *telemetry.Trace {
	if r.Trace.MessageID == "" {
		return nil
	}
	trace := r.Trace.RunFor(session)
	return &trace
}

// PermissionAnswer is what a person decided about a permission prompt.
type PermissionAnswer struct {
	Allow bool `json:"allow"`
	// Command is what the agent asked to run, e.g. "Bash: rm -rf build".
	Command string `json:"command"`
	// Text is what to do instead, given with a denial.
	Text string `json:"text,omitempty"`
}

type Request struct {
	Trace telemetry.Trace `json:"trace,omitempty"`
	// Deleted is a replicated tombstone (FEN-5): the request is gone from its
	// project everywhere, and later edits from offline replicas cannot bring it back.
	Deleted bool   `json:"deleted,omitempty"`
	Number  int    `json:"number"`
	Title   string `json:"title"`
	// TitleKept means the title was chosen by the person and must not be
	// replaced by the session's name.
	TitleKept bool `json:"title_kept,omitempty"`
	// Tags (tag, tags, tag_auto) are gone since FEN-326; DropTags removes
	// the old keys.
	Status       string     `json:"status"`
	Author       string     `json:"author"`
	Created      time.Time  `json:"created"`
	Updated      time.Time  `json:"updated"`
	DoneAt       *time.Time `json:"done_at,omitempty"`
	RunningSince *time.Time `json:"running_since,omitempty"`
	Failure      string     `json:"failure,omitempty"`
	FailureCode  string     `json:"failure_code,omitempty"`
	// Recovery is the latest failure, how often it repeated and what was
	// tried, kept across runs until the agent makes progress (FEN-962).
	Recovery *Recovery `json:"recovery,omitempty"`
	// The agent and session working on it, once a worker has taken it.
	Agent string `json:"agent,omitempty"`
	// Model and Effort are what the person picked in the composer with the
	// agent (FEN-145); empty means the agent's own default.
	Model       string `json:"model,omitempty"`
	Effort      string `json:"effort,omitempty"`
	Session     string `json:"session,omitempty"`
	RunLocation string `json:"run_location,omitempty"`
	Runs        []Run  `json:"runs,omitempty"`
	Votes       int    `json:"votes,omitempty"`
	// Links are this request's explicit links to other requests of its
	// project (see links.go); backlinks and mentions are derived.
	Links []Link `json:"links,omitempty"`
	// Reclaim is set when a person marks the request done: its agent sessions
	// are ended once their agents stop. The scheduler also repairs late sessions.
	Reclaim bool `json:"reclaim,omitempty"`
	// Closed is set when the agent closed the request with a reason
	// instead of handing it over for review (FEN-220).
	Closed *Closure `json:"closed,omitempty"`
	// Question is what the agent of an asking run is asking in its session,
	// and Answer a person's answer to it on its way there (THI-176).
	Question *Question `json:"question,omitempty"`
	Answer   *Answer   `json:"answer,omitempty"`
	// Ask is the question the owner agent put to the person about this
	// thread while it needs them (FEN-545, decision.go).
	Ask *Ask `json:"ask,omitempty"`
	// Messages up to this ID have reached Session.
	Delivered int       `json:"delivered,omitempty"`
	Messages  []Message `json:"messages,omitempty"`
	// Origin is the person's own words from the project's channel when the
	// owner agent filed it (FEN-330); Messages[0] is what it wrote for the
	// working agent.
	Origin *Origin `json:"origin,omitempty"`
	// Trigger names the trigger (watcher) that opened it (#570): a fix
	// watcher, the demand review, or the owner agent acting on a trigger's
	// wake. Empty: the person asked for it. The owner agent marks such a
	// thread done itself when it is finished, without asking the person.
	Trigger string `json:"trigger,omitempty"`
	// Stop is a stop someone asked for that the scheduler has not carried
	// out yet (FEN-615, stop.go): it ends the session even mid-turn.
	Stop *Stopping `json:"stop,omitempty"`
	// MacWait is the person's Mac this working request is waiting for
	// (FEN-830, mac_wait.go).
	MacWait *MacWait `json:"mac_wait,omitempty"`
}

// Summary is a request without its thread, for lists.
type Summary struct {
	Request
	Replies int      `json:"replies"`
	Latest  *Message `json:"latest,omitempty"`
	// Snippet is one line of what was asked (FEN-330): the origin's words,
	// else the first message; empty when that is only the title.
	Snippet string `json:"snippet,omitempty"`
	// Waiting is, for a needs-you request, the one line it is waiting on
	// (FEN-545): lists show it in place of Snippet.
	Waiting string `json:"waiting,omitempty"`
}

type Store struct {
	PreviewHome   string
	CheckModel    func(home, agent, model string) error
	StorageRoot   string
	WorkspacePath string
	Launch        func(Store, Project, Request)
	RunPrincipal  string
	RunEpoch      uint64
	FormSecrets   FormSecretStore
	Home          string
	Now           func() time.Time
	// RunID names each new run; nil means a random id. Tests set it (see
	// RunIDs) to know the runs a request will get.
	RunID func() string
	Role  string
	// Namespace isolates Mac replicas; cloud stores keep the legacy root.
	Namespace string
}

var (
	projectID  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	projectKey = regexp.MustCompile(`^[A-Z0-9]{1,6}$`)
	color      = regexp.MustCompile(`^#[0-9a-f]{6}$`)
	repository = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}/[A-Za-z0-9_.-]{1,100}$`)
	iconData   = regexp.MustCompile(`^data:image/(png|jpeg|gif|webp);base64,[A-Za-z0-9+/=]+$`)
	orgID      = regexp.MustCompile(`^[A-Za-z0-9_-]{0,64}$`)
	sessionRef = regexp.MustCompile(`^(?:[a-z]{3,12}-[a-z]{3,12}|[a-f0-9]{32})$`)
)

const (
	maxIcon   = 256 << 10
	maxBody   = 64 << 10
	maxTitle  = 200
	maxReason = 2000
)

func (s Store) root() string {
	if s.StorageRoot != "" {
		return s.StorageRoot
	}
	if s.Namespace != "" {
		return filepath.Join(s.Home, ".fen", "boards", s.Namespace)
	}
	return filepath.Join(s.Home, ".fen", "board")
}

// Root is also used for per-board local launch locks and thread mirrors.
func (s Store) Root() string { return s.root() }
func (s Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
func (s Store) projectDir(id string) string { return filepath.Join(s.root(), "projects", id) }
func (s Store) requestPath(id string, n int) string {
	return filepath.Join(s.projectDir(id), "requests", strconv.Itoa(n)+".json")
}

// lock serializes writers: the Mac, the iPhone and agents. `fennec-terminal reply`.
func (s Store) lock() (func(), error) {
	if err := os.MkdirAll(s.root(), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(s.root(), ".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	if err = s.recoverReplica(); err != nil {
		syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		file.Close()
		return nil, err
	}
	writers := lockWriterCounter(s.root())
	writers.Add(1)
	return func() {
		// Thread mirrors of what this lock changed are rendered once, at
		// the end, still under the lock (FEN-332: not between a request's
		// write and its agent's start).
		s.flushMirrors()
		s.rememberRecovered()
		writers.Add(-1)
		syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		file.Close()
	}, nil
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, data)
}

// writeCompactJSON is writeJSON without indentation, for the multi-megabyte
// journal: indenting it took most of the ~36 ms every board write spent
// saving it (FEN-332).
func writeCompactJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return writeFile(path, data)
}

// writeFile replaces path with data durably (temp file, fsync, rename).
func writeFile(path string, data []byte) error {
	return writeFileParts(path, data)
}

// writeFileParts is writeFile for content in pieces, written one after
// another, so a large file need not be copied into one buffer first.
func writeFileParts(path string, parts ...[]byte) error {
	return writeFileRaw(path, append(parts, []byte{'\n'})...)
}

// writeFileRaw replaces path with parts durably (temp file, fsync, rename,
// directory fsync), without adding a trailing newline.
func writeFileRaw(path string, parts ...[]byte) error {
	var err error
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	for _, part := range parts {
		if _, err = temp.Write(part); err != nil {
			temp.Close()
			return err
		}
	}
	if err = temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	if err = os.Rename(temp.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

// ---------- projects ----------

func (s Store) Projects() ([]Project, error) {
	entries, err := os.ReadDir(filepath.Join(s.root(), "projects"))
	if errors.Is(err, os.ErrNotExist) {
		return []Project{}, nil
	}
	if err != nil {
		return nil, err
	}
	projects := []Project{}
	for _, entry := range entries {
		if !entry.IsDir() || !projectID.MatchString(entry.Name()) {
			continue
		}
		if p, err := s.Project(entry.Name()); err == nil {
			projects = append(projects, p)
		}
	}
	sortProjects(projects)
	return projects, nil
}

// sortProjects orders projects the way the list shows them: placed ones by
// Position, then the rest (new ones) by creation time (FEN-281).
func sortProjects(projects []Project) {
	sort.SliceStable(projects, func(i, j int) bool {
		a, b := projects[i], projects[j]
		if (a.Position > 0) != (b.Position > 0) {
			return a.Position > 0
		}
		if a.Position != b.Position {
			return a.Position < b.Position
		}
		return a.Created.Before(b.Created)
	})
}

// ReorderProjects puts the projects in the order of ids (FEN-281). Projects
// ids leaves out keep their relative order after the named ones, unknown ids
// are ignored, and only projects whose position changed are written.
func (s Store) ReorderProjects(ids []string) ([]Project, error) {
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	projects, err := s.Projects()
	if err != nil {
		return nil, err
	}
	byID := map[string]Project{}
	for _, p := range projects {
		byID[p.ID] = p
	}
	ordered := []Project{}
	for _, id := range ids {
		if p, ok := byID[id]; ok {
			ordered = append(ordered, p)
			delete(byID, id)
		}
	}
	for _, p := range projects {
		if _, ok := byID[p.ID]; ok {
			ordered = append(ordered, p)
		}
	}
	for i := range ordered {
		if ordered[i].Position == i+1 {
			continue
		}
		ordered[i].Position = i + 1
		if err := s.commit(filepath.Join(s.projectDir(ordered[i].ID), "project.json"), ordered[i]); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}

func (s Store) Project(id string) (Project, error) {
	var p Project
	if !projectID.MatchString(id) {
		return p, ErrNotFound
	}
	p, err := s.projectFile(filepath.Join(s.projectDir(id), "project.json"))
	if err == nil && p.Deleted {
		return p, ErrNotFound
	}
	return p, err
}

type cachedProject struct {
	key fileKey
	p   Project
}

var projectFiles sync.Map // project.json path -> cachedProject

// projectFile reads a project.json, parsing it only when the file changed
// since the last read (FEN-468: the scheduler, sync and every request list
// read each project's file several times a step). The caller gets its own
// copy: Workers and Agents hold flat values, so cloning them is enough.
func (s Store) projectFile(path string) (Project, error) {
	key, err := statKey(path)
	if err == nil {
		if v, ok := projectFiles.Load(path); ok && v.(cachedProject).key == key {
			p := v.(cachedProject).p
			p.Workers, p.Agents = slices.Clone(p.Workers), slices.Clone(p.Agents)
			return p, nil
		}
	}
	var p Project
	if err := readJSON(path, &p); err != nil {
		projectFiles.Delete(path)
		return p, err
	}
	if key != (fileKey{}) {
		c := p
		c.Workers, c.Agents = slices.Clone(p.Workers), slices.Clone(p.Agents)
		projectFiles.Store(path, cachedProject{key: key, p: c})
	}
	return p, nil
}

// ErrLastProject refuses to delete or archive the board's only active project
// (FEN-231, FEN-619): Fennec always keeps at least one, so there is no
// "create your first project" page.
var ErrLastProject = fmt.Errorf("%w: the last project can't be deleted or archived", ErrConflict)

// DeleteProject persists a replicated tombstone. Existing sessions and files
// remain intact, while the project and its requests are no longer accessible.
// The last active project stays (ErrLastProject).
func (s Store) DeleteProject(id string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	p, err := s.Project(id)
	if err != nil {
		return err
	}
	if live, err := s.liveProjectIDs(); err != nil {
		return err
	} else if len(live) <= 1 {
		return ErrLastProject
	}
	if !p.Archived {
		if active, err := s.activeProjectIDs(); err != nil {
			return err
		} else if len(active) <= 1 {
			return ErrLastProject
		}
	}
	p.Deleted = true
	return s.commit(filepath.Join(s.projectDir(id), "project.json"), p)
}

// ArchiveProject sets a project's archived flag (FEN-619). Archived projects
// keep all their data, threads, knowledge and channel history, while pausing
// their owner agent and routines. The last active project can't be archived.
func (s Store) ArchiveProject(id string, archived bool) (Project, error) {
	unlock, err := s.lock()
	if err != nil {
		return Project{}, err
	}
	defer unlock()
	p, err := s.Project(id)
	if err != nil {
		return p, err
	}
	if p.Archived == archived {
		return p, nil
	}
	if archived {
		active, err := s.activeProjectIDs()
		if err != nil {
			return p, err
		}
		if len(active) <= 1 {
			return p, ErrLastProject
		}
	}
	p.Archived = archived
	return p, s.commit(filepath.Join(s.projectDir(id), "project.json"), p)
}

// DeleteRequest persists a replicated tombstone for request n (FEN-5). Its
// number is not reused; an agent still working on it keeps its session, but
// its replies no longer reach the board and its slot is free again.
func (s Store) DeleteRequest(project string, n int) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if _, err = s.Project(project); err != nil {
		return err
	}
	r, err := s.Request(project, n)
	if err != nil {
		return err
	}
	r.Deleted = true
	return s.commit(s.requestPath(project, n), r)
}

// KeyFrom makes a request-number prefix from a project name: its first
// three letters or digits in capitals, or P when it has none.
func KeyFrom(name string) string {
	var key []rune
	for _, r := range strings.ToUpper(name) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			key = append(key, r)
			if len(key) == 3 {
				break
			}
		}
	}
	if len(key) == 0 {
		return "P"
	}
	return string(key)
}

// takenKeys lists the request-number prefixes of every project on the
// board, deleted ones included: a deleted project's KEY-n still appears in
// messages and notes, and a new project with its key would take them over
// (FEN-553). except is a project id to leave out.
func (s Store) takenKeys(except string) (map[string]bool, error) {
	entries, err := os.ReadDir(filepath.Join(s.root(), "projects"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	taken := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() || !projectID.MatchString(entry.Name()) || entry.Name() == except {
			continue
		}
		if p, err := s.projectFile(filepath.Join(s.projectDir(entry.Name()), "project.json")); err == nil && p.Key != "" {
			taken[p.Key] = true
		}
	}
	return taken, nil
}

// freeKey is key, or when another project has it, key with the first free
// number from 2 on (FEN, FEN2, FEN3, …), shortened to stay within six
// characters.
func freeKey(key string, taken map[string]bool) string {
	if !taken[key] {
		return key
	}
	for i := 2; ; i++ {
		n := strconv.Itoa(i)
		if len(n) >= 6 {
			return key // the board can't hold that many projects
		}
		k := key[:min(len(key), 6-len(n))] + n
		if !taken[k] {
			return k
		}
	}
}

func slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 32 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func validProject(p Project) error {
	ok := projectID.MatchString(p.ID) && projectKey.MatchString(p.Key) && orgID.MatchString(p.Org) && p.Next >= 1 &&
		strings.TrimSpace(p.Name) != "" && utf8.RuneCountInString(p.Name) <= 80 && utf8.RuneCountInString(p.Description) <= 300 &&
		(p.Repository == "" || repository.MatchString(p.Repository)) && color.MatchString(p.Color) &&
		(p.Icon == "" || (len(p.Icon) <= maxIcon && iconData.MatchString(p.Icon))) &&
		(p.IconDark == "" || (p.Icon != "" && len(p.IconDark) <= maxIcon && iconData.MatchString(p.IconDark))) &&
		len(p.Workers) >= 1 && len(p.Workers) <= 12 && (p.TimeZone == "" || ValidTimeZone(p.TimeZone)) &&
		(p.CreatedBy == "" || validText(p.CreatedBy, 80)) &&
		(p.Language == "" || (len(p.Language) <= 32 && !strings.ContainsAny(p.Language, " \x00\r\n"))) &&
		(p.Dispatch == "" || p.Dispatch == DispatchSingle || p.Dispatch == DispatchMultiple) && (p.Agent == "" || Agents[p.Agent]) &&
		len(p.Agents) <= len(Agents)
	if !ok {
		return ErrInvalid
	}
	for i, a := range p.Agents {
		if !Agents[a] || slices.Contains(p.Agents[:i], a) {
			return ErrInvalid
		}
	}
	on := 0
	for _, w := range p.Workers {
		if !Agents[w.Agent] || utf8.RuneCountInString(w.Model) > 80 || strings.ContainsAny(w.Model, "\x00\r\n") {
			return ErrInvalid
		}
		if w.On {
			on++
		}
	}
	if on == 0 {
		return ErrInvalid
	}
	return nil
}

// CreateProject adds a workspace with the given worker. Its immutable id comes
// from the name, made unique; workspace names are globally unique across live
// workspaces (FEN-1133).
func (s Store) CreateProject(p Project) (Project, error) {
	unlock, err := s.lock()
	if err != nil {
		return p, err
	}
	defer unlock()
	if taken, err := s.nameTaken(p.Name, ""); err != nil {
		return p, err
	} else if taken {
		return p, ErrNameTaken
	}
	base := slug(p.Name)
	if base == "" {
		base = "workspace"
	}
	p.ID = base
	if s.Role != "" {
		p.ID = base[:min(len(base), 33)] + "-" + randomID()[:6]
	}
	for i := 2; ; i++ {
		if _, err := os.Stat(s.projectDir(p.ID)); errors.Is(err, os.ErrNotExist) {
			break
		}
		p.ID = fmt.Sprintf("%s-%d", base, i)
	}
	if p.TimeZone == "" {
		p.TimeZone = s.timeZone()
	}
	created, err := s.addProject(p)
	if err != nil {
		return created, err
	}
	if _, err := s.EnsureWorkspaceDir(created.ID); err != nil {
		return created, err
	}
	return created, nil
}

// StarterProjectID is the project a new board starts with (THI-177), so a new
// user sees where requests go before creating a project of their own. Its icon
// is Fennec's. The id is fixed: two devices that both add it end up with one
// project.
const StarterProjectID = "starter"

// AddStarterProject adds the starter project when the board has no live project
// and reports whether it did. Fennec always keeps at least one (FEN-231):
// DeleteProject refuses the last one, and this puts one back if replicas
// deleted the last two at once. A deleted starter's tombstone stays; the
// replacement takes the first free id of starter, starter-2, …, which replicas
// holding the same board agree on.
//
// FEN-603: ready lists the agents ready on the cloud computer; the starter
// project picks among all of them (see WithReadyAgents). Empty keeps the old
// default, Claude Code alone.
func (s Store) AddStarterProject(name, description string, ready ...string) (bool, error) {
	unlock, err := s.lock()
	if err != nil {
		return false, err
	}
	defer unlock()
	if live, err := s.liveProjectIDs(); err != nil || len(live) > 0 {
		return false, err
	}
	id := StarterProjectID
	for i := 2; ; i++ {
		if _, err := os.Stat(s.projectDir(id)); errors.Is(err, os.ErrNotExist) {
			break
		}
		id = fmt.Sprintf("%s-%d", StarterProjectID, i)
	}
	_, err = s.addProject(WithReadyAgents(Project{ID: id, Key: "TASK", Name: name, Description: description}, ready))
	return err == nil, err
}

// WithReadyAgents makes a new project use every agent in ready (the agents
// ready on the cloud computer, in their usual order) under the default
// "Multiple agents" dispatch: they become its Agents set and its workers
// (FEN-603: new projects carried Claude Code alone, so a person with only
// Codex signed in had their first request handed to Claude Code). Unknown or
// repeated names are dropped; with none left, p is returned unchanged.
func WithReadyAgents(p Project, ready []string) Project {
	var agents []string
	for _, a := range ready {
		if Agents[a] && !slices.Contains(agents, a) {
			agents = append(agents, a)
		}
	}
	if len(agents) == 0 {
		return p
	}
	p.Agents = agents
	p.Workers = make([]Worker, 0, len(agents))
	for _, a := range agents {
		p.Workers = append(p.Workers, Worker{Agent: a, On: true})
	}
	return p
}

// HasProjects reports whether the board has a live project. A read error
// counts as having one, so callers skip work they'd retry later anyway.
func (s Store) HasProjects() bool {
	live, err := s.liveProjectIDs()
	return err != nil || len(live) > 0
}

// liveProjectIDs lists the projects that aren't deleted (including archived
// ones: FEN-619 requires starter-project replenishment not to treat archived
// projects as an empty board).
func (s Store) liveProjectIDs() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.root(), "projects"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var live []string
	for _, entry := range entries {
		if !entry.IsDir() || !projectID.MatchString(entry.Name()) {
			continue
		}
		if _, err := s.Project(entry.Name()); err == nil {
			live = append(live, entry.Name())
		}
	}
	return live, nil
}

// activeProjectIDs lists the projects that are neither deleted nor archived.
func (s Store) activeProjectIDs() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.root(), "projects"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var active []string
	for _, entry := range entries {
		if !entry.IsDir() || !projectID.MatchString(entry.Name()) {
			continue
		}
		if p, err := s.Project(entry.Name()); err == nil && !p.Archived {
			active = append(active, entry.Name())
		}
	}
	return active, nil
}

// addProject fills a new project's defaults and saves it. It runs under the
// board lock with p.ID already chosen.
func (s Store) addProject(p Project) (Project, error) {
	if p.Key == "" {
		p.Key = KeyFrom(p.Name)
	}
	if projectKey.MatchString(p.Key) {
		taken, err := s.takenKeys(p.ID)
		if err != nil {
			return p, err
		}
		p.Key = freeKey(p.Key, taken)
	}
	if p.Color == "" {
		p.Color = "#f38d25"
	}
	if len(p.Workers) == 0 {
		p.Workers = []Worker{{Agent: "claude", On: true}}
	}
	p.Next, p.Created = 1, s.now()
	if err := validProject(p); err != nil {
		return p, err
	}
	return p, s.commit(filepath.Join(s.projectDir(p.ID), "project.json"), p)
}

// ErrKeyTaken refuses a request-number prefix another project, live or
// deleted, already has (FEN-553).
var ErrKeyTaken = fmt.Errorf("%w: another project already numbers its requests with this key", ErrConflict)

// UpdateProject applies a partial change. The id, next number and creation
// time never change.
func (s Store) UpdateProject(id string, change json.RawMessage) (Project, error) {
	unlock, err := s.lock()
	if err != nil {
		return Project{}, err
	}
	defer unlock()
	p, err := s.Project(id)
	if err != nil {
		return p, err
	}
	next := p
	if err = json.Unmarshal(change, &next); err != nil {
		return p, ErrInvalid
	}
	// A new icon without its own dark version (the owner's upload in
	// Settings) shows in both appearances (FEN-474).
	var keys map[string]json.RawMessage
	if json.Unmarshal(change, &keys) == nil {
		// #896: the multiple agents can't be none; leaving the key out
		// keeps them.
		if raw, set := keys["agents"]; set && len(next.Agents) == 0 && string(raw) != "null" {
			return p, ErrInvalid
		}
		if _, icon := keys["icon"]; icon {
			if _, dark := keys["icon_dark"]; !dark {
				next.IconDark = ""
			}
		}
	}
	next.ID, next.Next, next.Created = p.ID, p.Next, p.Created
	next.CreatedBy = p.CreatedBy
	next.Position = p.Position // ReorderProjects owns it (FEN-281)
	next.Deleted = p.Deleted
	if !p.Archived && next.Archived {
		if active, err := s.activeProjectIDs(); err != nil {
			return p, err
		} else if len(active) <= 1 {
			return p, ErrLastProject
		}
	}
	if err = validProject(next); err != nil {
		return p, err
	}
	if !strings.EqualFold(strings.TrimSpace(next.Name), strings.TrimSpace(p.Name)) {
		if taken, err := s.nameTaken(next.Name, id); err != nil {
			return p, err
		} else if taken {
			return p, ErrNameTaken
		}
	}
	if next.Key != p.Key {
		taken, err := s.takenKeys(id)
		if err != nil {
			return p, err
		}
		if taken[next.Key] {
			return p, ErrKeyTaken
		}
	}
	return next, s.commit(filepath.Join(s.projectDir(id), "project.json"), next)
}

// ---------- requests ----------

func (s Store) Requests(project string) ([]Summary, error) {
	list, err := s.requestList(project)
	if err != nil {
		return nil, err
	}
	return cloneSummaries(list.summaries()), nil
}

func (s Store) maxRequestNumber(project string) (int, error) {
	entries, err := os.ReadDir(filepath.Join(s.projectDir(project), "requests"))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	highest := 0
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		n, err := strconv.Atoi(name[:len(name)-len(".json")])
		if err == nil && n > highest {
			highest = n
		}
	}
	return highest, nil
}

func summarize(r Request) Summary {
	r.RunningSince = r.runningSince()
	sum := Summary{Request: r, Replies: max(0, len(r.Messages)-1), Snippet: requestSnippet(r), Waiting: Waiting(r)}
	// Lists carry the snippet; the whole origin comes with the request.
	sum.Origin = nil
	if r.Status != Working {
		sum.MacWait = nil
	}
	if len(r.Messages) > 0 {
		latest := r.Messages[len(r.Messages)-1]
		if utf8.RuneCountInString(latest.Body) > 240 {
			latest.Body = string([]rune(latest.Body)[:240])
		}
		sum.Latest = &latest
	}
	sum.Messages = nil
	return sum
}

func (s Store) Request(project string, n int) (Request, error) {
	var r Request
	if !projectID.MatchString(project) || n < 1 {
		return r, ErrNotFound
	}
	err := readJSON(s.requestPath(project, n), &r)
	if err == nil && r.Deleted {
		return r, ErrNotFound
	}
	if err == nil && r.FailureCode == "" {
		switch {
		case r.Asking():
			r.FailureCode = FailureCodeAsking
		case r.Stalled():
			r.FailureCode = FailureCodeStalled
		}
	}
	return r, err
}

func validText(text string, limit int) bool {
	return strings.TrimSpace(text) != "" && len(text) <= limit && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

func validateRequestText(field, text string, limit int) error {
	switch {
	case strings.TrimSpace(text) == "":
		return fmt.Errorf("%w: %s must not be blank", ErrInvalid, field)
	case !utf8.ValidString(text):
		return fmt.Errorf("%w: %s must be valid UTF-8", ErrInvalid, field)
	case strings.ContainsRune(text, 0):
		return fmt.Errorf("%w: %s must not contain NUL", ErrInvalid, field)
	case len(text) > limit:
		return fmt.Errorf("%w: %s is %d bytes; maximum is %d", ErrInvalid, field, len(text), limit)
	}
	return nil
}

// CreateRequest posts a request; its agent starts at once (FEN-332).
func (s Store) CreateRequest(project, author, title, body string) (Request, error) {
	return s.CreateRequestWithAttachments(project, author, title, body, nil)
}

// CreateRequestWithAttachments posts a request with images.
func (s Store) CreateRequestWithAttachments(project, author, title string, body string, images []Attachment) (Request, error) {
	return s.CreateRequestForAgent(project, author, title, body, images, "")
}

// CreateRequestForAgent posts a request that the given agent should take
// (FEN-110: the iPhone picks the agent before writing the request). An empty
// agent leaves the choice to the project's workers.
func (s Store) CreateRequestForAgent(project, author, title string, body string, images []Attachment, agent string) (Request, error) {
	return s.CreateRequestWith(project, author, title, body, images, Choice{Agent: agent})
}

// Choice is the agent, model and reasoning effort a request asks for
// (FEN-145: picked in the composer instead of the project's Agents settings).
// Location, when local or cloud, overrides shared routing for that request
// only and must not rewrite routing.json. TitleKept keeps the supplied title
// instead of renaming it after the session.
type Choice struct {
	webhook   *WebhookConfig
	Agent     string `json:"agent"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
	Location  string `json:"run_location,omitempty"`
	TitleKept bool   `json:"title_kept,omitempty"`
}

var (
	modelPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/\[\]-]{0,119}$`)
	effortPattern = regexp.MustCompile(`^[a-z]{1,16}$`)
)

// Valid reports whether the choice names a known agent (or none) and a
// model and effort that are safe to pass on an agent's command line.
func (c Choice) Valid() bool {
	if c.Location != "" && c.Location != "local" && c.Location != "cloud" {
		return false
	}
	if c.Agent == "" {
		return c.Model == "" && c.Effort == ""
	}
	return Agents[c.Agent] && (c.Model == "" || modelPattern.MatchString(c.Model)) && (c.Effort == "" || effortPattern.MatchString(c.Effort))
}

// ModelCheck reports why agent can't run model on this computer (FEN-743),
// naming the models it can. threadrunner sets it from the agents' own
// model lists; where it is nil (tests) only the name's shape is checked.
var ModelCheck func(home, agent, model string) error

// ChoiceError is a refused agent and model choice, with the reason to show
// whoever asked. It counts as ErrInvalid.
type ChoiceError struct{ Reason string }

func (e *ChoiceError) Error() string        { return e.Reason }
func (e *ChoiceError) Is(target error) bool { return target == ErrInvalid }

// CheckChoice explains why a requested model can't be honoured: never run a
// thread on another model than the one asked for (FEN-743). A choice without
// a model is left to Valid.
func (s Store) CheckChoice(c Choice) error {
	if c.Model == "" {
		return nil
	}
	if c.Agent == "" {
		return &ChoiceError{"a model needs an agent: name the agent that should run " + strconv.Quote(c.Model)}
	}
	if !Agents[c.Agent] {
		return &ChoiceError{fmt.Sprintf("unknown agent %q", c.Agent)}
	}
	if !modelPattern.MatchString(c.Model) {
		return &ChoiceError{fmt.Sprintf("invalid model name %q", c.Model)}
	}
	// A Mac replica passes new requests on to the cloud computer, whose
	// agents run them; its own model lists don't apply.
	check := s.CheckModel
	if check == nil {
		check = ModelCheck
	}
	if check != nil && s.Role != "local" {
		if err := check(s.Home, c.Agent, c.Model); err != nil {
			return &ChoiceError{err.Error()}
		}
	}
	return nil
}

// CreateRequestWith posts a request for the chosen agent, model and effort.
func (s Store) CreateRequestWith(project, author, title string, body string, images []Attachment, choice Choice) (Request, error) {
	return s.createRequest(project, author, title, body, images, choice, nil, nil, nil)
}

// CreateRequestFrom is CreateRequestWith for a thread the owner agent files
// from the channel, keeping the person's own words (FEN-330).
func (s Store) CreateRequestFrom(project, author, title string, body string, images []Attachment, choice Choice, origin *Origin) (Request, error) {
	return s.createRequest(project, author, title, body, images, choice, nil, origin, nil)
}

// CreateRequestDispatched files a thread whose agent choose picks; asked is
// the agent and model the caller named (FEN-743: a model needs its agent,
// and the thread is refused rather than started on another agent).
func (s Store) CreateRequestDispatched(project, author, title, body string, images []Attachment, origin *Origin, asked Choice, choose func(Project, map[string]AgentLoad) string) (Request, error) {
	return s.createRequest(project, author, title, body, images, Choice{Agent: asked.Agent, Model: asked.Model}, nil, origin, choose)
}

// createRequest posts a request; from, when set, is the external author of
// Feedback (FEN-222).
func (s Store) createRequest(project, author, title string, body string, images []Attachment, choice Choice, from *External, origin *Origin, choose func(Project, map[string]AgentLoad) string) (Request, error) {
	agent := choice.Agent
	if err := s.CheckChoice(choice); err != nil {
		return Request{}, err
	}
	if !choice.Valid() {
		return Request{}, ErrInvalid
	}
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	attachments, err := s.validateAttachments(images)
	if err != nil {
		return Request{}, err
	}
	if origin != nil {
		o := *origin
		if o.Attachments, err = s.validateAttachments(o.Attachments); err != nil {
			return Request{}, err
		}
		if (o.Author != "" && !validText(o.Author, 80)) || (o.Body != "" && !validText(o.Body, maxBody)) {
			return Request{}, ErrInvalid
		}
		if len(o.Attachments) == 0 {
			o.Attachments = nil
		}
		origin = &o
	}
	p, err := s.Project(project)
	if err != nil {
		return Request{}, err
	}
	title = strings.TrimSpace(title)
	if err := validateRequestText("request title", title, maxTitle*4); err != nil {
		return Request{}, err
	}
	if count := utf8.RuneCountInString(title); count > maxTitle {
		return Request{}, fmt.Errorf("%w: request title is %d characters; maximum is %d", ErrInvalid, count, maxTitle)
	}
	if strings.ContainsAny(title, "\r\n") {
		return Request{}, fmt.Errorf("%w: request title must be a single line", ErrInvalid)
	}
	if err := validateRequestText("request author", author, 80); err != nil {
		return Request{}, err
	}
	if body != "" {
		if err := validateRequestText("request body", body, maxBody); err != nil {
			return Request{}, err
		}
	}
	if body == "" {
		body = title
	}
	if choose != nil {
		var loads map[string]AgentLoad
		if p.FixedAgent() == "" {
			loads, err = s.agentLoads()
			if err != nil {
				return Request{}, err
			}
		}
		agent = choose(p, loads)
		if agent != "" && !Agents[agent] {
			return Request{}, ErrInvalid
		}
		if choice.Model != "" && agent != choice.Agent {
			return Request{}, &ChoiceError{fmt.Sprintf("this project sends threads to %s, which can't run %s's model %q", agent, choice.Agent, choice.Model)}
		}
	}
	now := s.now()
	if s.Role != "" {
		highest, err := s.maxRequestNumber(project)
		if err != nil {
			return Request{}, err
		}
		if highest >= p.Next {
			p.Next = highest + 1
		}
		// The cloud computer gives out every number (FEN-332: the Mac sends
		// each write that creates a request there), so it counts on by one
		// (FEN-438). A local replica that still files one, as an older Mac
		// build offline could, keeps to odd numbers so it can't take the next
		// one the cloud gives out before the two sync. From FEN-292 to FEN-438
		// the cloud skipped every odd number for that split.
		if s.Role == "local" && p.Next%2 == 0 {
			p.Next++
		}
	}
	r := Request{Number: p.Next, Title: title, TitleKept: choice.TitleKept, Author: author, Agent: agent, Model: choice.Model, Effort: choice.Effort, Created: now,
		Messages: []Message{{UID: randomID(), ID: 1, Author: author, External: from, Body: body, At: now, Attachments: attachments}}, Origin: origin}
	if _, err = s.changeMain(project, func(channel *MainChannel) error {
		r.Trace = telemetry.NewTrace(channel.TelemetryID)
		channel.TelemetryID = r.Trace.ProjectID
		return nil
	}); err != nil {
		return Request{}, err
	}
	s.beginAt(p, &r, now, choice.Location)
	p.Next++
	if choice.webhook != nil {
		c := *choice.webhook
		c.Workspace = project
		if _, err = s.addWebhook(c, r); err != nil {
			return Request{}, err
		}
	}
	release := s.holdStart(r)
	if err = s.commit(s.requestPath(project, r.Number), r); err != nil {
		if release != nil {
			release()
		}
		return r, err
	}
	// The agent starts now; the project's next number is saved while it
	// does (a failed save is recovered from the request files).
	s.launch(p, r, release)
	return r, s.commit(filepath.Join(s.projectDir(project), "project.json"), p)
}

// Reply adds a comment without scheduling work. An agent response hands the
// request back to the person. Continue is an explicit scheduling action.
func (s Store) Reply(project string, n int, author, agent, body string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	if !validText(author, 80) || !validText(body, maxBody) || (agent != "" && !Agents[agent]) || len(r.Messages) >= 2000 {
		return r, ErrInvalid
	}
	if agent != "" && (r.Status != Working || len(r.Runs) > 1) {
		return r, ErrConflict
	}
	now := s.now()
	id := 1
	if len(r.Messages) > 0 {
		id = r.Messages[len(r.Messages)-1].ID + 1
	}
	message := Message{UID: randomID(), ID: id, Author: author, Agent: agent, Body: body, At: now}
	if agent != "" {
		message.RunID = r.Session
	}
	r.Messages = append(r.Messages, message)
	r.Updated = now
	if agent != "" {
		r.Status = NeedsYou
		r.Reclaim = false
		r.Closed = nil
		if r.Agent != agent {
			// A model belongs to its agent (FEN-743): the new one starts on
			// its own default.
			r.Model, r.Effort = "", ""
		}
		r.Agent = agent
		r.Delivered = id
		recordRun(&r, NeedsYou, now)
	}
	return r, s.commit(s.requestPath(project, n), r)
}

// Change sets a request's status (resolve, reopen). Reopening returns it to Needs you; a reply puts
// it back to work.
func (s Store) Change(project string, n int, status string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	now := s.now()
	switch status {
	case "":
		// Nothing to change: older clients still send tags here (FEN-326).
		return r, nil
	case Resolved:
		// A person may close a request whose run could not be confirmed
		// (unknown) too; reclaim then ends its session.
		if r.Status != NeedsYou && r.Status != Review && r.Status != Failed && r.Status != Unknown && r.Status != Resolved {
			return r, ErrConflict
		}
		if r.Status == Resolved {
			return r, nil
		}
		r.DoneAt = &now
		r.Reclaim = true
		r.Status = Resolved
		clearQuestion(&r)
	case NeedsYou:
		if r.Status != Resolved {
			return r, ErrConflict
		}
		r.Status, r.Reclaim, r.Closed = NeedsYou, false, nil
		r.DoneAt = nil
	default:
		return r, ErrInvalid
	}
	r.Updated = now
	return r, s.commit(s.requestPath(project, n), r)
}

// Release gives up a run whose session could not start (or has gone): the
// request fails, for the person to retry.
func (s Store) Release(project string, n int, session string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	if r.Session != session {
		return r, ErrConflict
	}
	r.Session, r.Delivered = "", 0
	if r.Status == Working {
		r.Status, r.Failure, r.FailureCode = Failed, "The session could not start", FailureCodeCouldNotStart
	}
	r.Updated = s.now()
	return r, s.commit(s.requestPath(project, n), r)
}

// RunningProject is one project's running requests, for the scheduler that
// watches their sessions.
type RunningProject struct {
	Project string    `json:"project"`
	Key     string    `json:"key"`
	Working int       `json:"working"`
	Active  []Request `json:"active"`
	// Stalled holds needs-you requests whose agent stopped without replying or
	// is asking a question in its session (THI-163);
	// they stop counting as running but resume if the agent works again.
	Stalled []Request `json:"stalled,omitempty"`
}

// Running lists every project's running and stalled requests with their
// threads, for the scheduler.
// The requests in Running's result are shared with a cache (FEN-468): callers
// read them and must not modify them.
func (s Store) Running() ([]RunningProject, error) {
	projects, err := s.Projects()
	if err != nil {
		return nil, err
	}
	running := []RunningProject{}
	for _, p := range projects {
		list, err := s.sharedRequests(p.ID)
		if err != nil {
			continue
		}
		q := RunningProject{Project: p.ID, Key: p.Key}
		for _, sum := range list {
			if sum.Status == Working || sum.Status == Unknown {
				q.Working++
				if active, err := s.sharedRequest(p.ID, sum.Number); err == nil {
					q.Active = append(q.Active, active)
				}
			}
			// The summary carries the runs, so only stalled requests are
			// read in full.
			if sum.Status == NeedsYou && sum.Stalled() {
				if r, err := s.sharedRequest(p.ID, sum.Number); err == nil && r.Stalled() {
					q.Stalled = append(q.Stalled, r)
				}
			}
		}
		running = append(running, q)
	}
	return running, nil
}

// ParseRef splits a reference such as FEN-42 into its key, in capitals, and
// number.
func ParseRef(ref string) (string, int, bool) {
	ref = strings.TrimSpace(ref)
	dash := strings.LastIndexByte(ref, '-')
	if dash < 1 {
		return "", 0, false
	}
	n, err := strconv.Atoi(ref[dash+1:])
	if err != nil || n < 1 {
		return "", 0, false
	}
	return strings.ToUpper(ref[:dash]), n, true
}

// ErrAmbiguousRef is a reference whose key more than one live project has
// (boards from before FEN-553 could give two projects the same key).
var ErrAmbiguousRef = fmt.Errorf("%w: more than one project has this key", ErrConflict)

// Find resolves a reference such as FEN-42 to its project and number,
// across the board. Code acting for one project resolves its references
// there first (FindIn); Find refuses to guess when two live projects
// share the key.
func (s Store) Find(ref string) (Project, int, error) {
	key, n, ok := ParseRef(ref)
	if !ok {
		return Project{}, 0, ErrNotFound
	}
	projects, err := s.Projects()
	if err != nil {
		return Project{}, 0, err
	}
	var found []Project
	for _, p := range projects {
		if p.Key == key {
			found = append(found, p)
		}
	}
	if len(found) > 1 {
		return Project{}, 0, ErrAmbiguousRef
	}
	if len(found) == 1 {
		if _, err := s.Request(found[0].ID, n); err == nil {
			return found[0], n, nil
		}
	}
	return Project{}, 0, ErrNotFound
}

// FindIn resolves a reference within one project: a reference with the
// project's key names that project's thread, or none, whatever other
// projects hold. A reference with another key is looked up with Find.
func (s Store) FindIn(project, ref string) (Project, int, error) {
	p, err := s.Project(project)
	if err != nil {
		return p, 0, err
	}
	key, n, ok := ParseRef(ref)
	if !ok {
		return Project{}, 0, ErrNotFound
	}
	if key != p.Key {
		return s.Find(ref)
	}
	if _, err := s.Request(p.ID, n); err != nil {
		return Project{}, 0, ErrNotFound
	}
	return p, n, nil
}

// SetRequestTrigger records which trigger opened a request (#570).
func (s Store) SetRequestTrigger(project string, n int, trigger string) error {
	trigger = strings.TrimSpace(trigger)
	if trigger == "" || len(trigger) > 64 {
		return ErrInvalid
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return err
	}
	r.Trigger = trigger
	return s.commit(s.requestPath(project, n), r)
}
