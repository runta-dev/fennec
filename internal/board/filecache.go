package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

// replicaHeader is what lock() and SyncStatus need from replica.json, and
// what a write appending to it needs besides the events.
type replicaHeader struct {
	ID     string
	Clock  uint64
	Seen   map[string]uint64
	Events int
}

// journalKey identifies the on-disk state of both replica.json and replica.log.
type journalKey struct {
	base fileKey
	log  fileKey
}

func (s Store) journalStatKey() (journalKey, error) {
	baseKey, err := statKey(s.replicaPath())
	if err != nil {
		return journalKey{}, err
	}
	logKey, _ := statKey(s.replicaLogPath())
	return journalKey{base: baseKey, log: logKey}, nil
}

// cachedReplica is what this process knows of one version of the journal
// (replica.json plus any matching replica.log). A lock needs only head; a
// write needs the events or derived index; only sync and recovery decode
// every event (state).
type cachedReplica struct {
	key          journalKey
	head         replicaHeader
	base         journalLogBase
	baseHeader   bool // true when replica.json is in header-first layout
	logExists    bool
	logMerged    bool // true when a base-mismatched replica.log had missing events merged in memory
	logRedundant bool // true when a base-mismatched replica.log's events are all already in replica.json
	logValidEnd  int64
	logFileSize  int64
	logEvents    int
	// events is the events as JSON array elements (comma separated, no
	// brackets), as the complete journal (base + log) holds them; nil when not known.
	events []byte
	// last is the newest event's version and object, when events is known.
	last Mutation
	// index has each event's span in events by object; nil until a write
	// asked for it. Extended in place by writes, under the board lock.
	index journalIndex
	// knownObjects tracks object paths present in the journal without decoding
	// replica.json, populated from cache/replica.index + replica.log for seedObjects.
	knownObjects *knownObjectSet
	// syncIdx indexes state.Events by origin, object, and routing device for
	// O(delta) Sync catch-up, targeted materialization, and seedObjects lookups.
	syncIdx *replicaSyncIndex
	// state is the decoded journal, shared: never modify it.
	state *ReplicaState
}

type knownObjectSet struct {
	mu      sync.Mutex
	objects map[string]bool
}

func (k *knownObjectSet) has(object string) bool {
	k.mu.Lock()
	ok := k.objects[object]
	k.mu.Unlock()
	return ok
}

func (k *knownObjectSet) addEvents(events []Mutation) {
	if len(events) == 0 {
		return
	}
	k.mu.Lock()
	for _, ev := range events {
		k.objects[ev.Object] = true
	}
	k.mu.Unlock()
}

type replicaSyncIndex struct {
	mu           sync.Mutex
	count        int
	last         Mutation
	byOrigin     map[string][]int
	byObject     map[string][]int
	originDevice map[string]string
}

func buildReplicaSyncIndex(events []Mutation) *replicaSyncIndex {
	idx := &replicaSyncIndex{
		byOrigin:     map[string][]int{},
		byObject:     map[string][]int{},
		originDevice: map[string]string{},
	}
	idx.appendLocked(events, 0)
	return idx
}

func (idx *replicaSyncIndex) appendLocked(events []Mutation, start int) {
	for i := start; i < len(events); i++ {
		ev := events[i]
		list := idx.byOrigin[ev.Origin]
		if len(list) > 0 && events[list[len(list)-1]].Clock > ev.Clock {
			k := sort.Search(len(list), func(j int) bool {
				return events[list[j]].Clock > ev.Clock
			})
			list = slices.Insert(list, k, i)
		} else {
			list = append(list, i)
		}
		idx.byOrigin[ev.Origin] = list
		idx.byObject[ev.Object] = append(idx.byObject[ev.Object], i)
		if ev.Object == "routing.json" {
			if dev, ok := routingEventDevice(ev); ok && dev != "" {
				idx.originDevice[ev.Origin] = dev
			}
		}
	}
	idx.count = len(events)
	idx.last = lastOf(events)
}

func (idx *replicaSyncIndex) matches(count int, last Mutation) bool {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if idx.count != count {
		return false
	}
	return count == 0 || sameMutation(idx.last, last)
}

func (idx *replicaSyncIndex) append(events []Mutation, start int) {
	idx.mu.Lock()
	idx.appendLocked(events, start)
	idx.mu.Unlock()
}

func (idx *replicaSyncIndex) hasObject(object string) bool {
	idx.mu.Lock()
	_, ok := idx.byObject[object]
	idx.mu.Unlock()
	return ok
}

func (idx *replicaSyncIndex) cloneOriginDevices() map[string]string {
	idx.mu.Lock()
	out := maps.Clone(idx.originDevice)
	idx.mu.Unlock()
	if out == nil {
		return map[string]string{}
	}
	return out
}

func (idx *replicaSyncIndex) eventsForObject(events []Mutation, object string) []Mutation {
	idx.mu.Lock()
	positions := idx.byObject[object]
	out := make([]Mutation, 0, len(positions))
	for _, pos := range positions {
		if pos < len(events) {
			out = append(out, events[pos])
		}
	}
	idx.mu.Unlock()
	return out
}

func (idx *replicaSyncIndex) eventsForObjects(events []Mutation, only map[string]bool) []Mutation {
	idx.mu.Lock()
	total := 0
	for obj := range only {
		total += len(idx.byObject[obj])
	}
	out := make([]Mutation, 0, total)
	for obj := range only {
		for _, pos := range idx.byObject[obj] {
			if pos < len(events) {
				out = append(out, events[pos])
			}
		}
	}
	idx.mu.Unlock()
	return out
}

