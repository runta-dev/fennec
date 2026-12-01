package wrapped

import (
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// SessionMeta is one session's metadata for local analyses outside the
// year in review (fen diagnose). It holds counts, record times and a hash of
// the working folder only: no message text and no path.
type SessionMeta struct {
	Agent string
	// ID is the agent's own session ID (a file name or conversation ID; no
	// path), so the person's own agent can find the session locally.
	ID string
	// Project is the SHA-256 hex of the working folder (or Cursor workspace
	// ID), or "" when the log records none.
	Project string
	// FolderName is the working folder's last path element, filled only
	// when SessionOptions.FolderNames is set and the log records a folder.
	FolderName string
	// FolderBacked is set when Project hashes a real working folder (Cursor
	// workspaces resolve through workspace.json), not a bare workspace ID.
	FolderBacked bool
	// Times are the session's record times in Unix milliseconds.
	Times []int64
	// UserWords is the word count of each of the person's messages, in order.
	UserWords []int
	// Turns, QuickReturns and LongWaits follow Attention: measured turns,
	// waits of QuickReturn or less, and waits of LongWait or more that
	// outlast their turn.
	Turns, QuickReturns, LongWaits int
	Interrupted                    int
	Unfinished                     bool
	// Tokens is the session's recorded token total, or 0 when none.
	Tokens int64
	// Messages are the person's messages in time order, with timing only.
	Messages []MessageMeta
}

// MessageMeta is one of the person's messages: its 0-based index among the
// person's messages in the session (the "turn index"), word count, when it
// was sent, whether the log marks it as sent while the agent worked, when
// the agent's last record before the next message came (0 if none), and
// when the next message came (0 for the last one).
type MessageMeta struct {
	Index     int
	Words     int
	At        int64
	Steer     bool
	AgentDone int64
	NextAt    int64
}

func messages(s session) []MessageMeta {
	var out []MessageMeta
	for _, e := range s.events {
		switch e.kind {
		case 'u':
			if n := len(out); n > 0 {
				out[n-1].NextAt = e.ms
			}
			m := MessageMeta{Index: len(out), At: e.ms, Steer: e.steer}
			if len(out) < len(s.userWords) {
				m.Words = s.userWords[len(out)]
			}
			out = append(out, m)
		case 'a', 't', 'e':
			if n := len(out); n > 0 {
				out[n-1].AgentDone = e.ms
			}
		}
	}
	return out
}

// SessionOptions picks the year and whether folder names are kept.
type SessionOptions struct {
	Year     int
	Location *time.Location
	// FolderNames keeps each working folder's last path element. Off by
	// default; the full path is never kept either way.
	FolderNames bool
}

// folderNames, when not nil, collects hash -> folder base name ("" unless
// keepNames) for every folder key while CollectSessions runs.
var (
	namesMu     sync.Mutex
	folderNames map[string]string
	keepNames   bool
)

func rememberFolderName(kind, value, key string) {
	if kind != "folder" || key == "" {
		return
	}
	namesMu.Lock()
	defer namesMu.Unlock()
	if folderNames == nil {
		return
	}
	folderNames[key] = ""
	if keepNames {
		if base := filepath.Base(filepath.Clean(value)); base != "." && base != string(filepath.Separator) {
			folderNames[key] = base
		}
	}
}

var collectNames sync.Mutex

// CollectSessions reads every agent's local logs under home for the year
// and returns each session's metadata, agents in Agents order and sessions
// in the order their source reads them.
func CollectSessions(home string, opt SessionOptions) []SessionMeta {
	if opt.Location == nil {
		opt.Location = time.Local
	}
	inYear := func(ms int64) bool { return ms > 0 && time.UnixMilli(ms).In(opt.Location).Year() == opt.Year }
	sources := map[string]func(string, func(int64) bool) agentData{
		"claude": collectClaude, "codex": collectCodex, "cursor": collectCursor, "grok": collectGrok,
		"pi": collectPi, "kimi": collectKimi, "agy": collectAgy,
	}
	collectNames.Lock()
	defer collectNames.Unlock()
	// Folder keys are always noted, to tell folders from bare workspace IDs;
	// base names only with FolderNames.
	namesMu.Lock()
	folderNames, keepNames = map[string]string{}, opt.FolderNames
	namesMu.Unlock()
	defer func() {
		namesMu.Lock()
		folderNames, keepNames = nil, false
		namesMu.Unlock()
	}()
	var out []SessionMeta
	for _, agent := range Agents {
		data := sources[agent](home, inYear)
		for _, s := range data.sessions {
			if len(s.times) == 0 && len(s.userWords) == 0 {
				continue
			}
			m := SessionMeta{
				Agent: agent, ID: s.id, Project: s.project, Messages: messages(s), Times: slices.Clone(s.times), UserWords: slices.Clone(s.userWords),
				Interrupted: s.pain.interrupted, Unfinished: s.pain.unfinished,
			}
			_, turns, waits := turnTimes(s.events, steerSupport[agent])
			m.Turns = len(turns)
			for i, w := range waits {
				if w <= QuickReturn.Milliseconds() {
					m.QuickReturns++
				}
				if w >= LongWait.Milliseconds() && w > turns[i] {
					m.LongWaits++
				}
			}
			for _, e := range s.tokens {
				m.Tokens += e.t.Total
			}
			out = append(out, m)
		}
	}
	namesMu.Lock()
	for i := range out {
		name, ok := folderNames[out[i].Project]
		out[i].FolderBacked = ok
		if opt.FolderNames {
			out[i].FolderName = name
		}
	}
	namesMu.Unlock()
	return out
}
