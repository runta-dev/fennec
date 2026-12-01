package board

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
)

// A project's channel keeps only its last MainKeep messages, and the owner
// agent's prompt only the last few of those. Its full history is also kept
// as plain text, one file per UTC day (FEN-310), so the owner agent can
// look up anything older with grep and cat:
//
//	~/.fen/board/main/projects/<project>/channel/2026-12-01
//
// Each message is written once, in the prompt's format, whole, to the file
// of the day it was posted, under the channel's lock. The files are only
// ever appended to; channel/.state records what was written, so a message
// is never written twice, and one cut off by a crash is written again.

// MainHistoryDir is where a project's daily channel files are.
func (s Store) MainHistoryDir(project string) string {
	return filepath.Join(s.MainDir(project), "channel")
}

// MainHistoryFile names the history file of a UTC day ("2026-12-01").
// The files have no extension (the person asked); the first ones, written
// before that, were YYYY-MM-DD.txt and are renamed by migrateHistoryNames.
func MainHistoryFile(day string) string { return day }

var historyDay = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// historyState is channel/.state: Logged is the last message written.
// While a batch is being written, Pending names its last message and the
// size each file had before it, so a batch a crash cut short is undone and
// written again.
type historyState struct {
	Logged  int `json:"logged"`
	Pending *struct {
		Upto  int              `json:"upto"`
		Sizes map[string]int64 `json:"sizes"`
	} `json:"pending,omitempty"`
}

// FormatMainMessage writes a message the way the owner agent reads it, in
// its prompt and in the history files; who names the author.
func FormatMainMessage(b *strings.Builder, m MainMessage, who string) {
	fmt.Fprintf(b, "[%s] %s:\n%s\n", m.At.UTC().Format("2006-01-02 15:04 UTC"), who, m.Body)
	for _, a := range m.Attachments {
		fmt.Fprintf(b, "[image %s, %d×%d]\n", a.ID, a.Width, a.Height)
	}
	b.WriteString("\n")
}

// historyAuthor is how a message's author shows in the history files.
func historyAuthor(m MainMessage) string {
	if m.Agent {
		return "owner agent"
	}
	return m.Author
}