func (idx *replicaSyncIndex) eventsAfter(events []Mutation, peerSeen map[string]uint64, maxBytes, maxEvents int) ([]Mutation, bool) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	var pending []string
	for origin, positions := range idx.byOrigin {
		if len(positions) == 0 {
			continue
		}
		lastPos := positions[len(positions)-1]
		if lastPos < len(events) && events[lastPos].Clock > peerSeen[origin] {
			pending = append(pending, origin)
		}
	}
	if len(pending) == 0 {
		return nil, false
	}
	if len(pending) > 1 {
		sort.Strings(pending)
	}
	var out []Mutation
	batchBytes := 0
	for _, origin := range pending {
		positions := idx.byOrigin[origin]
		since := peerSeen[origin]
		start := sort.Search(len(positions), func(i int) bool {
			return positions[i] < len(events) && events[positions[i]].Clock > since
		})
		for _, pos := range positions[start:] {
			if pos >= len(events) {
				continue
			}
			event := events[pos]
			encoded, _ := json.Marshal(event)
			if len(out) > 0 && batchBytes+len(encoded) > maxBytes {
				return out, true
			}
			out = append(out, event)
			batchBytes += len(encoded)
			if len(out) == maxEvents {
				return out, true
			}
		}
	}
	return out, false
}

type cachedRecovered struct {
	key        journalKey
	appliedKey fileKey
}

var (
	replicas    sync.Map // replica path -> cachedReplica
	recovered   sync.Map // replica path -> cachedRecovered
	lockWriters sync.Map // board root -> *atomic.Int32
)

func lockWriterCounter(root string) *atomic.Int32 {
	if v, ok := lockWriters.Load(root); ok {
		return v.(*atomic.Int32)
	}
	c := &atomic.Int32{}
	actual, _ := lockWriters.LoadOrStore(root, c)
	return actual.(*atomic.Int32)
}

func hasActiveWriter(root string) bool {
	if v, ok := lockWriters.Load(root); ok {
		return v.(*atomic.Int32).Load() > 0
	}
	return false
}

func (s Store) appliedPath() string { return filepath.Join(s.root(), "replica-applied.json") }

func (s Store) rememberRecovered() {
	jkey, err := s.journalStatKey()
	if err != nil {
		return
	}
	appliedKey, err := statKey(s.appliedPath())
	if err != nil {
		return
	}
	recovered.Store(s.replicaPath(), cachedRecovered{key: jkey, appliedKey: appliedKey})
}

// isRecoveredFast reports whether the journal is already fully materialized
// without acquiring the exclusive board lock. Any active in-process lock
// holder (multi-commit transaction), mismatch, pending merge, missing applied
// marker, or concurrent write falls back to s.lock().
func (s Store) isRecoveredFast() bool {
	if hasActiveWriter(s.root()) {
		return false
	}
	path := s.replicaPath()
	jkey, err := s.journalStatKey()
	if errors.Is(err, os.ErrNotExist) {
		recovered.Delete(path)
		return true
	}
	if err != nil {
		return false
	}
	appliedKey, err := statKey(s.appliedPath())
	if err != nil {
		return false
	}
	want := cachedRecovered{key: jkey, appliedKey: appliedKey}
	if v, ok := recovered.Load(path); ok && v.(cachedRecovered) == want {
		return true
	}
	c, err := s.replicaHeaderAt(path, jkey)
	if err != nil || c.logMerged || c.logRedundant {
		return false
	}
	var applied int
	if readJSON(s.appliedPath(), &applied) != nil || applied != c.head.Events {
		return false
	}
	// Re-verify keys did not move while reading replica-applied.json.
	jkey2, err := s.journalStatKey()
	if err != nil || jkey2 != jkey {
		return false
	}
	appliedKey2, err := statKey(s.appliedPath())
	if err != nil || appliedKey2 != appliedKey {
		return false
	}
	recovered.Store(path, want)
	return true
}

// replicaSaves serializes saves' reuse of a cached events encoding, which
// they extend in place.
var replicaSaves sync.Mutex

func headerOf(state ReplicaState) replicaHeader {
	return replicaHeader{ID: state.ID, Clock: state.Clock, Seen: state.Seen, Events: len(state.Events)}
}

func lastOf(events []Mutation) Mutation {
	if len(events) == 0 {
		return Mutation{}
	}
	return Mutation{Version: events[len(events)-1].Version, Object: events[len(events)-1].Object}
}

