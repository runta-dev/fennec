package board

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash/crc32"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
)

// Agents on the cloud computer run each board command as its own process
// (`fennec-terminal thread progress`, `board-call`). The per-file caches in
// filecache.go start empty in every one of them, so each command read every
// request file of the project in full: on a real account's 633 threads,
// ~30 MB of JSON and half a second or more for a list, a thread's links or
// a write's thread mirror. A project's digest keeps what those need from each
// request file (its summary and the references in its text) and which version
// of each thread mirror file is on disk, under .fen/board/cache. Every entry
// names the identity (size, modification time, inode) of the file it was
// made from, like the in-memory caches, and is used only while that file is
// unchanged; the digest is derived, never written durably, and a missing,
// stale or unreadable one only costs reading the files again.
//
// The summaries, most of the digest's bytes, are in a sidecar of
// length-prefixed records (<project>.summaries) rather than in its JSON:
// decoding them as JSON took most of the time a list spent on the digest.

const digestVersion = 2

const (
	digestDeltaMagic     = "fennec-delta-1\n"
	digestDeltaHeaderLen = len(digestDeltaMagic) + 8
	digestDeltaRecMagic  = "DREC"
)

var (
	// Compaction thresholds for the incremental digest delta log (package
	// vars so tests can exercise compaction without hundreds of writes).
	digestDeltaMaxBytes int64 = 256 << 10
	digestDeltaMaxRecs        = 200
)

type digestKey struct {
	Size  int64  `json:"s"`
	Mtime int64  `json:"m"`
	Inode uint64 `json:"i"`
}

func digestKeyOf(k fileKey) digestKey { return digestKey{k.size, k.mtime, k.inode} }

func (d digestKey) is(k fileKey) bool {
	return k != (fileKey{}) && d == digestKey{k.size, k.mtime, k.inode}
}

// requestDigest is what lists and links need from one version of a request
// file. Attachments are kept out of the digest (they were ~80% of the JSON on
// large boards) and loaded on demand by MissingAttachments when HasAttachments
// is true.
type requestDigest struct {
	Key  digestKey    `json:"key"`
	Head *summaryHead `json:"head,omitempty"`
	// Summary is the summary JSON, kept in the sidecar.
	Summary        json.RawMessage `json:"-"`
	Deleted        bool            `json:"deleted,omitempty"`
	FollowUp       bool            `json:"follow_up,omitempty"`
	HasAttachments bool            `json:"has_attachments,omitempty"`
	// Mentions are scanMentions' references, read with project key
	// MentionsKey ("" until scanned).
	MentionsKey string        `json:"mentions_key,omitempty"`
	Mentions    []digestFound `json:"mentions,omitempty"`
}

type digestFound struct {
	To     int     `json:"to"`
	Source Mention `json:"source"`
}

// mirrorDigest is the thread version (a hash of threadVersion) a mirror
// file was written from, and that file's identity after the write.
type mirrorDigest struct {
	Version string    `json:"version"`
	File    digestKey `json:"file"`
}

type projectDigest struct {
	Version  int                       `json:"version"`
	Gen      uint64                    `json:"gen,omitempty"`
	Requests map[string]*requestDigest `json:"requests"`
	Mirror   map[string]mirrorDigest   `json:"mirror"`
}

type digestDelta struct {
	Requests       map[string]*requestDelta `json:"r,omitempty"`
	RemovedReq     []string                 `json:"dr,omitempty"`
	Mirrors        map[string]mirrorDigest  `json:"m,omitempty"`
	RemovedMirrors []string                 `json:"dm,omitempty"`
}

type requestDelta struct {
	Key            digestKey       `json:"key"`
	HasSummary     bool            `json:"hs,omitempty"`
	Head           *summaryHead    `json:"head,omitempty"`
	Summary        json.RawMessage `json:"sum,omitempty"`
	Deleted        bool            `json:"deleted,omitempty"`
	FollowUp       bool            `json:"follow_up,omitempty"`
	HasAttachments bool            `json:"has_attachments,omitempty"`
	HasMentions    bool            `json:"hm,omitempty"`
	MentionsKey    string          `json:"mk,omitempty"`
	Mentions       []digestFound   `json:"mn,omitempty"`
}

