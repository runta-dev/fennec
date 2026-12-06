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

func TestDigestOmitsAttachmentsAndLoadsOnDemand(t *testing.T) {
	s, p, _ := journalBoard(t)
	data := attachmentFixture(t)
	saved, err := s.SaveAttachment(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRequestWithAttachments(p.ID, "you", "With image", "see screenshot", []Attachment{saved}); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	if _, err := s.Requests(p.ID); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.digestPath(p.ID))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), saved.ID) || strings.Contains(string(raw), `"attachments"`) {
		t.Fatalf("digest JSON still contains attachment payload: %s", raw)
	}
	if !strings.Contains(string(raw), `"has_attachments":true`) {
		t.Fatalf("digest JSON missing has_attachments marker: %s", raw)
	}
	// Remove the attachment blob and verify MissingAttachments still detects it
	// on demand in a fresh process that loaded summaries from the digest.
	if err := os.Remove(s.AttachmentPath(saved)); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	missing := s.MissingAttachments()
	if len(missing) != 1 || missing[0].Attachment.ID != saved.ID {
		t.Fatalf("MissingAttachments = %+v, want %s", missing, saved.ID)
	}
	// Once restored, MissingAttachments reports none.
	if _, err := s.SaveAttachment(data); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	if got := s.MissingAttachments(); len(got) != 0 {
		t.Fatalf("MissingAttachments after restore = %+v, want none", got)
	}
}

func TestDigestIncrementalDeltaAndCompaction(t *testing.T) {
	origMaxRecs := digestDeltaMaxRecs
	digestDeltaMaxRecs = 8
	t.Cleanup(func() { digestDeltaMaxRecs = origMaxRecs })

	s, p, _ := journalBoard(t)
	newProcess(t)
	viewBoard(t, s, p.ID)

	basePath := s.digestPath(p.ID)
	sumPath := summariesPath(basePath)
	dPath := deltaPath(basePath)
	baseIno := inode(t, basePath)
	sumIno := inode(t, sumPath)
	dInfo0, err := os.Stat(dPath)
	if err != nil {
		t.Fatal("delta file not created:", err)
	}

	// One request changes: saveDigest must append to .delta without rewriting
	// the base .json or .summaries files.
	r1, err := s.Request(p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Progress(p.ID, 1, r1.Session, r1.Agent, "Step 2"); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	got1 := viewBoard(t, s, p.ID)
	if inode(t, basePath) != baseIno || inode(t, sumPath) != sumIno {
		t.Fatal("incremental digest save rewrote base .json or .summaries")
	}
	dInfo1, err := os.Stat(dPath)
	if err != nil || dInfo1.Size() <= dInfo0.Size() {
		t.Fatalf("delta file did not grow: before=%d after=%v err=%v", dInfo0.Size(), dInfo1, err)
	}

	// Next process reads the delta and serves the updated board.
	newProcess(t)
	if got2 := viewBoard(t, s, p.ID); !reflect.DeepEqual(got2, got1) {
		t.Fatalf("delta not applied in new process")
	}

	// Truncated/corrupted trailing bytes in .delta must not break reads.
	rawDelta, _ := os.ReadFile(dPath)
	if err := os.WriteFile(dPath, append(rawDelta, []byte("DREC\x00\x00\x00\x99bad")...), 0600); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	if got3 := viewBoard(t, s, p.ID); !reflect.DeepEqual(got3, got1) {
		t.Fatalf("damaged trailing delta broke reads")
	}

	// Enough incremental saves trigger compaction back into base .json + .summaries.
	r2, err := s.Request(p.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	compacted := false
	for i := range 8 {
		if _, err := s.Progress(p.ID, 2, r2.Session, r2.Agent, strings.Repeat("x", i+1)); err != nil {
			t.Fatal(err)
		}
		if inode(t, basePath) != baseIno && inode(t, sumPath) != sumIno {
			compacted = true
			break
		}
		newProcess(t)
		viewBoard(t, s, p.ID)
	}
	if !compacted {
		t.Fatal("digest did not compact after exceeding delta record limit")
	}
	// After compaction, the board still reads identically in a fresh process.
	newProcess(t)
	if got := viewBoard(t, s, p.ID); len(got.Requests) != 3 {
		t.Fatalf("post-compaction viewBoard: %d requests", len(got.Requests))
	}
}

func TestDigestMixedVersionCompatibility(t *testing.T) {
	s, p, _ := journalBoard(t)
	newProcess(t)
	want := viewBoard(t, s, p.ID)

	// Simulate an old build overwriting <project>.json with a v1 digest while
	// leaving an older .delta file behind. The new build must ignore both and
	// rebuild a fresh version 2 digest without serving stale summaries.
	v1 := `{"version":1,"requests":{"1":{"key":{"s":1,"m":1,"i":1},"attachments":[{"id":"old"}]}},"mirror":{}}`
	if err := os.WriteFile(s.digestPath(p.ID), []byte(v1), 0600); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	got := viewBoard(t, s, p.ID)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("v1 overwrite served stale view")
	}
	var stored projectDigest
	raw, err := os.ReadFile(s.digestPath(p.ID))
	if err != nil || json.Unmarshal(raw, &stored) != nil || stored.Version != digestVersion || stored.Gen == 0 {
		t.Fatalf("expected version %d digest with non-zero Gen, got %s (%v)", digestVersion, raw, err)
	}

	// A .delta file with a mismatched Gen containing a bogus summary for the
	// current file key must be ignored (never serving stale/wrong summaries).
	req1Key, err := statKey(s.requestPath(p.ID, 1))
	if err != nil {
		t.Fatal(err)
	}
	bogusDelta := digestDelta{
		Requests: map[string]*requestDelta{
			"1": {
				Key:        digestKeyOf(req1Key),
				HasSummary: true,
				Head:       &summaryHead{Number: 1, Title: "STALE BOGUS TITLE", Status: Working},
				Summary:    json.RawMessage(`{"number":1,"title":"STALE BOGUS TITLE","status":"working"}`),
			},
		},
	}
	rec, err := encodeDigestDeltaRecord(bogusDelta)
	if err != nil {
		t.Fatal(err)
	}
	wrongGen := stored.Gen ^ 0xdeadbeef
	if wrongGen == 0 {
		wrongGen = 1
	}
	if err := os.WriteFile(deltaPath(s.digestPath(p.ID)), append(digestDeltaHeader(wrongGen), rec...), 0600); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	gotAfter := viewBoard(t, s, p.ID)
	for _, r := range gotAfter.Requests {
		if r.Title == "STALE BOGUS TITLE" {
			t.Fatal("mismatched-Gen .delta served stale summary")
		}
	}
	if !reflect.DeepEqual(gotAfter, want) {
		t.Fatalf("mismatched-Gen .delta altered board view")
	}
}
