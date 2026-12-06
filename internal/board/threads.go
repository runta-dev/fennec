package board

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Every project's threads are mirrored as markdown under
// ~/.fen/board/projects/<id>/threads/ (THI-103), so agents can search past
// requests with rg, grep or any other tool and link or merge what they find:
//
//	threads/INDEX.md   one line per request: reference, status, title
//	threads/THI-42.md  front matter (status, links, backlinks), then the thread
//
// The request JSON stays the source of truth. The mirror is derived: it is
// rewritten after board changes (materialize), files are written only when
// their content changed, and it is never read back. Deleting the folder is
// safe; the next board write recreates it.

func (s Store) threadsDir(project string) string {
	return filepath.Join(s.projectDir(project), "threads")
}

// ThreadsPath is where a project's threads are mirrored.
func (s Store) ThreadsPath(project string) string { return s.threadsDir(project) }

// MirrorThreads brings a project's thread mirror up to date.
func (s Store) MirrorThreads(project string) error {
	p, err := s.Project(project)
	if err != nil {
		return err
	}
	// FEN-468: every board change a sync applied re-mirrored the project,
	// re-reading every request, rescanning all text for references and
	// rendering every thread (~0.5% of a core on the idle Mac). Requests and
	// their references come from caches by file identity, and a thread whose
	// request and links are unchanged is neither rendered nor compared.
	requests, keys, err := s.graphRequests(project)
	if err != nil {
		return err
	}
	defer s.saveDigest(project)
	all := edgesWith(p, requests, s.mentionsOf(project, p, keys))
	edgeIdx := indexEdges(all)
	dir := s.threadsDir(project)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// What is there now, so a thread file removed by hand is written again.
	present := map[string]fs.DirEntry{}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, entry := range entries {
			present[entry.Name()] = entry
		}
	}
	// upToDate: the file holds what version renders, as this process wrote
	// it or, in a new process, as the digest records it was written (by any
	// process) and the file is unchanged since.
	upToDate := func(name, path, version string) bool {
		entry, ok := present[name]
		if !ok {
			return false
		}
		if v, ok := mirrored.Load(path); ok && v.(string) == version {
			return true
		}
		info, err := entry.Info()
		if err != nil || !s.mirroredOnDisk(project, name, version, keyOf(info)) {
			return false
		}
		mirrored.Store(path, version)
		return true
	}
	written := func(name, path, version string) {
		mirrored.Store(path, version)
		if key, err := statKey(path); err == nil {
			s.recordMirror(project, name, version, key)
		}
	}
	keep := map[string]bool{"INDEX.md": true}
	var index strings.Builder
	fmt.Fprintf(&index, "# %s threads\n\nOne line per request, newest first: reference, status, title. Each thread is in <reference>.md here.\n\n", p.Name)
	numbers := sortedNumbers(requests)
	for i := len(numbers) - 1; i >= 0; i-- {
		r := requests[numbers[i]]
		name := fmt.Sprintf("%s-%d.md", p.Key, r.Number)
		keep[name] = true
		fmt.Fprintf(&index, "- %s-%d [%s] %s\n", p.Key, r.Number, r.Status, r.Title)
		path := filepath.Join(dir, name)
		related := relatedForIndexed(r.Number, requests, edgeIdx)
		version := threadVersion(p, keys[r.Number], related)
		if upToDate(name, path, version) {
			continue
		}
		full, err := s.sharedRequestAt(s.requestPath(project, r.Number), keys[r.Number])
		if err != nil {
			continue
		}
		if err := writeIfChanged(path, []byte(threadMarkdown(p, full, related))); err != nil {
			return err
		}
		written(name, path, version)
	}
	indexPath := filepath.Join(dir, "INDEX.md")
	if !upToDate("INDEX.md", indexPath, index.String()) {
		if err := writeIfChanged(indexPath, []byte(index.String())); err != nil {
			return err
		}
		written("INDEX.md", indexPath, index.String())
	}
	for name := range present {
		if !keep[name] && strings.HasSuffix(name, ".md") {
			os.Remove(filepath.Join(dir, name))
			mirrored.Delete(filepath.Join(dir, name))
			s.forgetMirror(project, name)
		}
	}
	return nil
}