type digestPending struct {
	summaries      map[string]bool
	mentions       map[string]bool
	removedReq     map[string]bool
	mirrors        map[string]bool
	removedMirrors map[string]bool
}

type digestState struct {
	mu         sync.Mutex
	loaded     bool
	hasBase    bool
	deltaBytes int64
	deltaRecs  int
	data       projectDigest
	dirty      bool
	pending    digestPending
}

var digests sync.Map // digest path -> *digestState

func (s Store) digestPath(project string) string {
	return filepath.Join(s.root(), "cache", project+".json")
}

func summariesPath(digestPath string) string {
	return digestPath[:len(digestPath)-len(".json")] + ".summaries"
}

func deltaPath(digestPath string) string {
	return digestPath[:len(digestPath)-len(".json")] + ".delta"
}

func randomGen() uint64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	v := binary.BigEndian.Uint64(b[:])
	if v == 0 {
		v = 1
	}
	return v
}

// digest is the project's digest, read from disk once per process.
func (s Store) digest(project string) (*digestState, string) {
	path := s.digestPath(project)
	v, _ := digests.LoadOrStore(path, &digestState{})
	d := v.(*digestState)
	d.mu.Lock()
	if !d.loaded {
		d.loaded = true
		if data, err := os.ReadFile(path); err == nil {
			var stored projectDigest
			if json.Unmarshal(data, &stored) == nil && stored.Version == digestVersion && stored.Requests != nil {
				d.data = stored
				if d.data.Mirror == nil {
					d.data.Mirror = map[string]mirrorDigest{}
				}
				if data, err := os.ReadFile(summariesPath(path)); err == nil {
					readSummaries(data, d.data.Requests)
				}
				if stored.Gen != 0 {
					d.hasBase = true
					if delta, err := os.ReadFile(deltaPath(path)); err == nil {
						if recs, ok := readDigestDelta(delta, stored.Gen, &d.data); ok {
							d.deltaBytes = int64(len(delta))
							d.deltaRecs = recs
						}
					}
				}
			}
		}
		if d.data.Requests == nil {
			d.data = projectDigest{Version: digestVersion, Requests: map[string]*requestDigest{}}
		}
		if d.data.Mirror == nil {
			d.data.Mirror = map[string]mirrorDigest{}
		}
	}
	d.mu.Unlock()
	return d, path
}

func digestDeltaHeader(gen uint64) []byte {
	out := make([]byte, digestDeltaHeaderLen)
	copy(out, digestDeltaMagic)
	binary.BigEndian.PutUint64(out[len(digestDeltaMagic):], gen)
	return out
}

func encodeDigestDeltaRecord(delta digestDelta) ([]byte, error) {
	payload, err := json.Marshal(delta)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 12+len(payload))
	copy(out[:4], digestDeltaRecMagic)
	binary.BigEndian.PutUint32(out[4:8], uint32(len(payload)))
	binary.BigEndian.PutUint32(out[8:12], crc32.ChecksumIEEE(payload))
	copy(out[12:], payload)
	return out, nil
}

// readDigestDelta applies every valid record in data whose generation header
// matches gen. A truncated or corrupted trailing record stops reading without
// discarding earlier valid records.
func readDigestDelta(data []byte, gen uint64, dst *projectDigest) (int, bool) {
	if len(data) < digestDeltaHeaderLen || string(data[:len(digestDeltaMagic)]) != digestDeltaMagic {
		return 0, false
	}
	if binary.BigEndian.Uint64(data[len(digestDeltaMagic):digestDeltaHeaderLen]) != gen {
		return 0, false
	}
	rest := data[digestDeltaHeaderLen:]
	recs := 0
	for len(rest) >= 12 {
		if string(rest[:4]) != digestDeltaRecMagic {
			break
		}
		length := binary.BigEndian.Uint32(rest[4:8])
		wantCRC := binary.BigEndian.Uint32(rest[8:12])
		if uint64(length) > uint64(len(rest)-12) {
			break
		}
		payload := rest[12 : 12+length]
		if crc32.ChecksumIEEE(payload) != wantCRC {
			break
		}
		var delta digestDelta
		if json.Unmarshal(payload, &delta) != nil {
			break
		}
		applyDigestDelta(dst, delta)
		rest = rest[12+length:]
		recs++
	}
	return recs, true
}

