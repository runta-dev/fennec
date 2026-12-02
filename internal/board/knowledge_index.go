package board

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// FEN-483: the Knowledge page reads the bundle in pieces. The whole list
// (every note's text and history, 903 KB for Fennec's 143 notes) took longer
// than the daemon's 30 s board call over the Mac's link to the cloud, so the
// page never left its skeleton. Now the list is light entries a page at a
// time, a note's text and history come when it is opened, and a client that
// kept what it read asks only for what changed since.

// A KnowledgeEntry is one row of the Knowledge list: a note without its text
// or history.
type KnowledgeEntry struct {
	ID          string   `json:"id"`
	Type        string   `json:"type,omitempty"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Status      string   `json:"status,omitempty"`
	GeneratedAt string   `json:"generated_at,omitempty"`
	Sources     []string `json:"sources,omitempty"`
	Fixed       bool     `json:"fixed,omitempty"`
	Global      bool     `json:"global,omitempty"`
	// Version changes whenever the file does (its mtime and size); a client
	// keeps a note's text while it holds.
	Version string `json:"v"`

	modified time.Time
}

// A KnowledgePage is a slice of the list, in the order the page shows it.
type KnowledgePage struct {
	// At is when this read started (Unix nanoseconds): ask /since/{at}
	// next time for what changed after it.
	At int64 `json:"at"`
	// Total and Deprecated count the whole list, for the filters.
	Total      int              `json:"total"`
	Deprecated int              `json:"deprecated"`
	Items      []KnowledgeEntry `json:"items"`
	// Next is the offset of the next page; 0 when this one is the last.
	Next int `json:"next,omitempty"`
	// IDs, on a /since read only, lists every note now in the bundle, so a
	// client drops the ones that are gone.
	IDs []string `json:"ids,omitempty"`
}

// KnowledgePageSize is how many entries a page carries: Fennec's first page
// is ~12 KB, the whole list ~43 KB.
const KnowledgePageSize = 40

// entryHead is how much of a file the list reads when the whole file is
// over maxConcept: enough for its front matter.
const entryHead = 16 << 10

// KnowledgeIndex is one page of the project's knowledge list from offset.
func (s Store) KnowledgeIndex(project string, offset, limit int) (KnowledgePage, error) {
	at := time.Now()
	all, err := s.knowledgeEntries(project)
	if err != nil {
		return KnowledgePage{}, err
	}
	if limit <= 0 {
		limit = KnowledgePageSize
	}
	page := countEntries(at, all)
	offset = min(max(offset, 0), len(all))
	end := min(offset+limit, len(all))
	page.Items = all[offset:end]
	if end < len(all) {
		page.Next = end
	}
	return page, nil
}

// KnowledgeSince is what changed after a read that started at since (Unix
// nanoseconds): the entries written since then, and every id there is now.
func (s Store) KnowledgeSince(project string, since int64) (KnowledgePage, error) {
	at := time.Now()
	all, err := s.knowledgeEntries(project)
	if err != nil {
		return KnowledgePage{}, err
	}
	page := countEntries(at, all)
	page.IDs = make([]string, 0, len(all))
	for _, e := range all {
		page.IDs = append(page.IDs, e.ID)
		// Not before: a write in the same tick as the last read counts.
		if !e.modified.Before(time.Unix(0, since)) {
			page.Items = append(page.Items, e)
		}
	}
	return page, nil
}

// sinceSlack moves a read's stamp back: the kernel stamps files with a
// coarse clock that can lag time.Now by a tick, so a note written right
// after a read could look older than it. A note re-sent costs a row.
const sinceSlack = time.Second

func countEntries(at time.Time, all []KnowledgeEntry) KnowledgePage {
	page := KnowledgePage{At: at.Add(-sinceSlack).UnixNano(), Total: len(all), Items: []KnowledgeEntry{}}
	for _, e := range all {
		if e.Status == "deprecated" {
			page.Deprecated++
		}
	}
	return page
}

// KnowledgeNote is one note as the reader shows it: its text, its newest
// logged edits and its version. A note that can't be read fails alone.
func (s Store) KnowledgeNote(project, id string) (Concept, error) {
	id = normalizeKnowledgeID(id)
	c, _, err := s.KnowledgeDoc(project, id)
	if err != nil {
		return Concept{}, err
	}
	dir, path := s.knowledgeFile(project, id)
	if info, err := os.Stat(path); err == nil {
		c.Version = entryVersion(info)
	}
	changes, err := readChanges(dir, id)
	if err != nil {
		log.Printf("knowledge %s/%s: changes: %v", project, id, err)
	}
	for i := len(changes) - 1; i >= 0 && len(c.Changes) < conceptChanges; i-- {
		c.Changes = append(c.Changes, changes[i])
	}
	return c, nil
}

func entryVersion(info fs.FileInfo) string {
	return fmt.Sprintf("%x-%x", info.ModTime().UnixNano(), info.Size())
}

// knowledgeEntries lists every note, global TASTE first, in the order the
// Knowledge page shows them (desktop/src/project_settings.rs): the fixed
// notes, the known folders, other folders by name, newest first inside a
// folder. A note that can't be read is left out; it never fails the list.
func (s Store) knowledgeEntries(project string) ([]KnowledgeEntry, error) {
	if _, err := s.Project(project); err != nil {
		return nil, err
	}
	if err := s.EnsureFixedKnowledge(project); err != nil {
		log.Printf("knowledge %s: fixed documents: %v", project, err)
	}
	if err := s.EnsureGlobalTaste(); err != nil {
		log.Printf("knowledge %s: global TASTE: %v", project, err)
	}
	var entries []KnowledgeEntry
	if e, ok := readEntry(GlobalTasteDoc, filepath.Join(s.GlobalKnowledgePath(), TasteDoc+".md")); ok {
		entries = append(entries, e)
	}
	root := s.knowledgeDir(project)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if path == root {
				return err
			}
			log.Printf("knowledge %s: %v", project, err)
			return nil
		}
		if d.IsDir() && path != root && strings.HasPrefix(d.Name(), ".") {
			return fs.SkipDir // .history: snapshots of edited documents
		}
		if d.Type()&fs.ModeSymlink != 0 || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return nil
		}
		relative, _ := filepath.Rel(root, path)
		id := filepath.ToSlash(strings.TrimSuffix(relative, ".md"))
		if !ValidKnowledgeID(id) {
			return nil
		}
		if e, ok := readEntry(id, path); ok {
			entries = append(entries, e)
		}
		return nil
	})
	sortEntries(entries)
	if entries == nil {
		entries = []KnowledgeEntry{}
	}
	return entries, err
}

// readEntry reads a note's front matter. A file too large to open is still
// listed from its head, so the reader says it can't open that one note.
func readEntry(id, path string) (KnowledgeEntry, bool) {
	f, err := os.Open(path)
	if err != nil {
		return KnowledgeEntry{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return KnowledgeEntry{}, false
	}
	limit := info.Size()
	if limit > maxConcept {
		limit = entryHead
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return KnowledgeEntry{}, false
	}
	c, ok := parseConcept(id, string(data))
	if !ok {
		return KnowledgeEntry{}, false
	}
	return KnowledgeEntry{
		ID:          id,
		Type:        c.Type,
		Title:       oneLine(c.Title, 200),
		Description: oneLine(c.Description, 160),
		Status:      c.Status,
		GeneratedAt: c.GeneratedAt,
		Sources:     c.Sources,
		Fixed:       IsFixedKnowledge(id),
		Global:      id == GlobalTasteDoc,
		Version:     entryVersion(info),
		modified:    info.ModTime(),
	}, true
}

// knownFolders are listed first, in this order (as the desktop does).
var knownFolders = []string{"architecture", "decisions", "runbooks", "glossary"}

func sortEntries(entries []KnowledgeEntry) {
	folder := func(e KnowledgeEntry) string {
		f, _, _ := strings.Cut(e.ID, "/")
		return f
	}
	rank := func(e KnowledgeEntry) int {
		if e.Global {
			return 0
		}
		for i, id := range FixedKnowledge {
			if e.ID == id {
				return 1 + i
			}
		}
		for i, f := range knownFolders {
			if folder(e) == f {
				return 1 + len(FixedKnowledge) + i
			}
		}
		return 1 + len(FixedKnowledge) + len(knownFolders)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra < rb
		}
		if fa, fb := folder(a), folder(b); fa != fb {
			return fa < fb
		}
		if a.GeneratedAt != b.GeneratedAt {
			return a.GeneratedAt > b.GeneratedAt
		}
		return a.Title < b.Title
	})
}