// threadMarkdown is one request as a mirror file.
func threadMarkdown(p Project, r Request, related []Related) string {
	ref := func(n int) string { return fmt.Sprintf("%s-%d", p.Key, n) }
	// FEN-473: times are in the person's time zone; the front matter keeps
	// RFC 3339, with the zone's offset.
	loc := p.Location()
	at := func(t time.Time) string { return LocalTime(t, loc, "2006-01-02 15:04") }
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "id: %s\n", ref(r.Number))
	fmt.Fprintf(&b, "project: %s\n", p.ID)
	fmt.Fprintf(&b, "title: %s\n", strconv.Quote(r.Title))
	fmt.Fprintf(&b, "status: %s\n", r.Status)
	fmt.Fprintf(&b, "author: %s\n", strconv.Quote(r.Author))
	if r.Agent != "" {
		fmt.Fprintf(&b, "agent: %s\n", r.Agent)
	}
	fmt.Fprintf(&b, "created: %s\n", r.Created.In(loc).Format(time.RFC3339))
	fmt.Fprintf(&b, "updated: %s\n", r.Updated.In(loc).Format(time.RFC3339))
	if at := r.CompletionTime(); !at.IsZero() {
		fmt.Fprintf(&b, "done_at: %s\n", at.In(loc).Format(time.RFC3339))
	}
	if d := r.DuplicateOf(); d != 0 {
		fmt.Fprintf(&b, "duplicate_of: %s\n", ref(d))
	}
	var links, backlinks []string
	for _, rel := range related {
		item := fmt.Sprintf("%s (%s)", ref(rel.Number), rel.Kind)
		if rel.Incoming {
			backlinks = append(backlinks, item)
		} else {
			links = append(links, item)
		}
	}
	if len(links) > 0 {
		fmt.Fprintf(&b, "links: [%s]\n", strings.Join(links, ", "))
	}
	if len(backlinks) > 0 {
		fmt.Fprintf(&b, "backlinks: [%s]\n", strings.Join(backlinks, ", "))
	}
	b.WriteString("---\n\n")
	fmt.Fprintf(&b, "# %s: %s\n", ref(r.Number), r.Title)
	if len(related) > 0 {
		b.WriteString("\n## Linked requests\n\n")
		for _, rel := range related {
			verb := map[string]string{LinkRelated: "related to", LinkDuplicate: "duplicate of", "mention": "mentions"}[rel.Kind]
			if rel.Incoming {
				verb = map[string]string{LinkRelated: "related to", LinkDuplicate: "has duplicate", "mention": "mentioned by"}[rel.Kind]
			}
			fmt.Fprintf(&b, "- %s %s [%s] %s\n", verb, ref(rel.Number), rel.Status, rel.Title)
			for _, m := range rel.Mentions {
				who := m.Author
				if m.Agent != "" {
					who = m.Agent + " (agent)"
				}
				fmt.Fprintf(&b, "  - %s, %s: %s\n", who, at(m.At), m.Excerpt)
			}
		}
	}
	for _, m := range r.Messages {
		fmt.Fprintf(&b, "\n## %s, %s\n\n%s\n", m.Who(), at(m.At), strings.TrimRight(m.Body, "\n"))
		for _, a := range m.Attachments {
			if a.IsImage() {
				fmt.Fprintf(&b, "\n[image: %s]\n", a.Name)
			} else {
				fmt.Fprintf(&b, "\n[file: %s]\n", a.Name)
			}
		}
		if refs := PreviewsJSON(m.Previews); refs != "" {
			fmt.Fprintf(&b, "\npreviews: `%s`\n", refs)
		}
	}
	return b.String()
}

// writeIfChanged replaces path with data unless it already holds it. The
// mirror is derived and rebuilt on demand, so it skips fsync.
var mirrored sync.Map // thread file -> threadVersion it holds

