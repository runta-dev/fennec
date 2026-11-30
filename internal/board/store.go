// Package board keeps projects, their requests and agent-written knowledge on
// the cloud computer, under ~/.fen/board. People post requests from Fennec;
// the Mac daemon hands queued requests to agents (see docs/desktop-app.md);
// agents answer with `fennec-terminal reply`.
package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// Request statuses.
const (
	Queued   = "queued"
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

// Agents that can work on requests (the cloud runtime's launchable agents).
var Agents = map[string]bool{"claude": true, "codex": true, "pi": true, "opencode": true, "kimi": true, "cursor": true, "grok": true, "agy": true, "inkwell": true}

type Tag struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type Worker struct {
	Agent string `json:"agent"`
	Model string `json:"model,omitempty"`
	On    bool   `json:"on"`
}

type Project struct {
	Deleted     bool     `json:"deleted,omitempty"`
	ID          string   `json:"id"`
	Org         string   `json:"org,omitempty"`
	Key         string   `json:"key"`
	Next        int      `json:"next"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Repository  string   `json:"repository,omitempty"`
	Color       string   `json:"color"`
	Icon        string   `json:"icon,omitempty"`
	Tags        []Tag    `json:"tags"`
	Queue       int      `json:"queue"`
	Paused      bool     `json:"paused"`
	Order       []int    `json:"order,omitempty"`
	Slots       []Slot   `json:"slots,omitempty"`
	Workers     []Worker `json:"workers"`
	// Channels are where outside messages become this project's requests
	// (FEN-228, Settings › Channels).
	Channels []Channel `json:"channels,omitempty"`
	// Position is where the project sits in the project list, from 1; 0 is
	// unplaced, after the placed ones by creation time (FEN-281: dragged in
	// the desktop rail).
	Position int       `json:"position,omitempty"`
	Created  time.Time `json:"created"`
}

type Message struct {
	FollowUp    bool         `json:"follow_up,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	UID         string       `json:"uid,omitempty"`
	RunID       string       `json:"run_id,omitempty"`
	ID          int          `json:"id"`
	Author      string       `json:"author"`
	Agent       string       `json:"agent,omitempty"`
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
	// Deleted is a replicated tombstone (FEN-5): the request is gone from its
	// queue everywhere, and later edits from offline replicas cannot bring it back.
	Deleted bool   `json:"deleted,omitempty"`
	Number  int    `json:"number"`
	Title   string `json:"title"`
	// Tag is the request's first tag; builds before THI-133 know only it.
	Tag string `json:"tag"`
	// Tags are all of the request's tags, Tag first, in the project's tag
	// order; empty while it has just Tag. Read them with TagList.
	Tags []string `json:"tags,omitempty"`
	// TagAuto marks a tag nobody chose: the project's first tag, given when
	// the request was posted without one. The agent working on the request
	// replaces it with the tag that fits (see AutoTag); a person's choice
	// clears it and then stands.
	TagAuto  bool      `json:"tag_auto,omitempty"`
	Status   string    `json:"status"`
	Author   string    `json:"author"`
	Created  time.Time `json:"created"`
	Updated  time.Time `json:"updated"`
	QueuedAt time.Time `json:"queued_at,omitempty"`
	Failure  string    `json:"failure,omitempty"`
	// The agent and session working on it, once a worker has taken it.
	Agent string `json:"agent,omitempty"`
	// Model and Effort are what the person picked in the composer with the
	// agent (FEN-145); empty means the agent's own default.
	Model       string `json:"model,omitempty"`
	Effort      string `json:"effort,omitempty"`
	Session     string `json:"session,omitempty"`
	RunLocation string `json:"run_location,omitempty"`
	Runs        []Run  `json:"runs,omitempty"`
	Offer       *Offer `json:"offer,omitempty"`
	Votes       int    `json:"votes,omitempty"`
	// Links are this request's explicit links to other requests of its
	// queue (see links.go); backlinks and mentions are derived.
	Links []Link `json:"links,omitempty"`
	// Reclaim is set when a person marks the request done: its agent sessions
	// are ended once their agents stop. Requests resolved earlier keep theirs.
	Reclaim bool `json:"reclaim,omitempty"`
	// Closed is set when the agent closed the request with a reason
	// instead of handing it over for review (FEN-220).
	Closed *Closure `json:"closed,omitempty"`
	// Question is what the agent of an asking run is asking in its session,
	// and Answer a person's answer to it on its way there (THI-176).
	Question *Question `json:"question,omitempty"`
	Answer   *Answer   `json:"answer,omitempty"`
	// Messages up to this ID have reached Session.
	Delivered int       `json:"delivered,omitempty"`
	Messages  []Message `json:"messages,omitempty"`
}

// Summary is a request without its thread, for lists.
type Summary struct {
	Request
	Replies int      `json:"replies"`
	Latest  *Message `json:"latest,omitempty"`
}

type Store struct {
	Home string
	Now  func() time.Time
	Role string
	// Namespace isolates Mac replicas; cloud stores keep the legacy root.
	Namespace string
}

var (
	projectID  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	projectKey = regexp.MustCompile(`^[A-Z0-9]{1,6}$`)
	tagID      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,23}$`)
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

// DefaultTags are a new project's tags.
var DefaultTags = []Tag{{"bug", "Bug"}, {"feature", "Feature"}, {"discussion", "Discussion"}}

func (s Store) root() string {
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
	return func() { syscall.Flock(int(file.Fd()), syscall.LOCK_UN); file.Close() }, nil
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(append(data, '\n')); err != nil {
		temp.Close()
		return err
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
	err := readJSON(filepath.Join(s.projectDir(id), "project.json"), &p)
	if err == nil && p.Deleted {
		return p, ErrNotFound
	}
	return p, err
}

// ErrLastProject refuses to delete the board's only project (FEN-231): Fennec
// always keeps at least one, so there is no "create your first project" page.
var ErrLastProject = fmt.Errorf("%w: the last project can't be deleted", ErrConflict)

// DeleteProject persists a replicated tombstone. Existing sessions and files
// remain intact, while the queue and its requests are no longer accessible.
// The last project stays (ErrLastProject).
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
	p.Deleted = true
	return s.commit(filepath.Join(s.projectDir(id), "project.json"), p)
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
		p.Queue >= 1 && p.Queue <= 10 && len(p.Tags) >= 1 && len(p.Tags) <= 12 && len(p.Workers) >= 1 && len(p.Workers) <= 12
	if !ok {
		return ErrInvalid
	}
	seen := map[string]bool{}
	for _, t := range p.Tags {
		if !tagID.MatchString(t.ID) || seen[t.ID] || strings.TrimSpace(t.Label) == "" || utf8.RuneCountInString(t.Label) > 24 {
			return ErrInvalid
		}
		seen[t.ID] = true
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
	return validChannels(p.Channels, seen)
}

// CreateProject adds a project with default tags, a queue of 3 and the given
// worker. Its id comes from the name, made unique.
func (s Store) CreateProject(p Project) (Project, error) {
	unlock, err := s.lock()
	if err != nil {
		return p, err
	}
	defer unlock()
	base := slug(p.Name)
	if base == "" {
		base = "project"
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
	return s.addProject(p)
}

// StarterProjectID is the queue a new board starts with (THI-177), so a new
// user sees where requests go before creating a queue of their own. Its icon
// is Fennec's. The id is fixed: two devices that both add it end up with one
// queue.
const StarterProjectID = "starter"

// AddStarterProject adds the starter queue when the board has no live queue
// and reports whether it did. Fennec always keeps at least one (FEN-231):
// DeleteProject refuses the last one, and this puts one back if replicas
// deleted the last two at once. A deleted starter's tombstone stays; the
// replacement takes the first free id of starter, starter-2, …, which replicas
// holding the same board agree on.
func (s Store) AddStarterProject(name, description string) (bool, error) {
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
	_, err = s.addProject(Project{ID: id, Key: "TASK", Name: name, Description: description})
	return err == nil, err
}

// HasProjects reports whether the board has a live project. A read error
// counts as having one, so callers skip work they'd retry later anyway.
func (s Store) HasProjects() bool {
	live, err := s.liveProjectIDs()
	return err != nil || len(live) > 0
}

// liveProjectIDs lists the projects that aren't deleted.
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

// addProject fills a new project's defaults and saves it. It runs under the
// board lock with p.ID already chosen.
func (s Store) addProject(p Project) (Project, error) {
	if p.Key == "" {
		p.Key = KeyFrom(p.Name)
	}
	if p.Color == "" {
		p.Color = "#f38d25"
	}
	if len(p.Tags) == 0 {
		p.Tags = append([]Tag(nil), DefaultTags...)
	}
	if p.Queue == 0 {
		p.Queue = 3
	}
	if len(p.Workers) == 0 {
		p.Workers = []Worker{{Agent: "claude", On: true}}
	}
	p.Next, p.Created = 1, s.now()
	if s.Role != "" {
		for i := 0; i < p.Queue; i++ {
			p.Slots = append(p.Slots, Slot{ID: fmt.Sprintf("slot-%d", i), Index: i, Owner: s.Role})
		}
	}
	if err := validProject(p); err != nil {
		return p, err
	}
	return p, s.commit(filepath.Join(s.projectDir(p.ID), "project.json"), p)
}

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
	next.ID, next.Next, next.Created, next.Order = p.ID, p.Next, p.Created, p.Order
	next.Position = p.Position // ReorderProjects owns it (FEN-281)
	next.Slots = p.Slots
	next.Deleted = p.Deleted
	next.Channels = pruneChannelTags(next.Channels, next.Tags)
	if s.Role != "" {
		for i := len(next.Slots); i < next.Queue; i++ {
			next.Slots = append(next.Slots, Slot{ID: fmt.Sprintf("slot-%d", i), Index: i, Owner: s.Role})
		}
	}
	if err = validProject(next); err != nil {
		return p, err
	}
	return next, s.commit(filepath.Join(s.projectDir(id), "project.json"), next)
}

// ---------- requests ----------

func (s Store) Requests(project string) ([]Summary, error) {
	if _, err := s.Project(project); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(s.projectDir(project), "requests"))
	if errors.Is(err, os.ErrNotExist) {
		return []Summary{}, nil
	}
	if err != nil {
		return nil, err
	}
	list := []Summary{}
	for _, entry := range entries {
		n, err := strconv.Atoi(strings.TrimSuffix(entry.Name(), ".json"))
		if err != nil || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		sum, _, err := s.summary(project, n)
		if err != nil {
			continue
		}
		list = append(list, sum)
	}
	p, _ := s.Project(project)
	sortRequests(list, p.Order)
	return list, nil
}

func summarize(r Request) Summary {
	sum := Summary{Request: r, Replies: max(0, len(r.Messages)-1)}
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
	return r, err
}

func validText(text string, limit int) bool {
	return strings.TrimSpace(text) != "" && len(text) <= limit && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// CreateRequest posts a request; it waits as Queued for a worker.
func (s Store) CreateRequest(project, author, title, tag, body string) (Request, error) {
	var tags []string
	if tag != "" {
		tags = []string{tag}
	}
	return s.CreateRequestWithAttachments(project, author, title, tags, body, nil)
}

// CreateRequestWithAttachments posts a request with tags (ids or labels); no
// tags leave a placeholder for the agent that takes it (TagAuto).
func (s Store) CreateRequestWithAttachments(project, author, title string, tags []string, body string, images []Attachment) (Request, error) {
	return s.CreateRequestForAgent(project, author, title, tags, body, images, "")
}

// CreateRequestForAgent posts a request that the given agent should take
// (FEN-110: the iPhone picks the agent before writing the request). An empty
// agent leaves the choice to the queue's workers.
func (s Store) CreateRequestForAgent(project, author, title string, tags []string, body string, images []Attachment, agent string) (Request, error) {
	return s.CreateRequestWith(project, author, title, tags, body, images, Choice{Agent: agent})
}

// Choice is the agent, model and reasoning effort a request asks for
// (FEN-145: picked in the composer instead of the queue's Agents settings).
type Choice struct {
	Agent  string `json:"agent"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

var (
	modelPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/\[\]-]{0,119}$`)
	effortPattern = regexp.MustCompile(`^[a-z]{1,16}$`)
)

// Valid reports whether the choice names a known agent (or none) and a
// model and effort that are safe to pass on an agent's command line.
func (c Choice) Valid() bool {
	if c.Agent == "" {
		return c.Model == "" && c.Effort == ""
	}
	return Agents[c.Agent] && (c.Model == "" || modelPattern.MatchString(c.Model)) && (c.Effort == "" || effortPattern.MatchString(c.Effort))
}

// CreateRequestWith posts a request for the chosen agent, model and effort.
func (s Store) CreateRequestWith(project, author, title string, tags []string, body string, images []Attachment, choice Choice) (Request, error) {
	return s.createRequest(project, author, title, tags, body, images, choice, nil)
}

// createRequest posts a request; from, when set, is the external author of
// Feedback (FEN-222), and the request is tagged Feedback plus its channel.
func (s Store) createRequest(project, author, title string, tags []string, body string, images []Attachment, choice Choice, from *External) (Request, error) {
	agent := choice.Agent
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
	p, err := s.Project(project)
	if err != nil {
		return Request{}, err
	}
	title = strings.TrimSpace(title)
	if from != nil {
		tags = append(ensureFeedbackTags(&p, from.Channel), tags...)
	}
	auto := len(tags) == 0
	if auto {
		tags = []string{p.Tags[0].ID}
	}
	tags, ok := TagsFor(p, tags)
	if !ok || !validText(title, maxTitle*4) || utf8.RuneCountInString(title) > maxTitle || strings.ContainsAny(title, "\r\n") ||
		!validText(author, 80) || (body != "" && !validText(body, maxBody)) {
		return Request{}, ErrInvalid
	}
	if body == "" {
		body = title
	}
	now := s.now()
	if s.Role != "" {
		list, err := s.Requests(project)
		if err != nil {
			return Request{}, err
		}
		for _, item := range list {
			if item.Number >= p.Next {
				p.Next = item.Number + 1
			}
		}
		want := 1
		if s.Role == "cloud" {
			want = 0
		}
		if p.Next%2 != want {
			p.Next++
		}
	}
	r := Request{Number: p.Next, Title: title, TagAuto: auto, Status: Queued, Author: author, Agent: agent, Model: choice.Model, Effort: choice.Effort, Created: now, Updated: now, QueuedAt: now,
		Messages: []Message{{UID: randomID(), ID: 1, Author: author, External: from, Body: body, At: now, Attachments: attachments}}}
	r.setTags(tags)
	p.Next++
	if err = s.commit(s.requestPath(project, r.Number), r); err != nil {
		return r, err
	}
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
		r.Agent = agent
		r.Delivered = id
		recordRun(&r, NeedsYou, now)
	}
	return r, s.commit(s.requestPath(project, n), r)
}

// Change sets a request's tags (all of them, ids or labels; nil keeps them)
// or status (resolve, reopen). Reopening returns it to Needs you; a reply puts
// it back in the queue.
func (s Store) Change(project string, n int, tags []string, status string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	p, err := s.Project(project)
	if err != nil {
		return Request{}, err
	}
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	if tags != nil {
		ids, ok := TagsFor(p, tags)
		if !ok {
			return r, ErrInvalid
		}
		r.setTags(ids)
		r.TagAuto = false
	}
	switch status {
	case "":
	case Resolved:
		// A person may close a request whose run could not be confirmed
		// (unknown) too; reclaim then ends its session.
		if r.Status != NeedsYou && r.Status != Review && r.Status != Failed && r.Status != Unknown && r.Status != Resolved {
			return r, ErrConflict
		}
		r.Reclaim = r.Reclaim || r.Status != Resolved
		r.Status = Resolved
		clearQuestion(&r)
	case NeedsYou:
		if r.Status != Resolved {
			return r, ErrConflict
		}
		r.Status, r.Reclaim, r.Closed = NeedsYou, false, nil
	default:
		return r, ErrInvalid
	}
	r.Updated = s.now()
	return r, s.commit(s.requestPath(project, n), r)
}

// Claim gives a queued request to a session. It fails if someone else took
// it first, so two dispatchers never start two agents for one request.
func (s Store) Claim(project string, n int, session, agent string) (Request, error) {
	return s.ClaimAt(project, n, session, agent, "cloud")
}

func (s Store) ClaimAt(project string, n int, session, agent, location string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	if !sessionRef.MatchString(session) || !Agents[agent] || (location != "local" && location != "cloud") {
		return r, ErrInvalid
	}
	if r.Status != Queued {
		return r, ErrConflict
	}
	if len(r.Messages) == 0 || !s.AttachmentsReady(r) {
		return r, ErrConflict
	}
	p, err := s.Project(project)
	if err != nil {
		return r, err
	}
	list, err := s.Requests(project)
	if err != nil {
		return r, err
	}
	working, first := 0, 0
	for _, item := range list {
		if item.Status == Working || item.Status == Unknown {
			working++
		}
		if item.Status == Queued && first == 0 {
			candidate, readErr := s.Request(project, item.Number)
			if readErr != nil {
				return r, readErr
			}
			if len(candidate.Messages) > 0 && s.AttachmentsReady(candidate) {
				first = item.Number
			}
		}
	}
	if p.Paused || working >= p.Queue || first != n {
		return r, ErrConflict
	}
	if err = s.validateDispatch(p, list, n, agent, location, session); err != nil {
		return r, err
	}
	r.Status, r.Session, r.Agent = Working, session, agent
	r.RunLocation = location
	inputs := []string{}
	for _, m := range r.Messages {
		inputs = append(inputs, m.UID)
	}
	r.Runs = append(r.Runs, Run{ID: session, Agent: agent, InputUIDs: inputs, InputAfter: r.Delivered, Session: session, Location: location, State: "starting", Started: s.now()})
	if len(r.Messages) > 0 {
		r.Delivered = r.Messages[len(r.Messages)-1].ID
	}
	r.Updated = s.now()
	return r, s.commit(s.requestPath(project, n), r)
}

// Release returns a claimed request to the queue when its session could not
// start (or has gone), so the next pass starts a new one.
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
		r.Status, r.Failure = Failed, "The session could not start"
	}
	r.Updated = s.now()
	return r, s.commit(s.requestPath(project, n), r)
}

// QueueProject is one project's slots and waiting requests, oldest first.
type QueueProject struct {
	Project string    `json:"project"`
	Key     string    `json:"key"`
	Limit   int       `json:"limit"`
	Working int       `json:"working"`
	Paused  bool      `json:"paused"`
	Workers []Worker  `json:"workers"`
	Queued  []Request `json:"queued"`
	Active  []Request `json:"active"`
	// Stalled holds needs-you requests whose agent stopped without replying or
	// is asking a question in its session (THI-163);
	// they leave the running slots but resume if the agent works again.
	Stalled []Request `json:"stalled,omitempty"`
}

// Queue lists every project's waiting requests with their threads, for the
// dispatcher.
func (s Store) Queue() ([]QueueProject, error) {
	projects, err := s.Projects()
	if err != nil {
		return nil, err
	}
	queue := []QueueProject{}
	for _, p := range projects {
		list, err := s.sharedRequests(p.ID)
		if err != nil {
			continue
		}
		q := QueueProject{Project: p.ID, Key: p.Key, Limit: p.Queue, Paused: p.Paused, Workers: p.Workers, Queued: []Request{}}
		for _, sum := range list {
			if sum.Status == Working || sum.Status == Unknown {
				q.Working++
				if active, err := s.Request(p.ID, sum.Number); err == nil {
					q.Active = append(q.Active, active)
				}
			}
			// The summary carries the runs, so only stalled requests are
			// read in full.
			if sum.Status == NeedsYou && sum.Stalled() {
				if r, err := s.Request(p.ID, sum.Number); err == nil && r.Stalled() {
					q.Stalled = append(q.Stalled, r)
				}
			}
		}
		for i := 0; i < len(list); i++ {
			if list[i].Status == Queued {
				if r, err := s.Request(p.ID, list[i].Number); err == nil {
					q.Queued = append(q.Queued, r)
				}
			}
		}
		queue = append(queue, q)
	}
	return queue, nil
}

// Find resolves a reference such as FEN-42 to its project and number.
func (s Store) Find(ref string) (Project, int, error) {
	dash := strings.LastIndexByte(ref, '-')
	n, err := strconv.Atoi(ref[dash+1:])
	if dash < 1 || err != nil || n < 1 {
		return Project{}, 0, ErrNotFound
	}
	key := strings.ToUpper(ref[:dash])
	projects, err := s.Projects()
	if err != nil {
		return Project{}, 0, err
	}
	for _, p := range projects {
		if p.Key == key {
			if _, err := s.Request(p.ID, n); err == nil {
				return p, n, nil
			}
		}
	}
	return Project{}, 0, ErrNotFound
}
