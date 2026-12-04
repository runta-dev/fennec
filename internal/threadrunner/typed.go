package threadrunner

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"fennec/internal/board"
	"fennec/internal/chatlog"
	"fennec/internal/transcript"
)

// SessionLog reads what an agent's own log recorded after a cursor (see
// chatlog.Reader.Since).
type SessionLog interface {
	Since(address, session string, c chatlog.Cursor) ([]transcript.Item, chatlog.Cursor, error)
}

// TypedMirror copies what the person types straight into a request's session
// (the agent's TUI, or the phone's session composer) into the request's
// thread (FEN-279). Before, only thread replies were in the thread: a
// follow-up typed in the TUI, and the work it started, never showed there,
// and a request in review stayed in review while its agent worked again
// (FEN-41).
//
// A session's log is read when herdr-core reports a new status for it (a
// prompt typed into an idle agent starts a turn), and every WorkingPoll while
// it works (a message typed mid-turn does not change the status). Cursors
// are kept on disk, so a restart neither replays nor skips a log.
type TypedMirror struct {
	Log         SessionLog
	Dir         string        // cursor files, one per session
	WorkingPoll time.Duration // zero means 10s

	mu     sync.Mutex
	status map[string]time.Time // session -> status time last read at
	read   map[string]time.Time // session -> when last read
}

func NewTypedMirror(log SessionLog, dir string) *TypedMirror {
	return &TypedMirror{Log: log, Dir: dir}
}

func (m *TypedMirror) due(v Session, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status == nil {
		m.status, m.read = map[string]time.Time{}, map[string]time.Time{}
	}
	poll := m.WorkingPoll
	if poll == 0 {
		poll = 10 * time.Second
	}
	last, seen := m.read[v.ID]
	if seen && m.status[v.ID].Equal(v.StatusAt) && !(v.Status == "working" && now.Sub(last) >= poll) {
		return false
	}
	m.status[v.ID], m.read[v.ID] = v.StatusAt, now
	return true
}

func (m *TypedMirror) cursorPath(session string) string {
	return filepath.Join(m.Dir, session+".json")
}

func (m *TypedMirror) cursor(session string) chatlog.Cursor {
	var c chatlog.Cursor
	if raw, err := os.ReadFile(m.cursorPath(session)); err == nil {
		json.Unmarshal(raw, &c)
	}
	return c
}

func (m *TypedMirror) save(session string, c chatlog.Cursor) error {
	if err := os.MkdirAll(m.Dir, 0700); err != nil {
		return err
	}
	raw, _ := json.Marshal(c)
	tmp := m.cursorPath(session) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, m.cursorPath(session))
}

// mirrorTyped runs the mirror over the live sessions of this location's
// requests and reports whether any thread changed.
func (s Runner) mirrorTyped(listed []Session, now time.Time) bool {
	m := s.Typed
	if m == nil || m.Log == nil {
		return false
	}
	var due []Session
	for _, v := range listed {
		if v.State == "live" && v.ID != "" && v.Address != "" && m.due(v, now) {
			due = append(due, v)
		}
	}
	if len(due) == 0 {
		return false
	}
	type owner struct {
		project board.Project
		number  int
		updated time.Time
	}
	owners := map[string]owner{}
	projects, err := s.Store.Projects()
	if err != nil {
		s.report(err)
		return false
	}
	for _, p := range projects {
		list, err := s.Store.Requests(p.ID)
		if err != nil {
			s.report(err)
			continue
		}
		for _, r := range list {
			if r.Session == "" || len(r.Runs) == 0 || r.RunLocation != s.Store.Role {
				continue
			}
			id := r.ExecutionSession()
			if o, ok := owners[id]; !ok || r.Updated.After(o.updated) {
				owners[id] = owner{p, r.Number, r.Updated}
			}
		}
	}
	changed := false
	for _, v := range due {
		o, ok := owners[v.ID]
		if !ok {
			continue
		}
		items, next, err := m.Log.Since(v.Address, v.ID, m.cursor(v.ID))
		// A session that was just started (FEN-332: by the write that filed
		// its request, in another process) can be live before its agent
		// has written its log: nothing was typed yet, so read it next time.
		// The log is read through a shell, so the error is stat's message.
		if err != nil && strings.Contains(err.Error(), "No such file or directory") {
			continue
		}
		if err != nil {
			s.report(err)
			continue
		}
		var typed []board.Typed
		for _, item := range items {
			at := time.UnixMilli(item.Time)
			if item.Time == 0 {
				at = time.Time{}
			}
			// Fennec's own deliveries (prompts, steers, answers, events) are
			// known by what was sent to this terminal or session, never by
			// their wording (FEN-937).
			if item.Kind == "user" && !board.SentByFennec(s.Store.Home, []string{v.Address, v.ID}, item.Text, at) {
				typed = append(typed, board.Typed{Body: item.Text, Images: s.importImages(item.Images), At: at})
			}
		}
		if len(typed) > 0 {
			_, wrote, err := s.Store.TypedInSession(o.project.ID, o.number, v.ID, typed)
			if err != nil {
				// Keep the cursor: the next read tries these again.
				s.report(err)
				continue
			}
			changed = changed || wrote
		}
		s.report(m.save(v.ID, next))
	}
	return changed
}

// importImages stores the images of a message from the agent's log (data:
// URLs, as Claude Code and Codex record pasted images) as board attachments,
// so the thread shows what was pasted in the TUI. One that cannot be read is
// left out; the rest of the message still joins the thread.
func (s Runner) importImages(urls []string) []board.Attachment {
	out := []board.Attachment{}
	for _, u := range urls {
		if len(out) == board.MaxAttachments {
			break
		}
		meta, payload, ok := strings.Cut(u, ",")
		if !ok || !strings.HasPrefix(meta, "data:image/") || !strings.HasSuffix(meta, ";base64") {
			s.report(errors.New("typed in session: image is not a data URL"))
			continue
		}
		data, err := base64.StdEncoding.DecodeString(payload)
		if err == nil {
			var a board.Attachment
			if a, err = s.Store.ImportImage(data); err == nil {
				out = append(out, a)
				continue
			}
		}
		s.report(errors.New("typed in session: image skipped: " + err.Error()))
	}
	return out
}