// threadVersion names what a thread file is made of: the project's name, key
// and time zone, the request file's version and its links.
func threadVersion(p Project, key fileKey, related []Related) string {
	var b strings.Builder
	b.Grow(64 + len(related)*96)
	var scratch [256]byte
	b.WriteString(p.Name)
	b.WriteByte('|')
	b.WriteString(p.Key)
	b.WriteByte('|')
	b.WriteString(p.TimeZone)
	b.WriteByte('|')
	b.Write(strconv.AppendInt(scratch[:0], key.size, 10))
	b.WriteByte('.')
	b.Write(strconv.AppendInt(scratch[:0], key.mtime, 10))
	b.WriteByte('.')
	b.Write(strconv.AppendUint(scratch[:0], key.inode, 10))
	for _, r := range related {
		b.WriteByte('|')
		b.Write(strconv.AppendInt(scratch[:0], int64(r.Number), 10))
		b.WriteByte(' ')
		b.Write(strconv.AppendQuote(scratch[:0], r.Title))
		b.WriteByte(' ')
		b.WriteString(r.Status)
		b.WriteByte(' ')
		b.WriteString(r.Kind)
		b.WriteByte(' ')
		b.Write(strconv.AppendBool(scratch[:0], r.Incoming))
		for _, m := range r.Mentions {
			b.WriteByte(' ')
			b.Write(strconv.AppendInt(scratch[:0], int64(m.Message), 10))
			b.WriteByte(' ')
			b.WriteString(m.Author)
			b.WriteByte(' ')
			b.WriteString(m.Agent)
			b.WriteByte(' ')
			b.Write(strconv.AppendInt(scratch[:0], m.At.UnixNano(), 10))
			b.WriteByte(' ')
			b.Write(strconv.AppendQuote(scratch[:0], m.Excerpt))
		}
	}
	return b.String()
}

// graphRequests is every live request of a project as the link graph and
// the mirror's index read it (number, title, status and links; no
// messages), from the summary cache, with each request file's version.
// Read only: the requests share their slices with the cache.
func (s Store) graphRequests(project string) (map[int]Request, map[int]fileKey, error) {
	entries, err := s.requestEntries(project)
	if err != nil {
		return nil, nil, err
	}
	requests := make(map[int]Request, len(entries))
	keys := make(map[int]fileKey, len(entries))
	for _, c := range entries {
		requests[c.head.Number] = Request{Number: c.head.Number, Title: c.head.Title, Status: c.head.Status, Links: c.head.Links}
		keys[c.head.Number] = c.key
	}
	return requests, keys, nil
}

type cachedMentionList struct {
	key     fileKey
	project string // the key the references were read with
	found   []found
}

var mentionLists sync.Map // request path -> cachedMentionList

// mentionsOf is edgesWith's scan over graphRequests: each request's
// references, kept per request file version.
func (s Store) mentionsOf(project string, p Project, keys map[int]fileKey) func(int, Request) []found {
	return func(n int, _ Request) []found { return s.cachedMentions(project, p, n, keys[n]) }
}

// cachedMentions is scanMentions of request n, kept per request file
// version key, in memory and in the project's digest; the request is read
// only when neither has it.
func (s Store) cachedMentions(project string, p Project, n int, key fileKey) []found {
	path := s.requestPath(project, n)
	if key == (fileKey{}) {
		r, err := s.sharedRequest(project, n)
		if err != nil {
			return nil
		}
		return scanMentions(p, r)
	}
	if v, ok := mentionLists.Load(path); ok {
		c := v.(cachedMentionList)
		if c.key == key && c.project == p.Key {
			return c.found
		}
	}
	list, ok := s.digestMentions(project, n, key, p.Key)
	if !ok {
		r, err := s.sharedRequestAt(path, key)
		if err != nil {
			return nil
		}
		list = scanMentions(p, r)
		s.recordMentions(project, n, key, p.Key, list)
	}
	mentionLists.Store(path, cachedMentionList{key: key, project: p.Key, found: list})
	return list
}

