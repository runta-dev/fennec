package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// FEN-275: the Mac daemon spent most of its CPU re-parsing the whole board.
// Every lock parsed the multi-megabyte replica.json only to compare its event
// count with replica-applied.json, and every request list read every request
// file in full. These caches key what they keep by the file's identity, so a
// change by any process (writeJSON replaces files by rename, which gives the
// file a new inode) is a cache miss.

// fileKey identifies one version of a file.
type fileKey struct {
	size  int64
	mtime int64
	inode uint64
}

func keyOf(info os.FileInfo) fileKey {
	key := fileKey{size: info.Size(), mtime: info.ModTime().UnixNano()}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		key.inode = uint64(st.Ino)
	}
	return key
}

func statKey(path string) (fileKey, error) {
	info, err := os.Stat(path)
	if err != nil {
		return fileKey{}, err
	}
	return keyOf(info), nil
}

// replicaHeader is what lock() and SyncStatus need from replica.json.
type replicaHeader struct {
	ID     string
	Seen   map[string]uint64
	Events int
}

type cachedReplica struct {
	key   fileKey
	state ReplicaState
	// events is state.Events as JSON array elements (comma separated, no
	// brackets), kept by saveReplica; nil after a read from disk.
	events []byte
}

var replicas sync.Map // replica path -> cachedReplica

// replicaSaves serializes saveReplica's reuse of a cached events encoding,
// which it extends in place.
var replicaSaves sync.Mutex

// loadReplica returns the parsed journal, parsing replica.json only when it
// changed since the last read. The result is shared: callers must not modify
// it (replica() hands out a safe copy).
func (s Store) loadReplica() (ReplicaState, error) {
	path := s.replicaPath()
	key, err := statKey(path)
	if errors.Is(err, os.ErrNotExist) {
		return ReplicaState{}, ErrNotFound
	}
	if err != nil {
		return ReplicaState{}, err
	}
	if cached, ok := replicas.Load(path); ok && cached.(cachedReplica).key == key {
		return cached.(cachedReplica).state, nil
	}
	var state ReplicaState
	if err = readJSON(path, &state); err != nil {
		return state, err
	}
	if state.Seen == nil {
		state.Seen = map[string]uint64{}
	}
	// Stored under the key taken before the read: if the file was replaced in
	// between, the next stat sees the new key and reads again.
	replicas.Store(path, cachedReplica{key: key, state: state})
	return state, nil
}

// replica returns a copy of the journal the caller may change: Seen is its
// own map, and Events has no spare capacity, so appending reallocates rather
// than writing into the cached array. Existing events are never modified.
func (s Store) replica() (ReplicaState, error) {
	state, err := s.loadReplica()
	if err == ErrNotFound {
		return ReplicaState{ID: randomID(), Seen: map[string]uint64{}}, nil
	}
	if err != nil {
		return state, err
	}
	state.Seen = maps.Clone(state.Seen)
	state.Events = slices.Clip(state.Events)
	return state, nil
}

// saveReplica writes the journal and keeps it as the cached copy, so the
// next lock does not parse what this process just wrote.
//
// FEN-836: encoding the whole journal (61,000 events, 26 MB) for every write
// took most of a Mark done's ~130 ms. Events are only ever appended to the
// journal they were read from, so the encoding of the ones already saved is
// kept and only new events are encoded.
func (s Store) saveReplica(state ReplicaState) error {
	path := s.replicaPath()
	replicaSaves.Lock()
	defer replicaSaves.Unlock()
	var events []byte
	encoded := 0
	if v, ok := replicas.Load(path); ok {
		c := v.(cachedReplica)
		if n := len(c.state.Events); c.events != nil && n <= len(state.Events) && (n == 0 || sameMutation(c.state.Events[n-1], state.Events[n-1])) {
			// Extending in place is safe: every cached entry is a prefix of
			// this one and reads only up to its own length.
			events, encoded = c.events, n
		}
	}
	for _, event := range state.Events[encoded:] {
		data, err := json.Marshal(event)
		if err != nil {
			return err
		}
		if len(events) > 0 {
			events = append(events, ',')
		}
		events = append(events, data...)
	}
	if events == nil {
		events = []byte{}
	}
	if err := writeReplicaFile(path, state, events); err != nil {
		replicas.Delete(path)
		return err
	}
	if key, err := statKey(path); err == nil {
		state.Seen = maps.Clone(state.Seen)
		state.Events = slices.Clip(state.Events)
		replicas.Store(path, cachedReplica{key, state, events})
	} else {
		replicas.Delete(path)
	}
	return nil
}

