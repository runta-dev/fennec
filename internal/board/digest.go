package board

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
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

const digestVersion = 1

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
// file.
type requestDigest struct {
	Key  digestKey    `json:"key"`
	Head *summaryHead `json:"head,omitempty"`
	// Summary is the summary JSON, kept in the sidecar.
	Summary     json.RawMessage `json:"-"`
	Deleted     bool            `json:"deleted,omitempty"`
	FollowUp    bool            `json:"follow_up,omitempty"`
	Attachments []Attachment    `json:"attachments,omitempty"`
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
	Requests map[string]*requestDigest `json:"requests"`
	Mirror   map[string]mirrorDigest   `json:"mirror"`
}

type digestState struct {
	mu     sync.Mutex
	loaded bool
	data   projectDigest
	dirty  bool
}

var digests sync.Map // digest path -> *digestState

func (s Store) digestPath(project string) string {
	return filepath.Join(s.root(), "cache", project+".json")
}

func summariesPath(digestPath string) string {
	return digestPath[:len(digestPath)-len(".json")] + ".summaries"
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
				if data, err := os.ReadFile(summariesPath(path)); err == nil {
					readSummaries(data, d.data.Requests)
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
	return cachedSummary{key: key, data: e.Summary, head: *e.Head, decoded: &decodedSummary{}, deleted: e.Deleted, followUp: e.FollowUp, attachments: e.Attachments}, true
}

func (s Store) recordSummary(project string, n int, c cachedSummary) {
	if c.key == (fileKey{}) {
		return
	}
	d, _ := s.digest(project)
	d.mu.Lock()
	e := d.entry(n, c.key)
	head := c.head
	e.Head, e.Summary, e.Deleted, e.FollowUp, e.Attachments = &head, c.data, c.deleted, c.followUp, c.attachments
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
	e := d.entry(n, key)
	e.MentionsKey = projectKey
	e.Mentions = make([]digestFound, len(list))
	for i, f := range list {
		e.Mentions[i] = digestFound{To: f.To, Source: f.Source}
	}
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
	d.dirty = true
	d.mu.Unlock()
}

func (s Store) forgetMirror(project, name string) {
	d, _ := s.digest(project)
	d.mu.Lock()
	if _, ok := d.data.Mirror[name]; ok {
		delete(d.data.Mirror, name)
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

// saveDigest writes the project's digest when this process changed it. It
// is derived data: no fsync, and a failure is ignored.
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
	data, err := json.Marshal(d.data)
	summaries := appendSummaries(nil, d.data.Requests)
	d.dirty = false
	d.mu.Unlock()
	if err != nil || os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	writeDerived(summariesPath(path), summaries)
	writeDerived(path, data)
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