func writeIfChanged(path string, data []byte) error {
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, data) {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err = temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

// previousRequestTargets reads request n's last known explicit link and
// mention targets from in-memory caches or the on-disk digest before a write's
// new state overwrites them. ok is false when either links or mentions were
// not cached previously, in which case callers fall back to a full mirror.
func (s Store) previousRequestTargets(project, projectKey string, n int) ([]int, bool) {
	path := s.requestPath(project, n)
	var out []int
	hasLinks := false
	hasMentions := false
	if v, ok := summaries.Load(path); ok {
		c := v.(cachedSummary)
		hasLinks = true
		for _, l := range c.head.Links {
			out = append(out, l.Number)
		}
	}
	if v, ok := mentionLists.Load(path); ok {
		c := v.(cachedMentionList)
		if c.project == projectKey {
			hasMentions = true
			for _, f := range c.found {
				out = append(out, f.To)
			}
		}
	}
	if !hasLinks || !hasMentions {
		d, _ := s.digest(project)
		d.mu.Lock()
		if e := d.data.Requests[strconv.Itoa(n)]; e != nil {
			if !hasLinks && e.Head != nil {
				hasLinks = true
				for _, l := range e.Head.Links {
					out = append(out, l.Number)
				}
			}
			if !hasMentions && e.MentionsKey != "" && e.MentionsKey == projectKey {
				hasMentions = true
				for _, f := range e.Mentions {
					out = append(out, f.To)
				}
			}
		}
		d.mu.Unlock()
	}
	return out, hasLinks && hasMentions
}

// mirrorDirtyThreads incrementally updates only the threads affected by the
// dirty request numbers (plus INDEX.md) when threads/INDEX.md already exists.
// Falls back to full MirrorThreads when the mirror directory is missing or
// prior targets of a dirty request are unknown.
func (s Store) mirrorDirtyThreads(project string, dirty map[int]bool) error {
	if len(dirty) == 0 {
		return nil
	}
	dir := s.threadsDir(project)
	indexPath := filepath.Join(dir, "INDEX.md")
	if _, err := os.Stat(indexPath); err != nil {
		return s.MirrorThreads(project)
	}
	p, err := s.Project(project)
	if err != nil {
		return err
	}
	targets := make(map[int]bool, len(dirty))
	for n := range dirty {
		targets[n] = true
		prev, ok := s.previousRequestTargets(project, p.Key, n)
		if !ok {
			return s.MirrorThreads(project)
		}
		for _, to := range prev {
			targets[to] = true
		}
	}
	requests, keys, err := s.graphRequests(project)
	if err != nil {
		return err
	}
	defer s.saveDigest(project)
	all := edgesWith(p, requests, s.mentionsOf(project, p, keys))
	edgeIdx := indexEdges(all)
	for _, e := range all {
		if dirty[e.From] {
			targets[e.To] = true
		}
	}
	for _, r := range requests {
		for _, l := range r.Links {
			if dirty[l.Number] {
				targets[r.Number] = true
			}
		}
	}
	upToDate := func(name, path, version string) bool {
		key, err := statKey(path)
		if err != nil {
			return false
		}
		if v, ok := mirrored.Load(path); ok && v.(string) == version {
			return true
		}
		if !s.mirroredOnDisk(project, name, version, key) {
			return false
		}
		mirrored.Store(path, version)
		return true
	}
	written := func(name, path, version string) {
		mirrored.Store(path, version)
		if key, err := statKey(path); err == nil {
			s.recordMirror(project, name, version, key)
		}
	}
	for n := range targets {
		name := fmt.Sprintf("%s-%d.md", p.Key, n)
		path := filepath.Join(dir, name)
		r, alive := requests[n]
		if !alive {
			os.Remove(path)
			mirrored.Delete(path)
			s.forgetMirror(project, name)
			continue
		}
		related := relatedForIndexed(r.Number, requests, edgeIdx)
		version := threadVersion(p, keys[r.Number], related)
		if upToDate(name, path, version) {
			continue
		}
		full, err := s.sharedRequestAt(s.requestPath(project, r.Number), keys[r.Number])
		if err != nil {
			continue
		}
		if err := writeIfChanged(path, []byte(threadMarkdown(p, full, related))); err != nil {
			return err
		}
		written(name, path, version)
	}
	var index strings.Builder
	fmt.Fprintf(&index, "# %s threads\n\nOne line per request, newest first: reference, status, title. Each thread is in <reference>.md here.\n\n", p.Name)
	numbers := sortedNumbers(requests)
	for i := len(numbers) - 1; i >= 0; i-- {
		r := requests[numbers[i]]
		fmt.Fprintf(&index, "- %s-%d [%s] %s\n", p.Key, r.Number, r.Status, r.Title)
	}
	if !upToDate("INDEX.md", indexPath, index.String()) {
		if err := writeIfChanged(indexPath, []byte(index.String())); err != nil {
			return err
		}
		written("INDEX.md", indexPath, index.String())
	}
	// Remove any stray .md files using filenames only (no per-file stat or hash).
	prefix := p.Key + "-"
	if entries, err := os.ReadDir(dir); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if name == "INDEX.md" || !strings.HasSuffix(name, ".md") {
				continue
			}
			keep := false
			if strings.HasPrefix(name, prefix) {
				if n, err := strconv.Atoi(name[len(prefix) : len(name)-len(".md")]); err == nil {
					_, keep = requests[n]
				}
			}
			if !keep {
				stalePath := filepath.Join(dir, name)
				os.Remove(stalePath)
				mirrored.Delete(stalePath)
				s.forgetMirror(project, name)
			}
		}
	}
	return nil
}