// sameMutation reports whether a and b are the same journal event: a
// version (clock and origin replica) names one event.
func sameMutation(a, b Mutation) bool {
	return a.Version == b.Version && a.Object == b.Object
}

// writeReplicaFile writes state as writeCompactJSON would, with its events
// already encoded.
func writeReplicaFile(path string, state ReplicaState, events []byte) error {
	id, err := json.Marshal(state.ID)
	if err != nil {
		return err
	}
	seen, err := json.Marshal(state.Seen)
	if err != nil {
		return err
	}
	if state.Events == nil {
		return writeFile(path, fmt.Appendf(nil, `{"id":%s,"clock":%d,"events":null,"seen":%s}`, id, state.Clock, seen))
	}
	head := fmt.Appendf(nil, `{"id":%s,"clock":%d,"events":[`, id, state.Clock)
	tail := fmt.Appendf(nil, `],"seen":%s}`, seen)
	return writeFileParts(path, head, events, tail)
}

// replicaHeader reads the replica's ID, Seen and event count from the cached
// journal. Callers must not modify Seen.
func (s Store) replicaHeader() (replicaHeader, error) {
	state, err := s.loadReplica()
	if err != nil {
		return replicaHeader{}, err
	}
	return replicaHeader{ID: state.ID, Seen: state.Seen, Events: len(state.Events)}, nil
}

// cachedSummary is one request file's summary. data is the summary as JSON,
// so callers outside the package get their own copy (summaries carry slices
// and pointers); sum is the decoded value read-only code here shares.
type cachedSummary struct {
	key         fileKey
	data        []byte
	sum         Summary
	deleted     bool
	followUp    bool
	attachments []Attachment
}

var summaries sync.Map // request path -> cachedSummary

// summaryEntry returns request n's cached summary, reading the request file
// only when it changed since the last call. The entry is shared: read only.
func (s Store) summaryEntry(project string, n int) (cachedSummary, error) {
	entry, err := s.summaryEntryIncludingDeleted(project, n)
	if err == nil && entry.deleted {
		return cachedSummary{}, ErrNotFound
	}
	return entry, err
}

func (s Store) summaryEntryIncludingDeleted(project string, n int) (cachedSummary, error) {
	if !projectID.MatchString(project) || n < 1 {
		return cachedSummary{}, ErrNotFound
	}
	path := s.requestPath(project, n)
	key, err := statKey(path)
	if errors.Is(err, os.ErrNotExist) {
		summaries.Delete(path)
		return cachedSummary{}, ErrNotFound
	}
	if err != nil {
		return cachedSummary{}, err
	}
	if v, ok := summaries.Load(path); ok && v.(cachedSummary).key == key {
		c := v.(cachedSummary)
		return c, nil
	}
	var r Request
	if err = readJSON(path, &r); err != nil {
		return cachedSummary{}, err
	}
	c := cachedSummary{key: key, deleted: r.Deleted, followUp: r.HasPendingFollowUp(), attachments: RequestAttachments(r)}
	if c.data, err = json.Marshal(summarize(r)); err != nil {
		return cachedSummary{}, err
	}
	// Decode the stored JSON rather than keep summarize's value, which still
	// points into r.
	if err = json.Unmarshal(c.data, &c.sum); err != nil {
		return cachedSummary{}, err
	}
	summaries.Store(path, c)
	return c, nil
}

// summary returns a copy of request n's summary the caller may change, and
// whether it has a pending follow-up.
func (s Store) summary(project string, n int) (Summary, bool, error) {
	c, err := s.summaryEntry(project, n)
	if err != nil {
		return Summary{}, false, err
	}
	var sum Summary
	if err = json.Unmarshal(c.data, &sum); err != nil {
		return Summary{}, false, err
	}
	return sum, c.followUp, nil
}

// FEN-468: the Mac daemon's scheduler, follow-up check and sync each listed
// every project's requests every 2 s, and each listing stat()ed every request
// file (~300) just to find nothing had changed. A project's list is kept while
// its requests directory is unchanged: every write renames a temp file into
// that directory (writeFile), which moves the directory's modification time,
// as requestCounts and ProjectStamp rely on.

type cachedList struct {
	key     fileKey
	entries []cachedSummary // in list order (requestBefore)
	sums    []Summary       // entries' summaries, same order
}

var requestLists sync.Map // requests dir -> cachedList

// requestEntries lists a project's live requests' cached entries in list
// order. Read only.
func (s Store) requestEntries(project string) ([]cachedSummary, error) {
	list, err := s.requestList(project)
	return list.entries, err
}

