package board

import (
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FEN-492 (#847): each agenda row shows how long ago it changed. A row that
// stands for a thread takes the thread's time on the client; any other row
// takes the time its line last changed in AGENDA.md, worked out here from
// the edit log and the snapshots kept from before each edit (.history/).
//
// A line's time is the newest edit whose "before" text didn't have the line
// as it is now (indent aside, so moving it under another item isn't a
// change; ticking its checkbox is). A line every kept snapshot already had
// is older than the history and gets no time rather than a wrong one.

// agendaLineKey is a line's words as the desktop parses an item (agenda.rs
// `blocks`): no indent, list marker or checkbox. Lines that aren't list
// items have no key.
func agendaLineKey(line string) string {
	t := strings.TrimSpace(line)
	rest, ok := "", false
	for _, m := range []string{"- ", "* ", "+ "} {
		if r, found := strings.CutPrefix(t, m); found {
			rest, ok = r, true
			break
		}
	}
	if !ok {
		return ""
	}
	for _, box := range []string{"[ ]", "[x]", "[X]"} {
		if r, found := strings.CutPrefix(rest, box); found && (r == "" || r[0] == ' ') {
			rest = r
			break
		}
	}
	return strings.TrimSpace(rest)
}

// agendaItemLines is a text's list-item lines as they compare across versions:
// trimmed, checkbox kept.
func agendaItemLines(text string) map[string]bool {
	out := map[string]bool{}
	for _, l := range strings.Split(text, "\n") {
		if agendaLineKey(l) != "" {
			out[strings.TrimSpace(l)] = true
		}
	}
	return out
}

// agendaLineTimes is when each item line of body last changed, keyed by
// agendaLineKey. changes are the document's logged edits, oldest first;
// snapshot reads the text a change's Before names (false when it is gone).
func agendaLineTimes(body string, changes []KnowledgeChange, snapshot func(string) (string, bool)) map[string]time.Time {
	pending := map[string]string{} // line → key, for lines not dated yet
	for _, l := range strings.Split(body, "\n") {
		if k := agendaLineKey(l); k != "" {
			pending[strings.TrimSpace(l)] = k
		}
	}
	out := map[string]time.Time{}
	for i := len(changes) - 1; i >= 0 && len(pending) > 0; i-- {
		c := changes[i]
		var before map[string]bool
		if c.Before != "" {
			text, ok := snapshot(c.Before)
			if !ok {
				break // older than the kept history
			}
			before = agendaItemLines(text)
		}
		for line, key := range pending {
			if before[line] {
				continue
			}
			if c.At.After(out[key]) {
				out[key] = c.At
			}
			delete(pending, line)
		}
	}
	return out
}

// agendaTimesCache keeps the last answer per document, until the document
// or its log changes (the tab reads the agenda each time the channel moves).
var agendaTimesCache = struct {
	sync.Mutex
	m map[string]agendaTimesEntry
}{m: map[string]agendaTimesEntry{}}

type agendaTimesEntry struct {
	stamp string
	times map[string]time.Time
}

func fileStamp(p string) string {
	info, err := os.Stat(p)
	if err != nil {
		return "-"
	}
	return info.ModTime().UTC().Format(time.RFC3339Nano) + "/" + strconv.FormatInt(info.Size(), 10)
}

// agendaTimes dates the lines of a project's AGENDA.md (its text as read).
func (s Store) agendaTimes(project, body string) map[string]time.Time {
	dir := s.knowledgeDir(project)
	_, doc := s.knowledgeFile(project, AgendaDoc)
	stamp := fileStamp(doc) + "|" + fileStamp(filepath.Join(dir, changeLog))
	agendaTimesCache.Lock()
	if e, ok := agendaTimesCache.m[dir]; ok && e.stamp == stamp {
		agendaTimesCache.Unlock()
		return e.times
	}
	agendaTimesCache.Unlock()
	changes, err := readChanges(dir, AgendaDoc)
	if err != nil {
		return nil
	}
	times := agendaLineTimes(body, changes, func(name string) (string, bool) {
		clean := path.Clean(name)
		if !strings.HasPrefix(clean, historyDir+"/") {
			return "", false
		}
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(clean)))
		return string(data), err == nil
	})
	agendaTimesCache.Lock()
	agendaTimesCache.m[dir] = agendaTimesEntry{stamp: stamp, times: times}
	agendaTimesCache.Unlock()
	return times
}
