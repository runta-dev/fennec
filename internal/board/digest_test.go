package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

type boardView struct {
	Requests        []Summary
	Related         []Related
	Open, NeedsYou  int
	ThreadIndexText string
}

func viewBoard(t *testing.T, s Store, project string) boardView {
	t.Helper()
	var v boardView
	var err error
	if v.Requests, err = s.Requests(project); err != nil {
		t.Fatal(err)
	}
	if v.Related, err = s.Related(project, 1); err != nil {
		t.Fatal(err)
	}
	if v.Open, v.NeedsYou, err = s.requestCounts(project); err != nil {
		t.Fatal(err)
	}
	if err := s.MirrorThreads(project); err != nil {
		t.Fatal(err)
	}
	index, err := os.ReadFile(filepath.Join(s.threadsDir(project), "INDEX.md"))
	if err != nil {
		t.Fatal(err)
	}
	v.ThreadIndexText = string(index)
	return v
}

// A new process answers lists, counts and links from the digest the last
// one left, without reading the request files.
func TestDigestServesANewProcessWithoutReadingRequests(t *testing.T) {
	s, p, _ := journalBoard(t)
	newProcess(t)
	want := viewBoard(t, s, p.ID)
	if len(want.Requests) != 3 || len(want.Related) != 2 {
		t.Fatalf("board: %d requests, related %+v", len(want.Requests), want.Related)
	}
	if _, err := os.Stat(summariesPath(s.digestPath(p.ID))); err != nil {
		t.Fatal("no digest written:", err)
	}
	newProcess(t)
	if os.Geteuid() != 0 {
		// Unreadable request files keep their identity; only a read fails.
		requests, _ := filepath.Glob(filepath.Join(s.projectDir(p.ID), "requests", "*.json"))
		for _, path := range requests {
			if err := os.Chmod(path, 0); err != nil {
				t.Fatal(err)
			}
			defer os.Chmod(path, 0600)
		}
	}
	if got := viewBoard(t, s, p.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("new process\n got %+v\nwant %+v", got, want)
	}
}