func (s Store) requestList(project string) (cachedList, error) {
	if _, err := s.Project(project); err != nil {
		return cachedList{}, err
	}
	dir := filepath.Join(s.projectDir(project), "requests")
	key, err := statKey(dir)
	if errors.Is(err, os.ErrNotExist) {
		requestLists.Delete(dir)
		return cachedList{}, nil
	}
	if err != nil {
		return cachedList{}, err
	}
	if v, ok := requestLists.Load(dir); ok && v.(cachedList).key == key {
		return v.(cachedList), nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return cachedList{}, nil
	}
	if err != nil {
		return cachedList{}, err
	}
	out := make([]cachedSummary, 0, len(entries))
	for _, entry := range entries {
		n, err := strconv.Atoi(strings.TrimSuffix(entry.Name(), ".json"))
		if err != nil || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		if c, err := s.summaryEntry(project, n); err == nil {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b cachedSummary) int {
		if requestBefore(a.sum, b.sum) {
			return -1
		}
		if requestBefore(b.sum, a.sum) {
			return 1
		}
		return 0
	})
	list := cachedList{key: key, entries: slices.Clip(out), sums: make([]Summary, len(out))}
	for i, c := range out {
		list.sums[i] = c.sum
	}
	list.sums = slices.Clip(list.sums)
	// A write within the file system's time granularity of the read could
	// leave the directory's time unchanged (Linux keeps coarse times), so a
	// directory changed in the last second isn't trusted yet.
	if time.Since(time.Unix(0, key.mtime)) > time.Second {
		requestLists.Store(dir, list)
	}
	return list, nil
}

// sharedRequests is Requests for read-only code in this package: the same
// list in the same order, without copying each summary (FEN-275: the
// scheduler lists every project several times a step).
func (s Store) sharedRequests(project string) ([]Summary, error) {
	list, err := s.requestList(project)
	return list.sums, err
}

// RequestsReadOnly is Requests without the copies, for callers that only
// read the summaries (the scheduler's reclaim pass, every 2 s). The
// summaries, and the slices and maps in them, are shared with the cache:
// never modify them.
func (s Store) RequestsReadOnly(project string) ([]Summary, error) {
	list, err := s.requestList(project)
	if err != nil {
		return nil, err
	}
	if list.sums == nil {
		return []Summary{}, nil
	}
	return list.sums, nil
}

// FEN-465: the desktop polls GET /v1/projects every 2 s, and each call
// listed every project's requests (a copy of every summary) only to count
// them. The counts are kept per project while its requests directory is
// unchanged: every write renames a file into it (writeFile), which moves the
// directory's modification time, as ProjectStamp relies on.

type cachedCounts struct {
	key            fileKey
	open, needsYou int
}

var counts sync.Map // requests dir -> cachedCounts

// requestCounts returns how many of a project's requests are open (not
// resolved) and how many need the person (needs you or review).
func (s Store) requestCounts(project string) (open, needsYou int, err error) {
	dir := filepath.Join(s.projectDir(project), "requests")
	key, err := statKey(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	if countsOff() {
		return requestCountsUncached(s, project)
	}
	if v, ok := counts.Load(dir); ok && v.(cachedCounts).key == key {
		c := v.(cachedCounts)
		return c.open, c.needsYou, nil
	}
	entries, err := s.requestEntries(project)
	if err != nil {
		return 0, 0, err
	}
	for _, c := range entries {
		if c.sum.Status != Resolved {
			open++
		}
		if c.sum.Status == NeedsYou || c.sum.Status == Review {
			needsYou++
		}
	}
	// A write within the file system's time granularity of the read could
	// leave the directory's time unchanged (Linux keeps coarse times), so a
	// directory changed in the last second isn't trusted yet.
	if time.Since(time.Unix(0, key.mtime)) > time.Second {
		counts.Store(dir, cachedCounts{key: key, open: open, needsYou: needsYou})
	}
	return open, needsYou, nil
}

// countsOff: while /tmp/fen-daemon-fen465-off exists, the counts are made
// the old way (every summary copied on every call), so the daemon's idle CPU
// can be compared in the same running build (FEN-465).
func countsOff() bool {
	_, err := os.Stat("/tmp/fen-daemon-fen465-off")
	return err == nil
}

func requestCountsUncached(s Store, project string) (open, needsYou int, err error) {
	list, err := s.Requests(project)
	for _, sum := range list {
		if sum.Status != Resolved {
			open++
		}
		if sum.Status == NeedsYou || sum.Status == Review {
			needsYou++
		}
	}
	return open, needsYou, err
}

type cachedAttachment struct {
	key  fileKey
	meta Attachment
}

var attachmentsPresent sync.Map // attachment ID -> cachedAttachment

// hasAttachmentCached is HasAttachment that remembers a present attachment
// while its data file is unchanged, instead of reading its metadata file on
// every sync exchange.
func (s Store) hasAttachmentCached(a Attachment) bool {
	if !validAttachment(a) {
		return false
	}
	info, err := os.Lstat(s.AttachmentPath(a))
	if err != nil || !info.Mode().IsRegular() || info.Size() != a.Size {
		return false
	}
	key := keyOf(info)
	if v, ok := attachmentsPresent.Load(a.ID); ok && v.(cachedAttachment).key == key && v.(cachedAttachment).meta == a {
		return true
	}
	if !s.HasAttachment(a) {
		return false
	}
	attachmentsPresent.Store(a.ID, cachedAttachment{key, a})
	return true
}

// cachedGraph is a project's link graph with the titles and statuses its
// thread rows show, valid while no request file or project.json changed.
type cachedGraph struct {
	signature string
	edges     []edge
	requests  map[int]Request
}

var graphs sync.Map // project dir -> cachedGraph

// projectSignature names the current version of every file the graph is
// built from.
func (s Store) projectSignature(project string) (string, error) {
	dir := s.projectDir(project)
	var b strings.Builder
	key, err := statKey(filepath.Join(dir, "project.json"))
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "%v", key)
	entries, err := os.ReadDir(filepath.Join(dir, "requests"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, "|%s%v", entry.Name(), keyOf(info))
	}
	return b.String(), nil
}

