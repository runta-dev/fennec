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
	// Project is the SHA-256 hex of the working folder (or Cursor workspace
	// ID), or "" when the log records none.
	Project string
	// FolderName is the working folder's last path element, filled only
	// when SessionOptions.FolderNames is set and the log records a folder.
	FolderName string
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
}

// SessionOptions picks the year and whether folder names are kept.
type SessionOptions struct {
	Year     int
	Location *time.Location
	// FolderNames keeps each working folder's last path element. Off by
	// default; the full path is never kept either way.
	FolderNames bool
}

// folderNames, when not nil, collects hash -> folder base name while
// CollectSessions runs with FolderNames set.
var (
	namesMu     sync.Mutex
	folderNames map[string]string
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
	if base := filepath.Base(filepath.Clean(value)); base != "." && base != string(filepath.Separator) {
		folderNames[key] = base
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
	if opt.FolderNames {
		namesMu.Lock()
		folderNames = map[string]string{}
		namesMu.Unlock()
		defer func() {
			namesMu.Lock()
			folderNames = nil
			namesMu.Unlock()
		}()
	}
	var out []SessionMeta
	for _, agent := range Agents {
		data := sources[agent](home, inYear)
		for _, s := range data.sessions {
			if len(s.times) == 0 && len(s.userWords) == 0 {
				continue
			}
			m := SessionMeta{
				Agent: agent, Project: s.project, Times: slices.Clone(s.times), UserWords: slices.Clone(s.userWords),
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
	if opt.FolderNames {
		namesMu.Lock()
		for i := range out {
			out[i].FolderName = folderNames[out[i].Project]
		}
		namesMu.Unlock()
	}
	return out
}