func applyDigestDelta(dst *projectDigest, delta digestDelta) {
	for _, name := range delta.RemovedReq {
		delete(dst.Requests, name)
	}
	for name, rd := range delta.Requests {
		if rd == nil {
			continue
		}
		e := dst.Requests[name]
		if e == nil || e.Key != rd.Key {
			e = &requestDigest{Key: rd.Key}
			dst.Requests[name] = e
		}
		if rd.HasSummary {
			e.Head = rd.Head
			e.Summary = rd.Summary
			e.Deleted = rd.Deleted
			e.FollowUp = rd.FollowUp
			e.HasAttachments = rd.HasAttachments
		}
		if rd.HasMentions {
			e.MentionsKey = rd.MentionsKey
			e.Mentions = rd.Mentions
		}
	}
	for _, name := range delta.RemovedMirrors {
		delete(dst.Mirror, name)
	}
	for name, m := range delta.Mirrors {
		dst.Mirror[name] = m
	}
}

// summariesMagic starts the sidecar; records follow it, each the request
// number, the identity of the file the summary was made from, and the
// summary JSON, length-prefixed.
const summariesMagic = "fennec-summaries-1\n"

func appendSummaries(out []byte, requests map[string]*requestDigest) []byte {
	out = append(out, summariesMagic...)
	for name, e := range requests {
		n, err := strconv.Atoi(name)
		if err != nil || e.Summary == nil {
			continue
		}
		out = binary.AppendUvarint(out, uint64(n))
		out = binary.AppendVarint(out, e.Key.Size)
		out = binary.AppendVarint(out, e.Key.Mtime)
		out = binary.AppendUvarint(out, e.Key.Inode)
		out = binary.AppendUvarint(out, uint64(len(e.Summary)))
		out = append(out, e.Summary...)
	}
	return out
}

// readSummaries gives each request digest the summary the sidecar has for
// the same file version. A malformed sidecar gives none.
func readSummaries(data []byte, requests map[string]*requestDigest) {
	if !bytes.HasPrefix(data, []byte(summariesMagic)) {
		return
	}
	data = data[len(summariesMagic):]
	found := map[string]json.RawMessage{}
	for len(data) > 0 {
		var fields [5]uint64
		var key digestKey
		for i := range fields {
			var size int
			if i == 1 || i == 2 {
				var v int64
				v, size = binary.Varint(data)
				if i == 1 {
					key.Size = v
				} else {
					key.Mtime = v
				}
			} else {
				fields[i], size = binary.Uvarint(data)
			}
			if size <= 0 {
				return
			}
			data = data[size:]
		}
		key.Inode = fields[3]
		length := fields[4]
		if length > uint64(len(data)) {
			return
		}
		name := strconv.FormatUint(fields[0], 10)
		if e := requests[name]; e != nil && e.Key == key {
			found[name] = json.RawMessage(data[:length:length])
		}
		data = data[length:]
	}
	for name, summary := range found {
		requests[name].Summary = summary
	}
}

// entry returns request n's digest for file version key, replacing one made
// from another version. Hold d.mu.
func (d *digestState) entry(n int, key fileKey) *requestDigest {
	name := strconv.Itoa(n)
	e := d.data.Requests[name]
	if e == nil || !e.Key.is(key) {
		e = &requestDigest{Key: digestKeyOf(key)}
		d.data.Requests[name] = e
	}
	return e
}

// digestSummary is request n's cached summary from the digest, when it was
// made from file version key.
func (s Store) digestSummary(project string, n int, key fileKey) (cachedSummary, bool) {
	d, _ := s.digest(project)
	d.mu.Lock()
	defer d.mu.Unlock()
	e := d.data.Requests[strconv.Itoa(n)]
	if e == nil || !e.Key.is(key) || e.Summary == nil || e.Head == nil {
		return cachedSummary{}, false
	}
	return cachedSummary{
		key:               key,
		data:              e.Summary,
		head:              *e.Head,
		decoded:           &decodedSummary{},
		deleted:           e.Deleted,
		followUp:          e.FollowUp,
		attachmentsLoaded: !e.HasAttachments,
	}, true
}