// loadReplica returns the parsed journal (replica.json plus any matching
// replica.log), parsing only when it changed since the last read. The result
// is shared: callers must not modify it (replica() hands out a safe copy).
func (s Store) loadReplica() (ReplicaState, error) {
	path := s.replicaPath()
	jkey, err := s.journalStatKey()
	if errors.Is(err, os.ErrNotExist) {
		return ReplicaState{}, ErrNotFound
	}
	if err != nil {
		return ReplicaState{}, err
	}
	if cached, ok := replicas.Load(path); ok && cached.(cachedReplica).key == jkey && cached.(cachedReplica).state != nil {
		return *cached.(cachedReplica).state, nil
	}
	data, err := readJournalFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ReplicaState{}, ErrNotFound
	}
	if err != nil {
		return ReplicaState{}, err
	}
	var state ReplicaState
	if err = json.Unmarshal(data, &state); err != nil {
		return state, err
	}
	if state.Seen == nil {
		state.Seen = map[string]uint64{}
	}
	baseHead := headerOf(state)
	base := baseOf(baseHead, jkey.base.size)
	_, _, baseHeader := splitJournal(data)
	events := journalEvents(data, state)
	var logExists, logMerged, logRedundant bool
	var logValidEnd, logFileSize int64
	var logEvents int
	if jkey.log != (fileKey{}) {
		if storedBase, recs, validEnd, fileSize, ok := readJournalLogAny(s.replicaLogPath()); ok {
			if storedBase == base {
				logExists = true
				logValidEnd = validEnd
				logFileSize = fileSize
				for _, rec := range recs {
					state.Clock = rec.Clock
					for k, v := range rec.Seen {
						state.Seen[k] = v
					}
					state.Events = append(state.Events, rec.Events...)
					logEvents += len(rec.Events)
					if events != nil {
						for _, ev := range rec.Events {
							if events, err = appendEvent(events, ev); err != nil {
								events = nil
								break
							}
						}
					}
				}
			} else if storedBase.ID == state.ID {
				// Base mismatch on the same replica (e.g. an older build
				// overwrote replica.json while replica.log held confirmed
				// events, or a crash happened right after compaction before
				// replica.log was unlinked). Merge any missing events instead
				// of discarding the log.
				if mergeJournalLogEvents(&state, recs) > 0 {
					logMerged = true
					events = nil
				} else {
					logRedundant = true
				}
			}
		}
	}
	// Stored under the key taken before the read: if either file was replaced
	// or appended in between, the next stat sees the new key and reads again.
	replicas.Store(path, cachedReplica{
		key:          jkey,
		head:         headerOf(state),
		base:         base,
		baseHeader:   baseHeader,
		logExists:    logExists,
		logMerged:    logMerged,
		logRedundant: logRedundant,
		logValidEnd:  logValidEnd,
		logFileSize:  logFileSize,
		logEvents:    logEvents,
		events:       events,
		last:         lastOf(state.Events),
		syncIdx:      buildReplicaSyncIndex(state.Events),
		state:        &state,
	})
	return state, nil
}

