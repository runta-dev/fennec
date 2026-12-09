package fennecmobile

import (
	"encoding/json"
	"strconv"
	"sync"

	"fennec/internal/board"
)

// boardLists keeps the request lists board-watch sent, by workspace, for as
// long as the app's process lives (FEN-248). A new stream (back from the
// background, after a reconnect) says which rows the phone still has, and
// the cloud sends only what changed since instead of the whole list again,
// which was ~280 KB and a second or more on a phone's link. The app still
// gets a whole list first (merged here), so Swift sees no difference.
//
// It is memory only: nothing of the board stays on disk after sign-out, and
// a list kept for one account is never used for another.
type boardLists struct {
	mu    sync.Mutex
	token string
	lists map[string]*boardList
}

type boardList struct {
	order []int
	rows  map[int]json.RawMessage
}

// maxHaveBytes keeps the subscription line under the 64 KB line limit of
// cloud computers whose board-watch predates "have"; a longer list just
// asks for the whole list.
const maxHaveBytes = 60 << 10

// have returns the rows kept for workspace, by number, with their digests.
func (b *boardLists) have(token, workspace string) map[string]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.token != token {
		b.token, b.lists = token, nil
	}
	list := b.lists[workspace]
	if list == nil || len(list.order) == 0 {
		return nil
	}
	have := make(map[string]string, len(list.order))
	size := 0
	for _, n := range list.order {
		key, digest := strconv.Itoa(n), board.WatchRowDigest(list.rows[n])
		if size += len(key) + len(digest) + 6; size > maxHaveBytes {
			return nil
		}
		have[key] = digest
	}
	return have
}

// requestsEvent is a board-watch "requests" event (internal/board watch.go).
// The board names the workspace "project"; "workspace" is read first for a
// board that names it so.
type requestsEvent struct {
	Type      string            `json:"type"`
	Workspace string            `json:"workspace"`
	Project   string            `json:"project"`
	Reset     bool              `json:"reset,omitempty"`
	Requests  []json.RawMessage `json:"requests,omitempty"`
	Order     []int             `json:"order,omitempty"`
	Changed   []json.RawMessage `json:"changed,omitempty"`
}

func (e requestsEvent) id() string {
	if e.Workspace != "" {
		return e.Workspace
	}
	return e.Project
}

// apply records a requests event for token's account and returns what the
// app should get: the event itself, or, for a delta the app has no list to
// apply to yet (whole false: the first list of this stream), the whole list
// as a reset event. ok is false when the delta doesn't fit what is kept; the
// kept list is dropped then and the event passed on as it is.
func (b *boardLists) apply(token string, event requestsEvent, whole bool) (out []byte, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.token != token {
		b.token, b.lists = token, nil
	}
	if b.lists == nil {
		b.lists = map[string]*boardList{}
	}
	number := func(raw json.RawMessage) int {
		var head struct {
			Number int `json:"number"`
		}
		json.Unmarshal(raw, &head)
		return head.Number
	}
	if event.Reset {
		list := &boardList{rows: make(map[int]json.RawMessage, len(event.Requests))}
		for _, raw := range event.Requests {
			if n := number(raw); n > 0 {
				list.order = append(list.order, n)
				list.rows[n] = raw
			}
		}
		b.lists[event.id()] = list
		return nil, true
	}
	list := b.lists[event.id()]
	if list == nil {
		return nil, !whole
	}
	rows := make(map[int]json.RawMessage, len(event.Order))
	for _, raw := range event.Changed {
		if n := number(raw); n > 0 {
			rows[n] = raw
		}
	}
	all := make([]json.RawMessage, 0, len(event.Order))
	for _, n := range event.Order {
		raw, found := rows[n]
		if !found {
			if raw, found = list.rows[n]; !found {
				delete(b.lists, event.id())
				return nil, false
			}
			rows[n] = raw
		}
		all = append(all, raw)
	}
	list.order, list.rows = event.Order, rows
	if !whole {
		return nil, true
	}
	out, err := json.Marshal(map[string]any{"type": "requests", "workspace": event.id(), "reset": true, "requests": all})
	return out, err == nil
}