// mirrorThreads runs after materialize: it refreshes the mirror of every
// project whose requests changed, and of any project not mirrored yet. A
// failed mirror never fails a board write.
func (s Store) mirrorThreads(objects map[string]map[string]stampedField, changed map[string]bool) {
	for object := range objects {
		if parts := strings.Split(object, "/"); len(parts) == 3 && parts[2] == "project.json" {
			if _, err := os.Stat(s.threadsDir(parts[1])); errors.Is(err, os.ErrNotExist) {
				changed[parts[1]] = true
			}
		}
	}
	if len(changed) == 0 {
		return
	}
	mirrorMu.Lock()
	defer mirrorMu.Unlock()
	pending := pendingMirrors[s.root()]
	if pending.fullProjects == nil {
		pending = pendingMirror{
			store:         s,
			fullProjects:  map[string]bool{},
			dirtyRequests: map[string]map[int]bool{},
		}
	}
	classified := map[string]bool{}
	for object := range objects {
		parts := strings.Split(object, "/")
		if len(parts) == 3 && parts[0] == "projects" && parts[2] == "project.json" {
			if changed[parts[1]] {
				pending.fullProjects[parts[1]] = true
				classified[parts[1]] = true
			}
		} else if len(parts) == 4 && parts[0] == "projects" && parts[2] == "requests" && strings.HasSuffix(parts[3], ".json") {
			if !changed[parts[1]] {
				continue
			}
			n, err := strconv.Atoi(parts[3][:len(parts[3])-len(".json")])
			if err == nil && n > 0 {
				if pending.dirtyRequests[parts[1]] == nil {
					pending.dirtyRequests[parts[1]] = map[int]bool{}
				}
				pending.dirtyRequests[parts[1]][n] = true
				classified[parts[1]] = true
			}
		}
	}
	for project := range changed {
		if !classified[project] {
			pending.fullProjects[project] = true
		}
	}
	pendingMirrors[s.root()] = pending
}

// pendingMirrors are the projects whose thread mirrors a board lock's writes
// changed, per board root; the lock's release renders them (flushMirrors).
var (
	mirrorMu       sync.Mutex
	pendingMirrors = map[string]pendingMirror{}
)

type pendingMirror struct {
	store         Store
	fullProjects  map[string]bool
	dirtyRequests map[string]map[int]bool
}

func (s Store) flushMirrors() {
	mirrorMu.Lock()
	pending, ok := pendingMirrors[s.root()]
	delete(pendingMirrors, s.root())
	mirrorMu.Unlock()
	if !ok {
		return
	}
	// A write also rebuilds any project's missing mirror (the journal
	// replay used to visit every project.json for that).
	entries, _ := os.ReadDir(filepath.Join(s.root(), "projects"))
	for _, entry := range entries {
		if entry.IsDir() && projectID.MatchString(entry.Name()) {
			if _, err := os.Stat(s.threadsDir(entry.Name())); errors.Is(err, os.ErrNotExist) {
				pending.fullProjects[entry.Name()] = true
			}
		}
	}
	for project := range pending.fullProjects {
		_ = pending.store.MirrorThreads(project)
	}
	for project, dirty := range pending.dirtyRequests {
		if pending.fullProjects[project] {
			continue
		}
		_ = pending.store.mirrorDirtyThreads(project, dirty)
	}
}
