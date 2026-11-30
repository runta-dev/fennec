package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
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

type cachedHeader struct {
	key    fileKey
	header replicaHeader
}

var replicaHeaders sync.Map // replica path -> cachedHeader

// replicaHeader reads the replica's ID, Seen and event count, parsing the file
// only when it changed since the last read. Callers must not modify Seen.
func (s Store) replicaHeader() (replicaHeader, error) {
	path := s.replicaPath()
	key, err := statKey(path)
	if errors.Is(err, os.ErrNotExist) {
		return replicaHeader{}, ErrNotFound
	}
	if err != nil {
		return replicaHeader{}, err
	}
	if cached, ok := replicaHeaders.Load(path); ok && cached.(cachedHeader).key == key {
		return cached.(cachedHeader).header, nil
	}
	var raw struct {
		ID     string            `json:"id"`
		Seen   map[string]uint64 `json:"seen"`
		Events []struct{}        `json:"events"`
	}
	if err = readJSON(path, &raw); err != nil {
		return replicaHeader{}, err
	}
	header := replicaHeader{ID: raw.ID, Seen: raw.Seen, Events: len(raw.Events)}
	if header.Seen == nil {
		header.Seen = map[string]uint64{}
	}
	// Stored under the key taken before the read: if the file was replaced in
	// between, the next stat sees the new key and reads again.
	replicaHeaders.Store(path, cachedHeader{key, header})
	return header, nil
}

// cachedSummary is one request file's summary, kept as JSON so every caller
// gets its own copy (summaries carry slices and pointers).
type cachedSummary struct {
	key      fileKey
	data     []byte
	deleted  bool
	followUp bool
}

var summaries sync.Map // request path -> cachedSummary

// summary returns request n's summary and whether it has a pending follow-up,
// reading the request file only when it changed since the last call.
func (s Store) summary(project string, n int) (Summary, bool, error) {
	if !projectID.MatchString(project) || n < 1 {
		return Summary{}, false, ErrNotFound
	}
	path := s.requestPath(project, n)
	key, err := statKey(path)
	if errors.Is(err, os.ErrNotExist) {
		summaries.Delete(path)
		return Summary{}, false, ErrNotFound
	}
	if err != nil {
		return Summary{}, false, err
	}
	if v, ok := summaries.Load(path); ok && v.(cachedSummary).key == key {
		c := v.(cachedSummary)
		if c.deleted {
			return Summary{}, false, ErrNotFound
		}
		var sum Summary
		if err = json.Unmarshal(c.data, &sum); err != nil {
			return Summary{}, false, err
		}
		return sum, c.followUp, nil
	}
	var r Request
	if err = readJSON(path, &r); err != nil {
		return Summary{}, false, err
	}
	if r.Deleted {
		summaries.Store(path, cachedSummary{key: key, deleted: true})
		return Summary{}, false, ErrNotFound
	}
	followUp := r.HasPendingFollowUp()
	sum := summarize(r)
	data, err := json.Marshal(sum)
	if err != nil {
		return sum, followUp, nil
	}
	summaries.Store(path, cachedSummary{key: key, data: data, followUp: followUp})
	return sum, followUp, nil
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
		requests, err := s.projectRequests(project)
		if err != nil {
			return nil, err
		}
		graph = cachedGraph{signature: signature, edges: edges(p, requests), requests: map[int]Request{}}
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
