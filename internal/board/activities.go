package board

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ActivityEntry is one owner-maintained entry for the Wakeups Activities
// timeline, written in the person's language to summarize user-meaningful work.
type ActivityEntry struct {
	ID        string          `json:"id"`
	At        time.Time       `json:"at"`
	Summary   string          `json:"summary"`
	Detail    string          `json:"detail,omitempty"`
	Kind      string          `json:"kind,omitempty"`
	Highlight bool            `json:"highlight,omitempty"`
	Threads   []WakeThreadRef `json:"threads,omitempty"`
	Messages  []int           `json:"messages,omitempty"`
}

type activityFile struct {
	Next    int             `json:"next"`
	Entries []ActivityEntry `json:"entries"`
}

var activityMu sync.Mutex

// ActivityFile is the per-project store of owner-written Activity entries.
func ActivityFile(mainDir string) string {
	return filepath.Join(mainDir, "owner-activities.json")
}

func loadActivityFile(mainDir string) (activityFile, error) {
	if mainDir == "" {
		return activityFile{}, nil
	}
	data, err := os.ReadFile(ActivityFile(mainDir))
	if os.IsNotExist(err) {
		return activityFile{Next: 1}, nil
	}
	if err != nil {
		return activityFile{}, err
	}
	var f activityFile
	if err := json.Unmarshal(data, &f); err != nil {
		return activityFile{Next: 1}, nil
	}
	if f.Next <= 0 {
		f.Next = len(f.Entries) + 1
	}
	return f, nil
}

func saveActivityFile(mainDir string, f activityFile) error {
	if mainDir == "" {
		return nil
	}
	if err := os.MkdirAll(mainDir, 0700); err != nil {
		return err
	}
	// Keep entries from the last 30 days (up to 500 entries) so the file stays tiny.
	cutoff := time.Now().UTC().AddDate(0, 0, -30)
	kept := make([]ActivityEntry, 0, len(f.Entries))
	for _, e := range f.Entries {
		if !e.At.IsZero() && !e.At.Before(cutoff) {
			kept = append(kept, e)
		}
	}
	sort.Slice(kept, func(i, j int) bool {
		if !kept[i].At.Equal(kept[j].At) {
			return kept[i].At.After(kept[j].At)
		}
		return kept[i].ID > kept[j].ID
	})
	if len(kept) > 500 {
		kept = kept[:500]
	}
	f.Entries = kept
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp := ActivityFile(mainDir) + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, ActivityFile(mainDir))
}

// ReadActivities returns owner-written Activity entries since the given UTC
// time, newest first.
func ReadActivities(mainDir string, since time.Time) []ActivityEntry {
	activityMu.Lock()
	defer activityMu.Unlock()
	f, err := loadActivityFile(mainDir)
	if err != nil || len(f.Entries) == 0 {
		return nil
	}
	var out []ActivityEntry
	for _, e := range f.Entries {
		if since.IsZero() || !e.At.Before(since) {
			e.At = e.At.UTC()
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.After(out[j].At)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

// AddActivity appends a new owner-written Activity entry.
func AddActivity(mainDir string, entry ActivityEntry) (ActivityEntry, error) {
	summary := strings.TrimSpace(entry.Summary)
	if summary == "" {
		return ActivityEntry{}, fmt.Errorf("%w: summary is required", ErrInvalid)
	}
	activityMu.Lock()
	defer activityMu.Unlock()
	f, err := loadActivityFile(mainDir)
	if err != nil {
		return ActivityEntry{}, err
	}
	if entry.At.IsZero() {
		entry.At = time.Now().UTC()
	} else {
		entry.At = entry.At.UTC()
	}
	entry.Summary = summary
	entry.ID = fmt.Sprintf("a-%d", f.Next)
	f.Next++
	f.Entries = append(f.Entries, entry)
	if err := saveActivityFile(mainDir, f); err != nil {
		return ActivityEntry{}, err
	}
	return entry, nil
}

// EditActivity updates an existing owner-written Activity entry by ID.
func EditActivity(mainDir, id, summary, detail, kind string, hasDetail, hasKind bool, highlight *bool, threads []WakeThreadRef, replaceThreads bool, messages []int, replaceMessages bool) (ActivityEntry, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return ActivityEntry{}, fmt.Errorf("%w: id is required", ErrInvalid)
	}
	activityMu.Lock()
	defer activityMu.Unlock()
	f, err := loadActivityFile(mainDir)
	if err != nil {
		return ActivityEntry{}, err
	}
	for i := range f.Entries {
		if f.Entries[i].ID != id {
			continue
		}
		if s := strings.TrimSpace(summary); s != "" {
			f.Entries[i].Summary = s
		}
		if hasDetail {
			f.Entries[i].Detail = strings.TrimSpace(detail)
		}
		if hasKind {
			f.Entries[i].Kind = strings.TrimSpace(kind)
		}
		if highlight != nil {
			f.Entries[i].Highlight = *highlight
		}
		if replaceThreads {
			f.Entries[i].Threads = threads
		}
		if replaceMessages {
			f.Entries[i].Messages = messages
		}
		updated := f.Entries[i]
		if err := saveActivityFile(mainDir, f); err != nil {
			return ActivityEntry{}, err
		}
		return updated, nil
	}
	return ActivityEntry{}, fmt.Errorf("%w: activity %q not found", ErrNotFound, id)
}

// RemoveActivity deletes an owner-written Activity entry by ID.
func RemoveActivity(mainDir, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("%w: id is required", ErrInvalid)
	}
	activityMu.Lock()
	defer activityMu.Unlock()
	f, err := loadActivityFile(mainDir)
	if err != nil {
		return err
	}
	found := false
	kept := make([]ActivityEntry, 0, len(f.Entries))
	for _, e := range f.Entries {
		if e.ID == id {
			found = true
			continue
		}
		kept = append(kept, e)
	}
	if !found {
		return fmt.Errorf("%w: activity %q not found", ErrNotFound, id)
	}
	f.Entries = kept
	return saveActivityFile(mainDir, f)
}