// related answers Related from the cached graph when nothing changed.
func (s Store) related(project string, n int) ([]Related, error) {
	p, err := s.Project(project)
	if err != nil {
		return nil, err
	}
	dir := s.projectDir(project)
	signature, sigErr := s.projectSignature(project)
	var graph cachedGraph
	if v, ok := graphs.Load(dir); ok && sigErr == nil && v.(cachedGraph).signature == signature {
		graph = v.(cachedGraph)
	} else {
		// FEN-836: any write (a status change, a new message) changes the
		// signature. Re-reading and rescanning all 633 requests of a busy
		// project for one thread's links took ~90 ms; the requests and their
		// references come from the per-file caches MirrorThreads uses, so
		// only changed files are read and scanned again.
		requests, keys, err := s.mirrorRequests(project)
		if err != nil {
			return nil, err
		}
		all := edgesWith(p, requests, func(n int, r Request) []found { return s.cachedMentions(project, p, n, r, keys[n]) })
		graph = cachedGraph{signature: signature, edges: all, requests: map[int]Request{}}
		for number, r := range requests {
			graph.requests[number] = Request{Number: r.Number, Title: r.Title, Status: r.Status}
		}
		if sigErr == nil {
			graphs.Store(dir, graph)
		}
	}
	if _, ok := graph.requests[n]; !ok {
		return nil, ErrNotFound
	}
	// relatedFor appends to the rows' mention lists; give it its own.
	own := make([]edge, len(graph.edges))
	for i, e := range graph.edges {
		e.Sources = slices.Clone(e.Sources)
		own[i] = e
	}
	return relatedFor(n, graph.requests, own), nil
}

type cachedRequest struct {
	key fileKey
	r   Request
}

var fullRequests sync.Map // request path -> cachedRequest

// sharedRequest is Request for read-only callers, parsing the file only when
// it changed (FEN-468: the scheduler's Running read every working request in
// full every 2 s). The value shares its slices with the cache: never modify
// it.
func (s Store) sharedRequest(project string, n int) (Request, error) {
	if !projectID.MatchString(project) || n < 1 {
		return Request{}, ErrNotFound
	}
	path := s.requestPath(project, n)
	key, err := statKey(path)
	if err != nil {
		fullRequests.Delete(path)
		if errors.Is(err, os.ErrNotExist) {
			return Request{}, ErrNotFound
		}
		return Request{}, err
	}
	return s.sharedRequestAt(path, key)
}

// sharedRequestAt is sharedRequest for a file whose version the caller just
// read (a request list entry's key): no second stat.
func (s Store) sharedRequestAt(path string, key fileKey) (Request, error) {
	if v, ok := fullRequests.Load(path); ok && v.(cachedRequest).key == key {
		r := v.(cachedRequest).r
		if r.Deleted {
			return Request{}, ErrNotFound
		}
		return r, nil
	}
	var r Request
	if err := readJSON(path, &r); err != nil {
		return Request{}, err
	}
	fullRequests.Store(path, cachedRequest{key: key, r: r})
	if r.Deleted {
		return Request{}, ErrNotFound
	}
	return r, nil
}
