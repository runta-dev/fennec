package board

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"
)

// cachedRequestIndex holds the sorted RequestIndex projection, its order-only
// revision hash, and per-item file mtimes for one version of a project's
// requests directory. Shared across readers: callers must clone returned slices
// and elements before handing them out.
type cachedRequestIndex struct {
	once     sync.Once
	items    []RequestListSummary
	mtimes   []int64
	ids      []int
	revision string
	err      error
}

type unsettledRequestIndex struct {
	numbers []int
	keys    []fileKey
	index   *cachedRequestIndex
}

// requestIndexes keeps the most recent built index per requests directory so
// bursts of paginated reads within the 1s coarse-mtime settling window still
// avoid re-sorting and re-hashing when no individual request file changed.
var requestIndexes sync.Map // requests dir -> unsettledRequestIndex

var emptyRequestIndex = func() *cachedRequestIndex {
	digest := sha256.Sum256([]byte("[]"))
	return &cachedRequestIndex{
		revision: hex.EncodeToString(digest[:16]),
	}
}()

func requestIndexStatusGroup(status string) int {
	switch status {
	case NeedsYou:
		return 0
	case Failed:
		return 1
	case Review:
		return 2
	case "unknown":
		return 3
	case Working:
		return 4
	default:
		return 5
	}
}

func (idx *cachedRequestIndex) build(entries []cachedSummary, sums []Summary) {
	idx.once.Do(func() {
		type indexedRow struct {
			row   RequestListSummary
			mtime int64
		}
		rows := make([]indexedRow, len(sums))
		for i := range sums {
			rows[i] = indexedRow{
				row:   requestListSummary(sums[i]),
				mtime: entries[i].key.mtime,
			}
		}
		sort.SliceStable(rows, func(left, right int) bool {
			lg, rg := requestIndexStatusGroup(rows[left].row.Status), requestIndexStatusGroup(rows[right].row.Status)
			if lg != rg {
				return lg < rg
			}
			return requestBefore(rows[left].row.Summary, rows[right].row.Summary)
		})
		// FEN-693: the revision names the order (which request is at which
		// offset), so paging stays consistent; not the rows' content. Running
		// requests rewrite theirs with every bit of output, which made a client
		// reading ~25 pages hit a conflict and start over again and again.
		// What changed in a row comes with the next `changes` read.
		order := make([]struct {
			Number int    `json:"n"`
			Status string `json:"s"`
		}, len(rows))
		items := make([]RequestListSummary, len(rows))
		mtimes := make([]int64, len(rows))
		ids := make([]int, len(rows))
		for i, r := range rows {
			items[i] = r.row
			mtimes[i] = r.mtime
			ids[i] = r.row.Number
			order[i].Number, order[i].Status = r.row.Number, r.row.Status
		}
		encoded, err := json.Marshal(order)
		if err != nil {
			idx.err = err
			return
		}
		digest := sha256.Sum256(encoded)
		idx.items = items
		idx.mtimes = mtimes
		idx.ids = ids
		idx.revision = hex.EncodeToString(digest[:16])
	})
}

func (u unsettledRequestIndex) matches(entries []cachedSummary) bool {
	if len(u.keys) != len(entries) {
		return false
	}
	for i, c := range entries {
		if u.numbers[i] != c.head.Number || u.keys[i] != c.key {
			return false
		}
	}
	return true
}