func (s Store) recordSummary(project string, n int, c cachedSummary) {
	if c.key == (fileKey{}) {
		return
	}
	d, _ := s.digest(project)
	d.mu.Lock()
	name := strconv.Itoa(n)
	e := d.entry(n, c.key)
	head := c.head
	e.Head, e.Summary, e.Deleted, e.FollowUp, e.HasAttachments = &head, c.data, c.deleted, c.followUp, len(c.attachments) > 0
	if d.pending.summaries == nil {
		d.pending.summaries = map[string]bool{}
	}
	d.pending.summaries[name] = true
	delete(d.pending.removedReq, name)
	d.dirty = true
	d.mu.Unlock()
}

// digestMentions is request n's references from the digest, when they were
// read from file version key with project key projectKey.
func (s Store) digestMentions(project string, n int, key fileKey, projectKey string) ([]found, bool) {
	d, _ := s.digest(project)
	d.mu.Lock()
	defer d.mu.Unlock()
	e := d.data.Requests[strconv.Itoa(n)]
	if e == nil || !e.Key.is(key) || e.MentionsKey == "" || e.MentionsKey != projectKey {
		return nil, false
	}
	out := make([]found, len(e.Mentions))
	for i, f := range e.Mentions {
		out[i] = found{To: f.To, Source: f.Source}
	}
	return out, true
}

func (s Store) recordMentions(project string, n int, key fileKey, projectKey string, list []found) {
	if key == (fileKey{}) || projectKey == "" {
		return
	}
	d, _ := s.digest(project)
	d.mu.Lock()
	name := strconv.Itoa(n)
	e := d.entry(n, key)
	e.MentionsKey = projectKey
	e.Mentions = make([]digestFound, len(list))
	for i, f := range list {
		e.Mentions[i] = digestFound{To: f.To, Source: f.Source}
	}
	if d.pending.mentions == nil {
		d.pending.mentions = map[string]bool{}
	}
	d.pending.mentions[name] = true
	delete(d.pending.removedReq, name)
	d.dirty = true
	d.mu.Unlock()
}

// keepRequests drops the digests of request files no longer in the project.
func (s Store) keepRequests(project string, numbers map[int]bool) {
	d, _ := s.digest(project)
	d.mu.Lock()
	for name := range d.data.Requests {
		if n, err := strconv.Atoi(name); err != nil || !numbers[n] {
			delete(d.data.Requests, name)
			if d.pending.removedReq == nil {
				d.pending.removedReq = map[string]bool{}
			}
			d.pending.removedReq[name] = true
			delete(d.pending.summaries, name)
			delete(d.pending.mentions, name)
			d.dirty = true
		}
	}
	d.mu.Unlock()
}

func mirrorHash(version string) string {
	sum := sha256.Sum256([]byte(version))
	return hex.EncodeToString(sum[:16])
}

// mirroredOnDisk reports whether the mirror file name, whose identity is
// file, was written from version (by any process), per the digest.
func (s Store) mirroredOnDisk(project, name, version string, file fileKey) bool {
	d, _ := s.digest(project)
	d.mu.Lock()
	defer d.mu.Unlock()
	m, ok := d.data.Mirror[name]
	return ok && m.Version == mirrorHash(version) && m.File.is(file)
}

func (s Store) recordMirror(project, name, version string, file fileKey) {
	if file == (fileKey{}) {
		return
	}
	d, _ := s.digest(project)
	d.mu.Lock()
	d.data.Mirror[name] = mirrorDigest{Version: mirrorHash(version), File: digestKeyOf(file)}
	if d.pending.mirrors == nil {
		d.pending.mirrors = map[string]bool{}
	}
	d.pending.mirrors[name] = true
	delete(d.pending.removedMirrors, name)
	d.dirty = true
	d.mu.Unlock()
}

func (s Store) forgetMirror(project, name string) {
	d, _ := s.digest(project)
	d.mu.Lock()
	if _, ok := d.data.Mirror[name]; ok {
		delete(d.data.Mirror, name)
		if d.pending.removedMirrors == nil {
			d.pending.removedMirrors = map[string]bool{}
		}
		d.pending.removedMirrors[name] = true
		delete(d.pending.mirrors, name)
		d.dirty = true
	}
	d.mu.Unlock()
}