// loadReplicaCached returns the cached replica with decoded state and sync
// index. exists is false when replica.json does not yet exist.
func (s Store) loadReplicaCached() (cachedReplica, bool, error) {
	path := s.replicaPath()
	jkey, err := s.journalStatKey()
	if errors.Is(err, os.ErrNotExist) {
		return cachedReplica{}, false, nil
	}
	if err != nil {
		return cachedReplica{}, false, err
	}
	if v, ok := replicas.Load(path); ok {
		c := v.(cachedReplica)
		if c.key == jkey && c.state != nil && c.syncIdx != nil {
			return c, true, nil
		}
	}
	if _, err := s.loadReplica(); err != nil {
		if errors.Is(err, ErrNotFound) {
			return cachedReplica{}, false, nil
		}
		return cachedReplica{}, false, err
	}
	if v, ok := replicas.Load(path); ok {
		c := v.(cachedReplica)
		if c.state != nil {
			if c.syncIdx == nil {
				c.syncIdx = buildReplicaSyncIndex(c.state.Events)
				replicas.Store(path, c)
			}
			return c, true, nil
		}
	}
	return cachedReplica{}, false, fmt.Errorf("board journal changed while it was read")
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

// saveReplica writes the full journal to replica.json (compacting away any
// replica.log) and keeps it as the cached copy, so the next lock does not
// parse what this process just wrote.
//
// FEN-836: encoding the whole journal (61,000 events, 26 MB) for every write
// took most of a Mark done's ~130 ms. Events are only ever appended to the
// journal they were read from, so the encoding of the ones already saved
// (or read from the file) is kept and only new events are encoded.
func (s Store) saveReplica(state ReplicaState) error {
	path := s.replicaPath()
	replicaSaves.Lock()
	defer replicaSaves.Unlock()
	var events []byte
	var index journalIndex
	var syncIdx *replicaSyncIndex
	encoded := 0
	if v, ok := replicas.Load(path); ok {
		c := v.(cachedReplica)
		if n := c.head.Events; c.events != nil && n <= len(state.Events) && (n == 0 || sameMutation(c.last, state.Events[n-1])) {
			// Extending in place is safe: every cached entry is a prefix of
			// this one and reads only up to its own length.
			events, encoded = c.events, n
			if c.index != nil {
				index = c.index
			}
			if c.syncIdx != nil && c.syncIdx.matches(n, c.last) {
				syncIdx = c.syncIdx
			}
		}
	}
	for _, event := range state.Events[encoded:] {
		start := len(events)
		if start > 0 {
			start++
		}
		var err error
		if events, err = appendEvent(events, event); err != nil {
			return err
		}
		if index != nil {
			if spans, ok := index[event.Object]; ok {
				*spans = append(*spans, eventSpan{start, len(events)})
			} else {
				index[event.Object] = &[]eventSpan{{start, len(events)}}
			}
		}
	}
	if state.Events == nil {
		events = nil
	} else if events == nil {
		events = []byte{}
	}
	state.Seen = maps.Clone(state.Seen)
	state.Events = slices.Clip(state.Events)
	if syncIdx != nil {
		syncIdx.append(state.Events, encoded)
	} else {
		syncIdx = buildReplicaSyncIndex(state.Events)
	}
	return s.writeJournal(path, cachedReplica{head: headerOf(state), events: events, last: lastOf(state.Events), index: index, syncIdx: syncIdx, state: &state})
}

// writeJournal writes c's header and events as the compacted replica.json,
// removes any superseded replica.log, and caches c under the file's new
// identity.
func (s Store) writeJournal(path string, c cachedReplica) error {
	head, err := journalHead(c.head)
	if err != nil {
		return err
	}
	if c.events == nil {
		err = writeFileParts(path, head, []byte("null}"))
	} else {
		err = writeFileParts(path, head, []byte{'['}, c.events, []byte("]}"))
	}
	if err != nil {
		replicas.Delete(path)
		return err
	}
	_ = os.Remove(s.replicaLogPath())
	if baseKey, err := statKey(path); err == nil {
		c.key = journalKey{base: baseKey}
		c.base = baseOf(c.head, baseKey.size)
		c.baseHeader = true
		c.logExists = false
		c.logMerged = false
		c.logRedundant = false
		c.logValidEnd = 0
		c.logFileSize = 0
		c.logEvents = 0
		if c.events != nil && baseKey.size >= journalLogMinBaseBytes {
			if c.index == nil {
				if idx, count, _, ok := scanEvents(c.events); ok && count == c.head.Events {
					c.index = idx
				}
			}
			if c.index != nil {
				writeJournalIndex(s.replicaIndexPath(), baseKey, int64(len(head)+1), c.head.Events, c.index)
			}
		}
		replicas.Store(path, c)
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

// replicaHeader reads the replica's ID, clock, Seen and event count, from
// the cache or else from the start of replica.json plus any matching
// replica.log. Callers must not modify Seen.
func (s Store) replicaHeader() (replicaHeader, error) {
	path := s.replicaPath()
	jkey, err := s.journalStatKey()
	if errors.Is(err, os.ErrNotExist) {
		return replicaHeader{}, ErrNotFound
	}
	if err != nil {
		return replicaHeader{}, err
	}
	c, err := s.replicaHeaderAt(path, jkey)
	if err != nil {
		return replicaHeader{}, err
	}
	return c.head, nil
}

func (s Store) replicaHeaderAt(path string, jkey journalKey) (cachedReplica, error) {
	if cached, ok := replicas.Load(path); ok && cached.(cachedReplica).key == jkey {
		return cached.(cachedReplica), nil
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return cachedReplica{}, ErrNotFound
	}
	if err != nil {
		return cachedReplica{}, err
	}
	h, ok := readJournalHead(file)
	file.Close()
	if !ok {
		state, err := s.loadReplica()
		if err != nil {
			return cachedReplica{}, err
		}
		if cached, ok := replicas.Load(path); ok {
			return cached.(cachedReplica), nil
		}
		return cachedReplica{key: jkey, head: headerOf(state)}, nil
	}
	base := baseOf(h, jkey.base.size)
	var logExists bool
	var logValidEnd, logFileSize int64
	var logEvents int
	if jkey.log != (fileKey{}) {
		if storedBase, recs, validEnd, fileSize, ok := readJournalLogAny(s.replicaLogPath()); ok {
			if storedBase == base {
				logExists = true
				logValidEnd = validEnd
				logFileSize = fileSize
				for _, rec := range recs {
					h.Clock = rec.Clock
					for k, v := range rec.Seen {
						h.Seen[k] = v
					}
					h.Events += len(rec.Events)
					logEvents += len(rec.Events)
				}
			} else if storedBase.ID == h.ID {
				state, err := s.loadReplica()
				if err != nil {
					return cachedReplica{}, err
				}
				if cached, ok := replicas.Load(path); ok {
					return cached.(cachedReplica), nil
				}
				return cachedReplica{key: jkey, head: headerOf(state)}, nil
			}
		}
	}
	c := cachedReplica{
		key:         jkey,
		head:        h,
		base:        base,
		baseHeader:  true,
		logExists:   logExists,
		logValidEnd: logValidEnd,
		logFileSize: logFileSize,
		logEvents:   logEvents,
	}
	replicas.Store(path, c)
	return c, nil
}

// knownObjectLookup returns a fast O(1) object-presence predicate for
// seedObjects without decoding the full replica.json when an index is cached
// or available on disk.
func (s Store) knownObjectLookup() func(string) bool {
	path := s.replicaPath()
	jkey, err := s.journalStatKey()
	if err != nil {
		return func(string) bool { return false }
	}
	if v, ok := replicas.Load(path); ok {
		c := v.(cachedReplica)
		if c.key == jkey {
			if c.syncIdx != nil {
				return c.syncIdx.hasObject
			}
			if c.index != nil {
				idx := c.index
				return func(object string) bool { _, ok := idx[object]; return ok }
			}
			if c.knownObjects != nil {
				return c.knownObjects.has
			}
			if c.state != nil {
				c.syncIdx = buildReplicaSyncIndex(c.state.Events)
				replicas.Store(path, c)
				return c.syncIdx.hasObject
			}
		}
	}
	if known, ok := s.knownObjectsFromIndex(path, jkey); ok {
		if v, loaded := replicas.Load(path); loaded {
			c := v.(cachedReplica)
			if c.key == jkey && c.knownObjects == nil {
				c.knownObjects = known
				replicas.Store(path, c)
			}
		}
		return known.has
	}
	c, err := s.scanJournal(path, jkey)
	if err != nil {
		return func(string) bool { return false }
	}
	if c.syncIdx != nil {
		return c.syncIdx.hasObject
	}
	if c.index != nil {
		idx := c.index
		return func(object string) bool { _, ok := idx[object]; return ok }
	}
	if c.state != nil {
		c.syncIdx = buildReplicaSyncIndex(c.state.Events)
		replicas.Store(path, c)
		return c.syncIdx.hasObject
	}
	return func(string) bool { return false }
}

func (s Store) knownObjectsFromIndex(path string, jkey journalKey) (*knownObjectSet, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	baseHead, eventsOffset, ok := readJournalHeadWithOffset(f)
	f.Close()
	if !ok {
		return nil, false
	}
	var objects map[string]bool
	if eventsOffset >= 0 {
		var hit bool
		objects, hit = loadJournalIndexObjects(s.replicaIndexPath(), jkey.base, eventsOffset, baseHead.Events)
		if !hit {
			return nil, false
		}
	} else {
		objects = map[string]bool{}
	}
	if jkey.log != (fileKey{}) {
		base := baseOf(baseHead, jkey.base.size)
		if storedBase, recs, _, _, lok := readJournalLogAny(s.replicaLogPath()); lok {
			if storedBase == base {
				for _, rec := range recs {
					for _, ev := range rec.Events {
						objects[ev.Object] = true
					}
				}
			} else if storedBase.ID == baseHead.ID {
				return nil, false
			}
		}
	}
	return &knownObjectSet{objects: objects}, true
}

// journalView is what commit needs of the journal to append an object's
// events: its header (Seen is the caller's copy), whether the object has
// events yet, and those events, in journal order.
type journalView struct {
	head   replicaHeader
	known  bool
	object []Mutation
	cached cachedReplica
	path   string
}

// journalFor reads the journal for a write to object. When cache/replica.index
// matches replica.json, it reads only that object's byte spans via ReadAt plus
// replica.log, avoiding reading or scanning the full replica.json. Otherwise it
// scans replica.json (writing replica.index for subsequent commands) or falls
// back to decoding an old-layout journal whole.
func (s Store) journalFor(object string) (journalView, error) {
	path := s.replicaPath()
	view := journalView{path: path}
	jkey, err := s.journalStatKey()
	if errors.Is(err, os.ErrNotExist) {
		view.head = replicaHeader{ID: randomID(), Seen: map[string]uint64{}}
		return view, nil
	}
	if err != nil {
		return view, err
	}
	var c cachedReplica
	if v, ok := replicas.Load(path); ok && v.(cachedReplica).key == jkey && (v.(cachedReplica).state != nil || v.(cachedReplica).index != nil) {
		c = v.(cachedReplica)
	} else if indexed, hit, err := s.journalForIndexed(path, jkey, object); err != nil {
		return view, err
	} else if hit {
		return indexed, nil
	} else if c, err = s.scanJournal(path, jkey); err != nil {
		return view, err
	}
	view.cached = c
	view.head = c.head
	view.head.Seen = maps.Clone(c.head.Seen)
	if c.state != nil {
		if c.syncIdx != nil {
			view.object = c.syncIdx.eventsForObject(c.state.Events, object)
			view.known = len(view.object) > 0
			return view, nil
		}
		for _, event := range c.state.Events {
			if event.Object == object {
				view.known = true
				view.object = append(view.object, event)
			}
		}
		return view, nil
	}
	if spans, ok := c.index[object]; ok {
		view.known = true
		for _, span := range *spans {
			var event Mutation
			if err := json.Unmarshal(c.events[span.start:span.end], &event); err != nil {
				return view, err
			}
			view.object = append(view.object, event)
		}
	}
	return view, nil
}

// journalForIndexed answers journalFor using cache/replica.index + ReadAt on
// replica.json + replica.log, without reading the rest of replica.json.
func (s Store) journalForIndexed(path string, jkey journalKey, object string) (journalView, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return journalView{}, false, err
	}
	defer f.Close()
	baseHead, eventsOffset, ok := readJournalHeadWithOffset(f)
	if !ok {
		return journalView{}, false, nil
	}
	view := journalView{path: path}
	if eventsOffset >= 0 {
		spans, found, hit := lookupJournalIndex(s.replicaIndexPath(), jkey.base, eventsOffset, baseHead.Events, object)
		if !hit {
			return journalView{}, false, nil
		}
		if found {
			view.known = true
			var buf []byte
			for _, sp := range spans {
				n := sp.end - sp.start
				if cap(buf) < n {
					buf = make([]byte, n)
				} else {
					buf = buf[:n]
				}
				if _, err := f.ReadAt(buf, eventsOffset+int64(sp.start)); err != nil {
					return journalView{}, false, nil
				}
				var ev Mutation
				if err := json.Unmarshal(buf, &ev); err != nil {
					return journalView{}, false, nil
				}
				view.object = append(view.object, ev)
			}
		}
	}
	base := baseOf(baseHead, jkey.base.size)
	head := baseHead
	head.Seen = maps.Clone(baseHead.Seen)
	var logExists bool
	var logValidEnd, logFileSize int64
	var logEvents int
	if jkey.log != (fileKey{}) {
		if storedBase, recs, validEnd, fileSize, ok := readJournalLogAny(s.replicaLogPath()); ok {
			if storedBase == base {
				logExists = true
				logValidEnd = validEnd
				logFileSize = fileSize
				for _, rec := range recs {
					head.Clock = rec.Clock
					for k, v := range rec.Seen {
						head.Seen[k] = v
					}
					head.Events += len(rec.Events)
					logEvents += len(rec.Events)
					for _, ev := range rec.Events {
						if ev.Object == object {
							view.known = true
							view.object = append(view.object, ev)
						}
					}
				}
			} else if storedBase.ID == baseHead.ID {
				return journalView{}, false, nil
			}
		}
	}
	view.head = head
	view.cached = cachedReplica{
		key:         jkey,
		head:        head,
		base:        base,
		baseHeader:  true,
		logExists:   logExists,
		logValidEnd: logValidEnd,
		logFileSize: logFileSize,
		logEvents:   logEvents,
	}
	return view, true, nil
}

// scanJournal reads replica.json (and any matching replica.log) and indexes
// its events without decoding them, falling back to decoding it whole.
func (s Store) scanJournal(path string, jkey journalKey) (cachedReplica, error) {
	data, err := readJournalFile(path)
	if err != nil {
		return cachedReplica{}, err
	}
	if baseHead, events, ok := splitJournal(data); ok {
		base := baseOf(baseHead, jkey.base.size)
		if jkey.log != (fileKey{}) {
			if storedBase, _, _, _, lok := readJournalLogAny(s.replicaLogPath()); lok && storedBase != base && storedBase.ID == baseHead.ID {
				// Base mismatch on the same replica: decode and merge via loadReplica.
				goto fullDecode
			}
		}
		c := cachedReplica{key: jkey, head: baseHead, base: base, baseHeader: true, events: events, index: journalIndex{}}
		c.head.Seen = maps.Clone(baseHead.Seen)
		if events == nil {
			s.applyLogToScanned(&c, jkey)
			replicas.Store(path, c)
			return c, nil
		}
		if index, count, last, ok := scanEvents(events); ok && count == baseHead.Events {
			if count == 0 {
				c.index = index
				if digestWrites.Load() && jkey.base.size >= journalLogMinBaseBytes {
					if headBytes, herr := journalHead(baseHead); herr == nil {
						writeJournalIndex(s.replicaIndexPath(), jkey.base, int64(len(headBytes)+1), baseHead.Events, index)
					}
				}
				s.applyLogToScanned(&c, jkey)
				replicas.Store(path, c)
				return c, nil
			}
			if err := json.Unmarshal(events[last.start:last.end], &c.last); err == nil {
				c.last.Fields = nil
				c.index = index
				if digestWrites.Load() && jkey.base.size >= journalLogMinBaseBytes {
					if headBytes, herr := journalHead(baseHead); herr == nil {
						writeJournalIndex(s.replicaIndexPath(), jkey.base, int64(len(headBytes)+1), baseHead.Events, index)
					}
				}
				s.applyLogToScanned(&c, jkey)
				replicas.Store(path, c)
				return c, nil
			}
		}
	}
fullDecode:
	if _, err := s.loadReplica(); err != nil {
		return cachedReplica{}, err
	}
	v, ok := replicas.Load(path)
	if !ok || v.(cachedReplica).state == nil {
		return cachedReplica{}, fmt.Errorf("board journal changed while it was read")
	}
	return v.(cachedReplica), nil
}

func (s Store) applyLogToScanned(c *cachedReplica, jkey journalKey) {
	if jkey.log == (fileKey{}) {
		return
	}
	recs, validEnd, fileSize, matched := readJournalLog(s.replicaLogPath(), c.base)
	if !matched {
		return
	}
	c.logExists = true
	c.logValidEnd = validEnd
	c.logFileSize = fileSize
	for _, rec := range recs {
		c.head.Clock = rec.Clock
		for k, v := range rec.Seen {
			c.head.Seen[k] = v
		}
		c.head.Events += len(rec.Events)
		c.logEvents += len(rec.Events)
		if c.events == nil && len(rec.Events) > 0 {
			c.events = []byte{}
		}
		for _, ev := range rec.Events {
			start := len(c.events)
			if start > 0 {
				start++
			}
			var err error
			if c.events, err = appendEvent(c.events, ev); err != nil {
				return
			}
			if c.index != nil {
				if spans, ok := c.index[ev.Object]; ok {
					*spans = append(*spans, eventSpan{start, len(c.events)})
				} else {
					c.index[ev.Object] = &[]eventSpan{{start, len(c.events)}}
				}
			}
			c.last = Mutation{Version: ev.Version, Object: ev.Object}
		}
	}
}

// appendJournal saves the journal view was read from with events added
// after it (their clocks and view.head.Seen already updated by the caller).
// For large journals in header-first layout, it appends a CRC-protected record
// to replica.log and fsyncs it; when the log reaches compaction limits (or for
// small/old-layout journals), it compacts into replica.json.
func (s Store) appendJournal(view journalView, added []Mutation) error {
	exists := view.cached.key.base != (fileKey{})
	seenDelta := map[string]uint64{view.head.ID: view.head.Clock}
	_, err := s.appendJournalDelta(view.path, view.cached, exists, view.head, seenDelta, added)
	return err
}

func (s Store) appendJournalDelta(path string, c cachedReplica, exists bool, nextHead replicaHeader, seenDelta map[string]uint64, added []Mutation) (cachedReplica, error) {
	replicaSaves.Lock()
	defer replicaSaves.Unlock()

	nextHead.Seen = maps.Clone(nextHead.Seen)
	nextHead.Events = c.head.Events + len(added)

	isCurrent := false
	if exists {
		if cur, ok := replicas.Load(path); ok && cur.(cachedReplica).key == c.key {
			isCurrent = true
		}
	}

	// Append-only path: write and fsync only the new record to replica.log.
	if exists && c.baseHeader && !c.logMerged && !c.logRedundant && c.base.Size >= journalLogMinBaseBytes && c.logEvents+len(added) <= journalLogMaxEvents {
		frame, err := encodeJournalLogRecord(journalLogRecord{
			Clock:  nextHead.Clock,
			Seen:   seenDelta,
			Events: added,
		})
		if err == nil && c.logValidEnd+int64(len(frame)) <= journalLogMaxBytes {
			newEnd, err := appendJournalLog(s.replicaLogPath(), c.base, c.logExists, c.logValidEnd, c.logFileSize, frame)
			if err != nil {
				replicas.Delete(path)
				return cachedReplica{}, err
			}
			logKey, statErr := statKey(s.replicaLogPath())
			next := cachedReplica{
				key:          journalKey{base: c.key.base, log: logKey},
				head:         nextHead,
				base:         c.base,
				baseHeader:   true,
				logExists:    true,
				logValidEnd:  newEnd,
				logFileSize:  newEnd,
				logEvents:    c.logEvents + len(added),
				last:         c.last,
				index:        c.index,
				knownObjects: c.knownObjects,
			}
			if !isCurrent {
				next.index = nil
				next.knownObjects = nil
			}
			if c.events != nil || (c.state != nil && len(c.state.Events) == 0) {
				events := c.events
				if !isCurrent && events != nil {
					events = slices.Clip(events)
				}
				if events == nil && len(added) > 0 {
					events = []byte{}
				}
				for _, event := range added {
					start := len(events)
					if start > 0 {
						start++
					}
					var aerr error
					if events, aerr = appendEvent(events, event); aerr != nil {
						events = nil
						next.index = nil
						break
					}
					if next.index != nil {
						if spans, ok := next.index[event.Object]; ok {
							*spans = append(*spans, eventSpan{start, len(events)})
						} else {
							next.index[event.Object] = &[]eventSpan{{start, len(events)}}
						}
					}
					next.last = Mutation{Version: event.Version, Object: event.Object}
				}
				next.events = events
			}
			if c.state != nil {
				state := *c.state
				prevLen := len(state.Events)
				state.Clock, state.Seen = nextHead.Clock, nextHead.Seen
				if isCurrent {
					state.Events = append(state.Events, added...)
				} else {
					state.Events = append(slices.Clip(state.Events), added...)
				}
				next.last = lastOf(state.Events)
				next.state = &state
				if isCurrent && c.syncIdx != nil && c.syncIdx.matches(prevLen, c.last) {
					c.syncIdx.append(state.Events, prevLen)
					next.syncIdx = c.syncIdx
				} else {
					next.syncIdx = buildReplicaSyncIndex(state.Events)
				}
			}
			if next.knownObjects != nil {
				next.knownObjects.addEvents(added)
			}
			if statErr != nil {
				replicas.Delete(path)
				return next, nil
			}
			replicas.Store(path, next)
			return next, nil
		}
	}

	// Compaction / full-rewrite path: if view came from the indexed fast path,
	// load the base + log events before compacting into replica.json.
	if exists && c.events == nil && c.state == nil && c.key.base != (fileKey{}) {
		scanned, err := s.scanJournal(path, c.key)
		if err != nil {
			return cachedReplica{}, err
		}
		c = scanned
		isCurrent = true
	}
	events := c.events
	if !isCurrent && events != nil {
		events = slices.Clip(events)
	}
	if events == nil && c.state != nil && c.state.Events != nil {
		events = []byte{}
		for _, event := range c.state.Events {
			var err error
			if events, err = appendEvent(events, event); err != nil {
				return cachedReplica{}, err
			}
		}
	}
	if events == nil && len(added) > 0 {
		events = []byte{}
	}
	next := cachedReplica{head: nextHead, last: c.last, index: c.index, knownObjects: c.knownObjects}
	if !isCurrent {
		next.index = nil
		next.knownObjects = nil
	}
	if !exists && c.index == nil && c.state == nil {
		// No journal file yet: the added events are all there is.
		next.index = journalIndex{}
	}
	for _, event := range added {
		start := len(events)
		if start > 0 {
			start++
		}
		var err error
		// Extending in place is safe: every cached entry is a prefix of this
		// one and reads only up to its own length.
		if events, err = appendEvent(events, event); err != nil {
			return cachedReplica{}, err
		}
		if next.index != nil {
			if spans, ok := next.index[event.Object]; ok {
				*spans = append(*spans, eventSpan{start, len(events)})
			} else {
				next.index[event.Object] = &[]eventSpan{{start, len(events)}}
			}
		}
		next.last = Mutation{Version: event.Version, Object: event.Object}
	}
	next.events = events
	if c.state != nil {
		state := *c.state
		prevLen := len(state.Events)
		state.Clock, state.Seen = nextHead.Clock, nextHead.Seen
		if len(added) > 0 {
			if isCurrent {
				state.Events = append(state.Events, added...)
			} else {
				state.Events = append(slices.Clip(state.Events), added...)
			}
		}
		next.last = lastOf(state.Events)
		next.state = &state
		if isCurrent && c.syncIdx != nil && c.syncIdx.matches(prevLen, c.last) {
			c.syncIdx.append(state.Events, prevLen)
			next.syncIdx = c.syncIdx
		} else {
			next.syncIdx = buildReplicaSyncIndex(state.Events)
		}
	}
	if next.knownObjects != nil {
		next.knownObjects.addEvents(added)
	}
	if err := s.writeJournal(path, next); err != nil {
		return cachedReplica{}, err
	}
	if v, ok := replicas.Load(path); ok {
		return v.(cachedReplica), nil
	}
	return next, nil
}

// cachedSummary is one request file's summary. data is the summary as JSON,
// so callers outside the package get their own copy (summaries carry slices
// and pointers); sum() is the decoded value read-only code here shares, and
// head the part of it list order, counts and the link graph read, which an
// entry from the digest has without decoding the rest.
type cachedSummary struct {
	key               fileKey
	data              []byte
	head              summaryHead
	decoded           *decodedSummary
	deleted           bool
	followUp          bool
	attachmentsLoaded bool
	attachments       []Attachment
}

type summaryHead struct {
	Number  int       `json:"number"`
	Title   string    `json:"title"`
	Status  string    `json:"status"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	Links   []Link    `json:"links,omitempty"`
}

func headOf(sum Summary) summaryHead {
	return summaryHead{Number: sum.Number, Title: sum.Title, Status: sum.Status, Created: sum.Created, Updated: sum.Updated, Links: sum.Links}
}

type decodedSummary struct {
	once sync.Once
	sum  Summary
}

// sum is the entry's whole summary, decoded from data on first use. Shared:
// read only.
func (c cachedSummary) sum() Summary {
	c.decoded.once.Do(func() { _ = json.Unmarshal(c.data, &c.decoded.sum) })
	return c.decoded.sum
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
	if c, ok := s.digestSummary(project, n, key); ok {
		summaries.Store(path, c)
		return c, nil
	}
	var r Request
	if err = readJSON(path, &r); err != nil {
		return cachedSummary{}, err
	}
	c := cachedSummary{key: key, deleted: r.Deleted, followUp: r.HasPendingFollowUp(), attachmentsLoaded: true, attachments: RequestAttachments(r)}
	if c.data, err = json.Marshal(summarize(r)); err != nil {
		return cachedSummary{}, err
	}
	// Decode the stored JSON rather than keep summarize's value, which still
	// points into r.
	c.decoded = &decodedSummary{}
	if err = json.Unmarshal(c.data, &c.decoded.sum); err != nil {
		return cachedSummary{}, err
	}
	c.decoded.once.Do(func() {})
	c.head = headOf(c.decoded.sum)
	summaries.Store(path, c)
	s.recordSummary(project, n, c)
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
	settled bool
	entries []cachedSummary     // in list order (requestBefore)
	sums    *listSummaries      // entries' summaries, same order; nil for no list
	index   *cachedRequestIndex // RequestIndex projection, same key; nil for no list
}

type listSummaries struct {
	once sync.Once
	sums []Summary
}

// summaries is the list's entries' summaries, decoded when first asked for.
// Shared: read only.
func (l cachedList) summaries() []Summary {
	if l.sums == nil {
		return nil
	}
	l.sums.once.Do(func() {
		l.sums.sums = make([]Summary, len(l.entries))
		for i, c := range l.entries {
			l.sums.sums[i] = c.sum()
		}
	})
	return l.sums.sums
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
	numbers := make(map[int]bool, len(entries))
	for _, entry := range entries {
		n, err := strconv.Atoi(strings.TrimSuffix(entry.Name(), ".json"))
		if err != nil || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		numbers[n] = true
		if c, err := s.summaryEntry(project, n); err == nil {
			out = append(out, c)
		}
	}
	s.keepRequests(project, numbers)
	s.saveDigest(project)
	slices.SortStableFunc(out, func(a, b cachedSummary) int {
		if headBefore(a.head, b.head) {
			return -1
		}
		if headBefore(b.head, a.head) {
			return 1
		}
		return 0
	})
	list := cachedList{key: key, entries: slices.Clip(out), sums: &listSummaries{}, index: &cachedRequestIndex{}}
	// A write within the file system's time granularity of the read could
	// leave the directory's time unchanged (Linux keeps coarse times), so a
	// directory changed in the last second isn't trusted yet.
	if time.Since(time.Unix(0, key.mtime)) > time.Second {
		list.settled = true
		requestLists.Store(dir, list)
	}
	return list, nil
}

// sharedRequests is Requests for read-only code in this package: the same
// list in the same order, without copying each summary (FEN-275: the
// scheduler lists every project several times a step).
func (s Store) sharedRequests(project string) ([]Summary, error) {
	list, err := s.requestList(project)
	return list.summaries(), err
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
	return list.summaries(), nil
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
		if c.head.Status != Resolved {
			open++
		}
		if c.head.Status == NeedsYou || c.head.Status == Review {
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
	index     edgeIndex
	requests  map[int]Request
}

var graphs sync.Map // project dir -> cachedGraph

// projectSignature names the current version of every file the graph is
// built from.
func (s Store) projectSignature(project string) (string, error) {
	dir := s.projectDir(project)
	key, err := statKey(filepath.Join(dir, "project.json"))
	if err != nil {
		return "", err
	}
	reqDir := filepath.Join(dir, "requests")
	reqKey, reqErr := statKey(reqDir)
	if errors.Is(reqErr, os.ErrNotExist) {
		return fmt.Sprintf("d:%v|none", key), nil
	}
	if reqErr != nil {
		return "", reqErr
	}
	// Every write renames a temp file into requests/ (writeFile), which moves
	// the directory's mtime. Once the directory has been quiet for over a
	// second (coarse filesystem times), two stats identify the project without
	// stat()ing every request file.
	if time.Since(time.Unix(0, reqKey.mtime)) > time.Second {
		return fmt.Sprintf("d:%v|%v", key, reqKey), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "f:%v", key)
	entries, err := os.ReadDir(reqDir)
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
		requests, keys, err := s.graphRequests(project)
		if err != nil {
			return nil, err
		}
		all := edgesWith(p, requests, s.mentionsOf(project, p, keys))
		s.saveDigest(project)
		graph = cachedGraph{signature: signature, index: indexEdges(all), requests: map[int]Request{}}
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
	return relatedForIndexed(n, graph.requests, graph.index), nil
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
