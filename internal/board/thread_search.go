package board

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Thread search for the owner agent (FEN-350): find a project's threads by
// words in their title, the person's request and every message of the
// thread, filtered by status and time. The request files are the source of
// truth; what is kept here is only a parsed, lower-cased copy of each one,
// keyed by the file's identity like the summary cache (filecache.go), so a
// change by any process is a miss and nothing can drift.

// ThreadQuery is a search over one project's threads. An empty Text lists
// them, newest update first.
type ThreadQuery struct {
	Text string
	// Statuses keeps threads in any of these statuses (see ThreadStatuses);
	// empty keeps all.
	Statuses []string
	// Since and Until bound the thread's Updated time (Created with
	// ByCreated); zero is open.
	Since, Until time.Time
	ByCreated    bool
	Offset       int
	Limit        int
}

// ThreadHit is one thread found: what lists show, and where it matched.
type ThreadHit struct {
	Number           int
	Title            string
	Status           string
	Agent            string
	Created, Updated time.Time
	DoneAt           time.Time
	// Field names where Snippet comes from: "title", "request", or a
	// message ("message #4 by claude").
	Field   string
	Snippet string
}

// ThreadStatuses reads the status names people and agents use ("done",
// "needs-you", "open", ...) as the board's statuses. "open" is every status
// but resolved.
func ThreadStatuses(names []string) ([]string, error) {
	var out []string
	add := func(s ...string) {
		for _, x := range s {
			if !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	for _, name := range names {
		switch strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), "_", "-"), " ", "-") {
		case "":
		case "done", "resolved", "closed":
			add(Resolved)
		case "you", "needs-you", "asking", "waiting":
			add(NeedsYou)
		case "review", "in-review", "awaiting-review":
			add(Review)
		case "working", "running", "in-progress":
			add(Working)
		case "failed":
			add(Failed)
		case "unknown", "unconfirmed":
			add(Unknown)
		case "open", "active", "unresolved":
			add(NeedsYou, Failed, Review, Working, Unknown)
		default:
			return nil, fmt.Errorf("%w: unknown status %q (working, review, needs-you, failed, unknown, done, or open)", ErrInvalid, name)
		}
	}
	return out, nil
}

// searchField is one searchable text of a thread.
type searchField struct {
	name  string
	text  string // whitespace collapsed
	lower string
}

type threadDoc struct {
	key     fileKey
	deleted bool
	hit     ThreadHit
	latest  string
	fields  []searchField
}

var threadDocs sync.Map // request path -> threadDoc

func newField(name, text string) searchField {
	text = strings.Join(strings.Fields(text), " ")
	return searchField{name: name, text: text, lower: strings.ToLower(text)}
}

// threadDoc returns request n's searchable copy, reading the file only when
// it changed. Read only.
func (s Store) threadDoc(project string, n int) (threadDoc, error) {
	path := s.requestPath(project, n)
	key, err := statKey(path)
	if errors.Is(err, os.ErrNotExist) {
		threadDocs.Delete(path)
		return threadDoc{}, ErrNotFound
	}
	if err != nil {
		return threadDoc{}, err
	}
	if v, ok := threadDocs.Load(path); ok && v.(threadDoc).key == key {
		d := v.(threadDoc)
		if d.deleted {
			return threadDoc{}, ErrNotFound
		}
		return d, nil
	}
	var r Request
	if err := readJSON(path, &r); err != nil {
		return threadDoc{}, err
	}
	d := threadDoc{key: key, deleted: r.Deleted}
	if !r.Deleted {
		d.hit = ThreadHit{Number: r.Number, Title: r.Title, Status: r.Status, Agent: r.Agent, Created: r.Created, Updated: r.Updated}
		d.hit.DoneAt = r.CompletionTime()
		d.fields = append(d.fields, newField("title", r.Title))
		if r.Origin != nil && strings.TrimSpace(r.Origin.Body) != "" {
			d.fields = append(d.fields, newField("request", r.Origin.Body))
		}
		for i, m := range r.Messages {
			name := fmt.Sprintf("message #%d by %s", m.ID, m.Author)
			if i == 0 {
				name = "request"
				if r.Origin != nil {
					name = "request for the agent"
				}
			}
			d.fields = append(d.fields, newField(name, m.Body))
		}
		if r.Closed != nil {
			d.fields = append(d.fields, newField("close reason", r.Closed.Reason))
		}
		if r.Failure != "" {
			d.fields = append(d.fields, newField("failure", r.Failure))
		}
		if len(r.Messages) > 0 {
			d.latest = r.Messages[len(r.Messages)-1].Body
		}
	}
	threadDocs.Store(path, d)
	if d.deleted {
		return threadDoc{}, ErrNotFound
	}
	return d, nil
}