// syncHistory appends the messages not yet in the history files. The caller
// holds the channel's lock; messages are the channel's before trimming.
func (s Store) syncHistory(project string, messages []MainMessage) error {
	dir := s.MainHistoryDir(project)
	statePath := filepath.Join(dir, ".state")
	var st historyState
	if err := readJSON(statePath, &st); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if p := st.Pending; p != nil {
		// A batch was cut short: drop what it wrote, then write it again.
		for name, size := range p.Sizes {
			if err := os.Truncate(filepath.Join(dir, name), size); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		st.Pending = nil
	}
	// After the recovery above: a batch an older build left pending names
	// the .txt files.
	if err := migrateHistoryNames(dir); err != nil {
		return err
	}
	// Group the new messages by day, keeping their order.
	days := map[string]*strings.Builder{}
	var order []string
	upto := st.Logged
	for _, m := range messages {
		if m.ID <= st.Logged {
			continue
		}
		name := MainHistoryFile(m.At.UTC().Format("2006-01-02"))
		b := days[name]
		if b == nil {
			b = &strings.Builder{}
			days[name] = b
			order = append(order, name)
		}
		FormatMainMessage(b, m, historyAuthor(m))
		upto = max(upto, m.ID)
	}
	if len(order) == 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	pending := historyState{Logged: st.Logged}
	pending.Pending = &struct {
		Upto  int              `json:"upto"`
		Sizes map[string]int64 `json:"sizes"`
	}{Upto: upto, Sizes: map[string]int64{}}
	for _, name := range order {
		var size int64
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil {
			size = info.Size()
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		pending.Pending.Sizes[name] = size
	}
	if err := writeJSON(statePath, pending); err != nil {
		return err
	}
	for _, name := range order {
		if err := appendFile(filepath.Join(dir, name), days[name].String()); err != nil {
			return err
		}
	}
	return writeJSON(statePath, historyState{Logged: upto})
}

// appendFile appends text in one write and syncs it.
func appendFile(path, text string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	if _, err = f.WriteString(text); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// SyncMainHistory writes what a project's history files lack. Every change
// to the channel does this; the runner calls it at start to write the
// history of the channels from before FEN-310.
func (s Store) SyncMainHistory(project string) error {
	if err := checkMainProject(project); err != nil {
		return err
	}
	unlock, err := s.mainLock(project)
	if err != nil {
		return err
	}
	defer unlock()
	c, err := s.Main(project)
	if err != nil {
		return err
	}
	return s.syncHistory(project, c.Messages)
}

func logHistory(project string, err error) {
	if err != nil {
		log.Printf("main channel %s: history files: %v", project, err)
	}
}

// migrateHistoryNames renames the YYYY-MM-DD.txt files of before into
// YYYY-MM-DD. When a day has both (an older build wrote to the .txt after
// a newer one wrote the other), their messages are merged in time order.
// The caller holds the channel's lock.
//
// A merge is crash safe: the merged text is written to .merge-<day>.tmp,
// renamed to .merge-<day> once complete, and only then is the .txt removed
// and .merge-<day> renamed to the day. A leftover .merge-<day> is finished,
// a leftover .tmp (the originals still intact) is dropped.
func migrateHistoryNames(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		path := filepath.Join(dir, name)
		switch {
		case strings.HasPrefix(name, ".merge-") && strings.HasSuffix(name, ".tmp"):
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		case strings.HasPrefix(name, ".merge-") && historyDay.MatchString(strings.TrimPrefix(name, ".merge-")):
			if err := finishMerge(dir, strings.TrimPrefix(name, ".merge-")); err != nil {
				return err
			}
		}
	}
	for _, e := range entries {
		day, ok := strings.CutSuffix(e.Name(), ".txt")
		if !ok || !historyDay.MatchString(day) || !e.Type().IsRegular() {
			continue
		}
		old, current := filepath.Join(dir, e.Name()), filepath.Join(dir, day)
		if _, err := os.Lstat(old); errors.Is(err, os.ErrNotExist) {
			continue // a finished merge removed it
		}
		have, err := os.ReadFile(current)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Rename(old, current); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		earlier, err := os.ReadFile(old)
		if err != nil {
			return err
		}
		merged := MergeHistory(string(earlier), string(have))
		tmp := filepath.Join(dir, ".merge-"+day+".tmp")
		if err := os.WriteFile(tmp, []byte(merged), 0600); err != nil {
			return err
		}
		if err := syncFile(tmp); err != nil {
			return err
		}
		if err := os.Rename(tmp, filepath.Join(dir, ".merge-"+day)); err != nil {
			return err
		}
		if err := finishMerge(dir, day); err != nil {
			return err
		}
	}
	return nil
}

// finishMerge puts a complete .merge-<day> in place of the day's files.
func finishMerge(dir, day string) error {
	if err := os.Remove(filepath.Join(dir, day+".txt")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(filepath.Join(dir, ".merge-"+day), filepath.Join(dir, day))
}

func syncFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

var historyHeader = regexp.MustCompile(`^\[(\d{4}-\d{2}-\d{2} \d{2}:\d{2}) UTC\] .*:$`)

// MergeHistory merges two days' worth of history text by message time;
// messages of the same minute keep a's before b's. A message starts at a
// header line at the top or after a blank line. The files never hold the
// same message twice (channel/.state is shared), so nothing is dropped.
func MergeHistory(a, b string) string {
	type block struct {
		at   string
		text string
	}
	split := func(text string) []block {
		var out []block
		lines := strings.SplitAfter(text, "\n")
		for i, line := range lines {
			if line == "" {
				continue
			}
			m := historyHeader.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
			if m != nil && (i == 0 || lines[i-1] == "\n") {
				out = append(out, block{at: m[1], text: line})
				continue
			}
			if len(out) == 0 {
				out = append(out, block{})
			}
			out[len(out)-1].text += line
		}
		return out
	}
	all := append(split(a), split(b)...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].at < all[j].at })
	var out strings.Builder
	for _, b := range all {
		out.WriteString(b.text)
		if !strings.HasSuffix(b.text, "\n") {
			out.WriteString("\n")
		}
	}
	return out.String()
}