// A long-lived process (the runner, a resident) keeps what it learns in
// memory; the one-shot command entry points leave a digest for the next
// command.
func TestOnlyOneShotCommandsWriteTheDigest(t *testing.T) {
	s, p, _ := journalBoard(t)
	newProcess(t)
	if err := os.RemoveAll(filepath.Join(s.root(), "cache")); err != nil {
		t.Fatal(err)
	}
	digestWrites.Store(false)
	if _, err := s.Requests(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.MirrorThreads(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.digestPath(p.ID)); !os.IsNotExist(err) {
		t.Fatal("a long-lived process wrote the digest:", err)
	}
	newProcess(t)
	digestWrites.Store(false)
	var out strings.Builder
	if err := Call(s.Home, "GET", "/v1/projects/"+p.ID+"/requests", nil, &out); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(summariesPath(s.digestPath(p.ID))); err != nil {
		t.Fatal("board-call left no digest:", err)
	}
}

func TestDigestIgnoresRequestFilesChangedSince(t *testing.T) {
	s, p, _ := journalBoard(t)
	newProcess(t)
	viewBoard(t, s, p.ID)
	// Another process (or an older build, which keeps no digest) changes a
	// request and a title.
	path := s.requestPath(p.ID, 2)
	var raw map[string]any
	if err := readJSON(path, &raw); err != nil {
		t.Fatal(err)
	}
	raw["title"] = "Renamed elsewhere"
	if err := writeJSON(path, raw); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	got := viewBoard(t, s, p.ID)
	titles := map[int]string{}
	for _, r := range got.Requests {
		titles[r.Number] = r.Title
	}
	if titles[2] != "Renamed elsewhere" || !strings.Contains(got.ThreadIndexText, "Renamed elsewhere") {
		t.Fatalf("stale digest used: %v\n%s", titles, got.ThreadIndexText)
	}
	for _, rel := range got.Related {
		if rel.Number == 2 && rel.Title != "Renamed elsewhere" {
			t.Fatalf("stale link title: %+v", rel)
		}
	}
}

func TestDigestIgnoresDamagedFiles(t *testing.T) {
	s, p, _ := journalBoard(t)
	newProcess(t)
	want := viewBoard(t, s, p.ID)
	for _, garbage := range [][]byte{[]byte("{not json"), []byte(summariesMagic + "\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff")} {
		if err := os.WriteFile(s.digestPath(p.ID), garbage, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(summariesPath(s.digestPath(p.ID)), garbage, 0600); err != nil {
			t.Fatal(err)
		}
		newProcess(t)
		if got := viewBoard(t, s, p.ID); !reflect.DeepEqual(got, want) {
			t.Fatalf("damaged digest %q\n got %+v\nwant %+v", garbage, got, want)
		}
	}
	// Valid JSON with a summary sidecar that ends early.
	newProcess(t)
	viewBoard(t, s, p.ID)
	sidecar, _ := os.ReadFile(summariesPath(s.digestPath(p.ID)))
	if err := os.WriteFile(summariesPath(s.digestPath(p.ID)), sidecar[:len(sidecar)-10], 0600); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	if got := viewBoard(t, s, p.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("truncated sidecar\n got %+v\nwant %+v", got, want)
	}
}

func TestReadSummariesKeepsOnlyMatchingVersions(t *testing.T) {
	requests := map[string]*requestDigest{
		"1": {Key: digestKey{1, 2, 3}, Summary: json.RawMessage(`{"number":1}`)},
		"2": {Key: digestKey{4, 5, 6}, Summary: json.RawMessage(`{"number":2}`)},
	}
	data := appendSummaries(nil, requests)
	loaded := map[string]*requestDigest{"1": {Key: digestKey{1, 2, 3}}, "2": {Key: digestKey{4, 5, 7}}}
	readSummaries(data, loaded)
	if string(loaded["1"].Summary) != `{"number":1}` || loaded["2"].Summary != nil {
		t.Fatalf("summaries: %s / %s", loaded["1"].Summary, loaded["2"].Summary)
	}
}

func inode(t *testing.T, path string) uint64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Sys().(*syscall.Stat_t).Ino
}

// A new process trusts a thread mirror file only while it is the file the
// digest says was written: one edited or deleted by hand is written again,
// and an untouched one is left alone.
func TestMirrorInANewProcessRewritesOnlyFilesThatChanged(t *testing.T) {
	s, p, _ := journalBoard(t)
	newProcess(t)
	if err := s.MirrorThreads(p.ID); err != nil {
		t.Fatal(err)
	}
	dir := s.threadsDir(p.ID)
	edited, deleted, untouched := filepath.Join(dir, "FEN-1.md"), filepath.Join(dir, "FEN-2.md"), filepath.Join(dir, "FEN-3.md")
	want, err := os.ReadFile(edited)
	if err != nil {
		t.Fatal(err)
	}
	wantDeleted, _ := os.ReadFile(deleted)
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(edited, append(want, "edited by hand\n"...), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(deleted); err != nil {
		t.Fatal(err)
	}
	before := inode(t, untouched)
	if os.Geteuid() != 0 {
		// Comparing it with a fresh rendering would read it, and fail.
		if err := os.Chmod(untouched, 0); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(untouched, 0600)
	}
	newProcess(t)
	if err := s.MirrorThreads(p.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(edited); string(got) != string(want) {
		t.Fatalf("edited thread file kept:\n%s", got)
	}
	if got, err := os.ReadFile(deleted); err != nil || string(got) != string(wantDeleted) {
		t.Fatalf("deleted thread file not written again: %v", err)
	}
	if inode(t, untouched) != before {
		t.Fatal("an unchanged thread file was rewritten")
	}
}
