package board

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Script triggers (FEN-458). A trigger used to be a fixed schema (a thread's
// status, a timer, a command whose last line is a count, with every / first
// / wake / retire rules). Now it can be any process that monitors something
// and says when to wake the owner agent: the owner agent writes the script,
// it is kept here in the declaration (WatchSource.Files) and written to the
// trigger's folder on the cloud computer, and the thread service runs and
// supervises it (threadscheduler/triggers.go). The protocol is
// TriggerProtocol: lines on stdout.

// Script limits.
const (
	scriptMaxFiles = 8
	scriptMaxBytes = 32 << 10
	// TriggerKeys is how many recent fire keys a trigger remembers.
	TriggerKeys = 50
)

var scriptFileName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)

func (src *WatchSource) normalizeScript() error {
	src.Ref, src.Probe, src.Dir = "", "", ""
	if len(src.Run) > 4000 {
		return errors.New("run: at most 4000 bytes")
	}
	if len(src.Files) > scriptMaxFiles {
		return fmt.Errorf("files: at most %d", scriptMaxFiles)
	}
	total := 0
	for name, body := range src.Files {
		if !scriptFileName.MatchString(name) || strings.Contains(name, "..") {
			return fmt.Errorf("files: %q is not a plain file name (letters, digits, . _ -)", name)
		}
		if !utf8.ValidString(body) {
			return fmt.Errorf("files: %s is not text", name)
		}
		total += len(body)
	}
	if total > scriptMaxBytes {
		return fmt.Errorf("files: at most %d KB in all; build a binary from a short source instead of pasting one", scriptMaxBytes>>10)
	}
	switch {
	case src.Run == "" && len(src.Files) == 0:
		return errors.New("a script trigger needs run (a command, e.g. a bash one-liner or `python3 check.py`) or files")
	case src.Run == "" && len(src.Files) > 1:
		return errors.New("with several files, run says how to start them, e.g. `node watch.js`")
	case src.Run == "":
		for name, body := range src.Files {
			if !strings.HasPrefix(body, "#!") {
				return fmt.Errorf("files: %s needs a #! line (e.g. #!/usr/bin/env python3), or give run", name)
			}
		}
	}
	return nil
}

// FileNames lists a script's files, sorted.
func (src WatchSource) FileNames() []string {
	names := make([]string, 0, len(src.Files))
	for n := range src.Files {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// ScriptHash identifies what a script trigger runs (its command and files).
func (src WatchSource) ScriptHash() string {
	h := sha256.New()
	h.Write([]byte(strings.Join(strings.Fields(src.Run), " ")))
	for _, n := range src.FileNames() {
		fmt.Fprintf(h, "\x00%s\x00%s", n, src.Files[n])
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// TriggerDir is a trigger's folder on the cloud computer: src/ holds its
// files (and is where it runs), state/ is kept between runs, output.log is
// its log.
func (s Store) TriggerDir(project, name string) string {
	return filepath.Join(s.MainDir(project), "triggers", name)
}

// TriggerFire is one fire, as recorded.
type TriggerFire struct {
	// Dup: the key was among the recent ones; nothing is delivered.
	Dup bool
	// Watcher is the declaration after the fire was counted.
	Watcher Watcher
}

// RecordTriggerFire counts a script trigger's fire: a key seen among the
// recent fires is a duplicate and counts nothing.
func (s Store) RecordTriggerFire(project, name, key string) (TriggerFire, error) {
	var out TriggerFire
	_, err := s.changeWatchers(project, func(f *WatcherFile) error {
		w := f.Find(name)
		if w == nil || w.State != WatcherActive {
			return ErrNotFound
		}
		if key != "" {
			if slices.Contains(w.Stats.Keys, key) {
				out.Dup, out.Watcher = true, *w
				return nil
			}
			w.Stats.Keys = append(w.Stats.Keys, key)
			if n := len(w.Stats.Keys); n > TriggerKeys {
				w.Stats.Keys = w.Stats.Keys[n-TriggerKeys:]
			}
		}
		now := s.now()
		w.Stats.Wakes++
		w.Stats.LastWake = &now
		out.Watcher = *w
		return nil
	})
	return out, err
}

// RecordTriggerRun stores the end of one run of a script trigger (a check,
// or a long-running process ending): fires is how many it delivered, next
// when it asked to run again (zero: its schedule).
func (s Store) RecordTriggerRun(project, name string, fires int, failed bool, next time.Time) error {
	_, err := s.changeWatchers(project, func(f *WatcherFile) error {
		w := f.Find(name)
		if w == nil {
			return ErrNotFound
		}
		now := s.now()
		w.Stats.Checks++
		w.Stats.LastCheck = &now
		w.Stats.LastItems = fires
		if failed {
			w.Stats.Failures++
		}
		w.Stats.Next = nil
		if !next.IsZero() {
			w.Stats.Next = &next
		}
		return nil
	})
	return err
}