// digestWrites is set by the one-shot command entry points (AgentCommand,
// Call, Command): their process ends with the command, and the next one
// starts from the digest it leaves. A long-lived process reads the digest
// but keeps what it learns in memory; rewriting the digest after each of
// its writes made a warm Mark done ~3 ms slower, and the next command
// brings the few changed entries up to date itself.
var digestWrites atomic.Bool

// saveDigest persists changes made to the project's digest by this process.
// When a base snapshot already exists and the delta log is within compaction
// limits, only the changed entries are appended to <project>.delta; otherwise
// the base snapshot (<project>.json, <project>.summaries, fresh <project>.delta)
// is compacted. All digest files are derived: no fsync, and failures are ignored.
func (s Store) saveDigest(project string) {
	if !digestWrites.Load() {
		return
	}
	d, path := s.digest(project)
	d.mu.Lock()
	if !d.dirty {
		d.mu.Unlock()
		return
	}
	// Try incremental append when we have a base snapshot and the delta log
	// has room.
	if d.hasBase && d.deltaBytes < digestDeltaMaxBytes && d.deltaRecs < digestDeltaMaxRecs {
		delta := d.buildDeltaLocked()
		rec, err := encodeDigestDeltaRecord(delta)
		if err == nil && int64(len(rec)) <= digestDeltaMaxBytes/2 {
			d.pending = digestPending{}
			d.dirty = false
			d.deltaBytes += int64(len(rec))
			d.deltaRecs++
			d.mu.Unlock()
			if appendDerived(deltaPath(path), rec) {
				return
			}
			// Delta file vanished or unwritable; fall through to full write
			// on next save (or now if we re-acquire).
			d.mu.Lock()
			d.hasBase = false
			d.dirty = true
		}
	}
	gen := randomGen()
	d.data.Gen = gen
	data, err := json.Marshal(d.data)
	summaries := appendSummaries(nil, d.data.Requests)
	d.pending = digestPending{}
	d.dirty = false
	d.hasBase = true
	d.deltaBytes = int64(digestDeltaHeaderLen)
	d.deltaRecs = 0
	d.mu.Unlock()
	if err != nil || os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	writeDerived(summariesPath(path), summaries)
	writeDerived(path, data)
	writeDerived(deltaPath(path), digestDeltaHeader(gen))
}

func (d *digestState) buildDeltaLocked() digestDelta {
	var delta digestDelta
	if len(d.pending.summaries) > 0 || len(d.pending.mentions) > 0 {
		delta.Requests = map[string]*requestDelta{}
		addReq := func(name string) *requestDelta {
			e := d.data.Requests[name]
			if e == nil {
				return nil
			}
			rd := delta.Requests[name]
			if rd == nil {
				rd = &requestDelta{Key: e.Key}
				delta.Requests[name] = rd
			}
			return rd
		}
		for name := range d.pending.summaries {
			if rd := addReq(name); rd != nil {
				e := d.data.Requests[name]
				rd.HasSummary = true
				rd.Head = e.Head
				rd.Summary = e.Summary
				rd.Deleted = e.Deleted
				rd.FollowUp = e.FollowUp
				rd.HasAttachments = e.HasAttachments
			}
		}
		for name := range d.pending.mentions {
			if rd := addReq(name); rd != nil {
				e := d.data.Requests[name]
				rd.HasMentions = true
				rd.MentionsKey = e.MentionsKey
				rd.Mentions = e.Mentions
			}
		}
	}
	for name := range d.pending.removedReq {
		delta.RemovedReq = append(delta.RemovedReq, name)
	}
	if len(d.pending.mirrors) > 0 {
		delta.Mirrors = map[string]mirrorDigest{}
		for name := range d.pending.mirrors {
			if m, ok := d.data.Mirror[name]; ok {
				delta.Mirrors[name] = m
			}
		}
	}
	for name := range d.pending.removedMirrors {
		delta.RemovedMirrors = append(delta.RemovedMirrors, name)
	}
	return delta
}

// appendDerived appends data to an existing derived file without fsync.
func appendDerived(path string, data []byte) bool {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return false
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	return werr == nil && cerr == nil
}

// writeDerived replaces path with data, without fsync; a failure leaves the
// previous file or none.
func writeDerived(path string, data []byte) {
	temp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(data)
	if closeErr := temp.Close(); err != nil || closeErr != nil {
		return
	}
	_ = os.Rename(temp.Name(), path)
}