// SearchThreads finds a project's threads matching q: every word of q.Text
// must appear (ignoring case) somewhere in the thread. Threads whose title
// has the words come first, then the whole phrase, then the rest; ties go
// newest update first. It returns one page and how many matched in all.
func (s Store) SearchThreads(project string, q ThreadQuery) ([]ThreadHit, int, error) {
	if !projectID.MatchString(project) {
		return nil, 0, ErrNotFound
	}
	if _, err := s.Project(project); err != nil {
		return nil, 0, err
	}
	entries, err := os.ReadDir(filepath.Join(s.projectDir(project), "requests"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, 0, err
	}
	phrase := strings.ToLower(strings.Join(strings.Fields(q.Text), " "))
	words := strings.Fields(phrase)
	type found struct {
		hit   ThreadHit
		score int
	}
	var all []found
	for _, e := range entries {
		n, err := strconv.Atoi(strings.TrimSuffix(e.Name(), ".json"))
		if err != nil || n < 1 || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		d, err := s.threadDoc(project, n)
		if err != nil {
			continue
		}
		h := d.hit
		if len(q.Statuses) > 0 && !slices.Contains(q.Statuses, h.Status) {
			continue
		}
		at := h.Updated
		if q.ByCreated {
			at = h.Created
		}
		if (!q.Since.IsZero() && at.Before(q.Since)) || (!q.Until.IsZero() && !at.Before(q.Until)) {
			continue
		}
		if len(words) == 0 {
			h.Field, h.Snippet = "latest", cutAround(d.latest, 0, 160)
			all = append(all, found{hit: h})
			continue
		}
		score, ok := matchThread(d.fields, phrase, words, &h)
		if ok {
			all = append(all, found{hit: h, score: score})
		}
	}
	slices.SortStableFunc(all, func(a, b found) int {
		if a.score != b.score {
			return b.score - a.score
		}
		if c := b.hit.Updated.Compare(a.hit.Updated); c != 0 {
			return c
		}
		return b.hit.Number - a.hit.Number
	})
	total := len(all)
	from := min(max(q.Offset, 0), total)
	limit := q.Limit
	if limit <= 0 {
		limit = 20
	}
	to := min(total, from+limit)
	out := make([]ThreadHit, 0, to-from)
	for _, f := range all[from:to] {
		out = append(out, f.hit)
	}
	return out, total, nil
}

// matchThread checks that every word is somewhere in fields, scores the thread
// and puts the best snippet in h.
func matchThread(fields []searchField, phrase string, words []string, h *ThreadHit) (int, bool) {
	for _, w := range words {
		in := false
		for _, f := range fields {
			if strings.Contains(f.lower, w) {
				in = true
				break
			}
		}
		if !in {
			return 0, false
		}
	}
	score := 1
	if f := fields[0]; f.name == "title" {
		all := true
		for _, w := range words {
			all = all && strings.Contains(f.lower, w)
		}
		if all {
			score = 3
		}
	}
	// The snippet: the first field with the whole phrase, else the first
	// with the first word. The title is shown anyway, so prefer another
	// field when one has it.
	pick := func(needle string) (searchField, int) {
		var first searchField
		at := -1
		for _, f := range fields {
			if i := strings.Index(f.lower, needle); i >= 0 {
				if f.name != "title" {
					return f, i
				}
				if at < 0 {
					first, at = f, i
				}
			}
		}
		return first, at
	}
	f, i := pick(phrase)
	if i >= 0 {
		score = max(score, 2)
	} else {
		f, i = pick(words[0])
	}
	h.Field, h.Snippet = f.name, snippetAt(f, i)
	return score, true
}

// snippetAt is about 160 characters of f around byte i of its lower-cased
// text, in the original case when lower-casing kept the byte offsets.
func snippetAt(f searchField, i int) string {
	text := f.text
	if len(f.lower) != len(f.text) {
		text = f.lower
	}
	return cutAround(text, i, 160)
}

// cutAround returns about width characters of text around byte at, with … where
// it was cut.
func cutAround(text string, at, width int) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= width {
		return text
	}
	at = min(max(at, 0), len(text))
	before := utf8.RuneCountInString(text[:at])
	start := max(0, before-width/3)
	rs := []rune(text)
	end := min(len(rs), start+width)
	start = max(0, end-width)
	out := string(rs[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(rs) {
		out += "…"
	}
	return out
}