func (s Store) requestIndexData(project string) (*cachedRequestIndex, error) {
	list, err := s.requestList(project)
	if err != nil {
		return nil, err
	}
	if len(list.entries) == 0 {
		requestIndexes.Delete(filepath.Join(s.projectDir(project), "requests"))
		return emptyRequestIndex, nil
	}
	if list.settled && list.index != nil {
		list.index.build(list.entries, list.summaries())
		if list.index.err != nil {
			return nil, list.index.err
		}
		return list.index, nil
	}
	dir := filepath.Join(s.projectDir(project), "requests")
	if v, ok := requestIndexes.Load(dir); ok {
		cached := v.(unsettledRequestIndex)
		if cached.matches(list.entries) {
			if cached.index.err != nil {
				return nil, cached.index.err
			}
			return cached.index, nil
		}
	}
	idx := list.index
	if idx == nil {
		idx = &cachedRequestIndex{}
	}
	idx.build(list.entries, list.summaries())
	if idx.err != nil {
		return nil, idx.err
	}
	numbers := make([]int, len(list.entries))
	keys := make([]fileKey, len(list.entries))
	for i, c := range list.entries {
		numbers[i] = c.head.Number
		keys[i] = c.key
	}
	requestIndexes.Store(dir, unsettledRequestIndex{numbers: numbers, keys: keys, index: idx})
	return idx, nil
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func cloneMessagePtr(m *Message) *Message {
	if m == nil {
		return nil
	}
	c := *m
	if c.Previews != nil {
		c.Previews = slices.Clone(c.Previews)
	}
	if c.Attachments != nil {
		c.Attachments = slices.Clone(c.Attachments)
	}
	if c.External != nil {
		ext := *c.External
		if ext.Context != nil {
			ctx := *ext.Context
			ext.Context = &ctx
		}
		c.External = &ext
	}
	if c.Permission != nil {
		perm := *c.Permission
		c.Permission = &perm
	}
	if c.FeedbackReply != nil {
		fr := *c.FeedbackReply
		c.FeedbackReply = &fr
	}
	if c.Trace != nil {
		tr := *c.Trace
		c.Trace = &tr
	}
	return &c
}

func cloneSummary(s Summary) Summary {
	s.DoneAt = cloneTimePtr(s.DoneAt)
	s.RunningSince = cloneTimePtr(s.RunningSince)
	if s.Recovery != nil {
		rec := *s.Recovery
		if rec.Tried != nil {
			rec.Tried = slices.Clone(rec.Tried)
		}
		s.Recovery = &rec
	}
	if s.Runs != nil {
		runs := make([]Run, len(s.Runs))
		for i, run := range s.Runs {
			if run.InputUIDs != nil {
				run.InputUIDs = slices.Clone(run.InputUIDs)
			}
			run.Finished = cloneTimePtr(run.Finished)
			runs[i] = run
		}
		s.Runs = runs
	}
	if s.Links != nil {
		s.Links = slices.Clone(s.Links)
	}
	if s.Closed != nil {
		cl := *s.Closed
		s.Closed = &cl
	}
	if s.Question != nil {
		q := *s.Question
		if q.Items != nil {
			items := make([]QuestionItem, len(q.Items))
			for i, item := range q.Items {
				if item.Options != nil {
					item.Options = slices.Clone(item.Options)
				}
				items[i] = item
			}
			q.Items = items
		}
		s.Question = &q
	}
	if s.Answer != nil {
		a := *s.Answer
		if a.Picks != nil {
			picks := make([][]int, len(a.Picks))
			for i, p := range a.Picks {
				picks[i] = slices.Clone(p)
			}
			a.Picks = picks
		}
		if a.Allow != nil {
			allow := *a.Allow
			a.Allow = &allow
		}
		if a.Texts != nil {
			a.Texts = slices.Clone(a.Texts)
		}
		s.Answer = &a
	}
	if s.Ask != nil {
		ask := *s.Ask
		s.Ask = &ask
	}
	if s.Stop != nil {
		st := *s.Stop
		s.Stop = &st
	}
	if s.MacWait != nil {
		mw := *s.MacWait
		s.MacWait = &mw
	}
	s.Latest = cloneMessagePtr(s.Latest)
	return s
}

func cloneSummaries(src []Summary) []Summary {
	if len(src) == 0 {
		return []Summary{}
	}
	out := make([]Summary, len(src))
	for i := range src {
		out[i] = cloneSummary(src[i])
	}
	return out
}

func cloneRequestListSummary(row RequestListSummary) RequestListSummary {
	row.DoneAt = cloneTimePtr(row.DoneAt)
	row.RunningSince = cloneTimePtr(row.RunningSince)
	if row.Latest != nil {
		m := *row.Latest
		row.Latest = &m
	}
	if row.Runs != nil {
		row.Runs = slices.Clone(row.Runs)
	}
	return row
}
