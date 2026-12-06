package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// newProcess forgets everything this process cached about boards, as a new
// `fennec-terminal thread …` process starts without it.
func newProcess(t *testing.T) {
	t.Helper()
	for _, m := range []interface{ Clear() }{&replicas, &recovered, &summaries, &requestLists, &requestIndexes, &counts, &attachmentsPresent, &graphs, &fullRequests, &seededDirs, &projectFiles, &threadDocs, &mirrored, &mentionLists, &digests, &noMissingAttachments} {
		m.Clear()
	}
	mirrorMu.Lock()
	pendingMirrors = map[string]pendingMirror{}
	mirrorMu.Unlock()
	// As a one-shot command's process, which leaves its digest for the next.
	digestWrites.Store(true)
	t.Cleanup(func() { digestWrites.Store(false) })
}

func trickyEvents(id string) []Mutation {
	field := func(raw string) map[string]json.RawMessage {
		return map[string]json.RawMessage{"body": json.RawMessage(raw)}
	}
	// As stored: encoding them escapes <, > and & in the raw values.
	data, _ := json.Marshal([]Mutation{
		{Version: Version{1, id}, Object: "projects/fennec/project.json", Fields: map[string]json.RawMessage{"name": json.RawMessage(`"Fennec"`)}},
		{Version: Version{2, id}, Object: "projects/fennec/requests/1.json", Fields: field(`"quote \" brace } bracket ] \\\" still a string { [ \\\\"`)},
		// Raw JSON in a field, with an "object" key of its own deeper down.
		{Version: Version{3, id}, Object: "projects/fennec/requests/2.json", Fields: field(`{"object":"projects/fennec/requests/1.json","rows":[{"a":"}"},[["]"]]]}`)},
		{Version: Version{4, id}, Object: "projects/fennec/requests/1.json", Fields: field(`"<tag> & é ü ß \u2028"`)},
		{Version: Version{5, id}, Object: "routing.json", Fields: field(`null`)},
	})
	var events []Mutation
	if err := json.Unmarshal(data, &events); err != nil {
		panic(err)
	}
	return events
}

func TestJournalLayoutPutsHeaderFirst(t *testing.T) {
	id := strings.Repeat("a", 32)
	state := ReplicaState{ID: id, Clock: 5, Seen: map[string]uint64{id: 5, strings.Repeat("b", 32): 3}, Events: trickyEvents(id)}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf(`{"id":"%s","clock":5,"seen":{"%s":5,"%s":3},"count":5,"events":[`, id, id, strings.Repeat("b", 32)); !bytes.HasPrefix(data, []byte(want)) {
		t.Fatalf("layout\n got %.200s\nwant %s", data, want)
	}
	var back ReplicaState
	if err := json.Unmarshal(data, &back); err != nil || !reflect.DeepEqual(back, state) {
		t.Fatalf("round trip: %v\n got %+v\nwant %+v", err, back, state)
	}
	h, ok := readJournalHead(bytes.NewReader(data))
	if !ok || h.ID != id || h.Clock != 5 || h.Events != 5 || !reflect.DeepEqual(h.Seen, state.Seen) {
		t.Fatalf("head %+v, %v", h, ok)
	}
	h, events, ok := splitJournal(append(data, '\n'))
	if !ok || h.Events != 5 {
		t.Fatal("split", ok, h)
	}
	var joined []byte
	for _, e := range state.Events {
		joined, _ = appendEvent(joined, e)
	}
	if !bytes.Equal(events, joined) {
		t.Fatalf("events\n got %s\nwant %s", events, joined)
	}
	for _, empty := range []ReplicaState{{ID: id, Seen: map[string]uint64{}}, {ID: id, Seen: map[string]uint64{}, Events: []Mutation{}}} {
		data, _ := json.Marshal(empty)
		h, events, ok := splitJournal(data)
		if !ok || h.Events != 0 || (events == nil) != (empty.Events == nil) || len(events) != 0 {
			t.Fatalf("empty journal %s: %v %v %q", data, ok, h, events)
		}
	}
}

func TestScanEventsIndexesByObjectWithoutDecoding(t *testing.T) {
	id := strings.Repeat("c", 32)
	list := trickyEvents(id)
	var events []byte
	for _, e := range list {
		events, _ = appendEvent(events, e)
	}
	index, count, last, ok := scanEvents(events)
	if !ok || count != len(list) {
		t.Fatalf("scan: ok %v count %d", ok, count)
	}
	var lastEvent Mutation
	if err := json.Unmarshal(events[last.start:last.end], &lastEvent); err != nil || !reflect.DeepEqual(lastEvent, list[len(list)-1]) {
		t.Fatalf("last span: %v %+v", err, lastEvent)
	}
	want := map[string][]Mutation{}
	for _, e := range list {
		want[e.Object] = append(want[e.Object], e)
	}
	if len(index) != len(want) {
		t.Fatalf("index has %d objects, want %d", len(index), len(want))
	}
	for object, events1 := range want {
		spans, ok := index[object]
		if !ok || len(*spans) != len(events1) {
			t.Fatalf("%s: spans %v", object, spans)
		}
		for i, span := range *spans {
			var got Mutation
			if err := json.Unmarshal(events[span.start:span.end], &got); err != nil || !reflect.DeepEqual(got, events1[i]) {
				t.Fatalf("%s #%d: %v %+v", object, i, err, got)
			}
		}
	}
}

func TestScanEventsRejectsOtherShapes(t *testing.T) {
	for _, events := range []string{
		`{"clock":1,"origin":"x","fields":{}}`,                                  // no object
		`{"clock":1,"origin":"x","object":"a","fields":{}},`,                    // trailing comma
		`{"clock":1,"origin":"x","object":"a","fields":{"b":"never ends}}`,      // open string
		`{"clock":1,"origin":"x","object":"a\"b","fields":{}}`,                  // escaped object
		`{"clock":1,"origin":"x","object":"a","fields":{}} {"clock":2}`,         // no comma
		`{"clock":1,"origin":"x","object":"a","fields":{"b":[1,2}`,              // unbalanced
		`[{"clock":1,"origin":"x","object":"a","fields":{}}]`,                   // brackets kept
		`{"clock":1,"origin":"x","object":"","fields":{}}`,                      // empty object
		`{"clock":1,"origin":"x","object":"a","fields":{}},,{"object":"b"}`,     // empty element
		`{"clock":1,"origin":"x","object":"a","fields":{"c":"\\"}},{"x":"\"}"}`, // escapes, no object
	} {
		if _, _, _, ok := scanEvents([]byte(events)); ok {
			t.Errorf("accepted %s", events)
		}
	}
}

func TestJournalBeforeHeaderFirstLayoutIsStillRead(t *testing.T) {
	id := strings.Repeat("d", 32)
	state := ReplicaState{ID: id, Clock: 5, Seen: map[string]uint64{id: 5}, Events: trickyEvents(id)}
	events, _ := json.Marshal(state.Events)
	seen, _ := json.Marshal(state.Seen)
	old := fmt.Appendf(nil, `{"id":"%s","clock":5,"events":%s,"seen":%s}`+"\n", id, events, seen)
	if _, ok := readJournalHead(bytes.NewReader(old)); ok {
		t.Fatal("read an old journal's head as the new layout's")
	}
	if _, _, ok := splitJournal(old); ok {
		t.Fatal("split an old journal")
	}
	if got := journalEvents(old, state); !bytes.Equal(got, events[1:len(events)-1]) {
		t.Fatalf("old layout's events\n got %s\nwant %s", got, events[1:len(events)-1])
	}
	data, _ := json.Marshal(state)
	if got := journalEvents(append(data, '\n'), state); !bytes.Equal(got, events[1:len(events)-1]) {
		t.Fatalf("new layout's events\n got %s", got)
	}
}

// journalBoard is a board with a few threads, their runs and progress, a
// link and a mention, written through the store.
func journalBoard(t *testing.T) (Store, Project, *time.Time) {
	t.Helper()
	now := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	s := Store{Home: t.TempDir(), Role: "cloud", RunID: RunIDs("calm-fox", "green-leaf", "blue-sky"), Now: func() time.Time { now = now.Add(time.Second); return now }}
	p, err := s.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	for i, body := range []string{"First", "Follows FEN-1 up", "Unrelated"} {
		r, err := s.CreateRequest(p.ID, "you", fmt.Sprintf("Thread %d", i+1), body)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Reconcile(p.ID, r.Number, r.Session, "live"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Progress(p.ID, r.Number, r.Session, r.Agent, "Working on it"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SetLink(p.ID, 3, 1, LinkRelated, "you", "", ""); err != nil {
		t.Fatal(err)
	}
	return s, p, &now
}

func copyBoard(t *testing.T, from Store) Store {
	t.Helper()
	to := from
	to.Home = t.TempDir()
	if out, err := exec.Command("cp", "-a", filepath.Join(from.Home, ".fen"), to.Home).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v %s", err, out)
	}
	return to
}

// A write in a new process reads only the journal's header, scans its bytes
// for the object's events and appends to them: it must leave exactly what
// the same write leaves in a process that has the whole journal decoded.
func TestFreshProcessWriteMatchesWarmWrite(t *testing.T) {
	warm, p, now := journalBoard(t)
	fresh := copyBoard(t, warm)
	later := now.Add(time.Hour)
	for _, s := range []*Store{&warm, &fresh} {
		*s = Store{Home: s.Home, Role: "cloud", Now: func() time.Time { return later }}
	}
	write := func(s Store) {
		t.Helper()
		if _, err := s.Touch(p.ID, 2, "green-leaf"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SetLink(p.ID, 2, 3, LinkDuplicate, "you", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	newProcess(t)
	if _, err := warm.loadReplica(); err != nil {
		t.Fatal(err)
	}
	write(warm)
	newProcess(t)
	write(fresh)
	if v, ok := replicas.Load(fresh.replicaPath()); !ok || v.(cachedReplica).state != nil || v.(cachedReplica).index == nil {
		t.Fatal("the new process decoded the whole journal")
	}
	for _, name := range []string{"replica.json", "replica-applied.json", "projects/" + p.ID + "/requests/2.json", "projects/" + p.ID + "/requests/3.json"} {
		a, errA := os.ReadFile(filepath.Join(warm.root(), name))
		b, errB := os.ReadFile(filepath.Join(fresh.root(), name))
		if errA != nil || errB != nil || !bytes.Equal(a, b) {
			t.Fatalf("%s differs (%v, %v)\nwarm  %.300s\nfresh %.300s", name, errA, errB, a, b)
		}
	}
	var state ReplicaState
	data, _ := os.ReadFile(fresh.replicaPath())
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	var applied int
	if err := readJSON(filepath.Join(fresh.root(), "replica-applied.json"), &applied); err != nil || applied != len(state.Events) {
		t.Fatalf("applied %d of %d events, %v", applied, len(state.Events), err)
	}
}

func TestFreshProcessWriteRewritesAnOldLayoutJournal(t *testing.T) {
	s, p, now := journalBoard(t)
	state, err := s.loadReplica()
	if err != nil {
		t.Fatal(err)
	}
	events, _ := json.Marshal(state.Events)
	seen, _ := json.Marshal(state.Seen)
	if err := writeFile(s.replicaPath(), fmt.Appendf(nil, `{"id":"%s","clock":%d,"events":%s,"seen":%s}`, state.ID, state.Clock, events, seen)); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	later := now.Add(time.Hour)
	s.Now = func() time.Time { return later }
	if _, err := s.Touch(p.ID, 1, "calm-fox"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(s.replicaPath())
	h, _, ok := splitJournal(data)
	if !ok || h.Events != len(state.Events)+1 || h.Clock != state.Clock+1 {
		t.Fatalf("not rewritten in the header-first layout: %v %+v", ok, h)
	}
	var after ReplicaState
	if err := json.Unmarshal(data, &after); err != nil || !reflect.DeepEqual(after.Events[:len(state.Events)], state.Events) {
		t.Fatalf("earlier events changed: %v", err)
	}
	if r, err := s.Request(p.ID, 1); err != nil || !r.Updated.Equal(later) {
		t.Fatalf("touch not applied: %v %v", r.Updated, err)
	}
}

func TestJournalAppendOnlyAndCompaction(t *testing.T) {
	origMin, origMaxEvents := journalLogMinBaseBytes, journalLogMaxEvents
	journalLogMinBaseBytes = 1
	journalLogMaxEvents = 3
	t.Cleanup(func() {
		journalLogMinBaseBytes = origMin
		journalLogMaxEvents = origMaxEvents
	})

	s, p, now := journalBoard(t)
	// Compact once so we start from a clean base replica.json.
	state0, err := s.loadReplica()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveReplica(state0); err != nil {
		t.Fatal(err)
	}
	baseIno := inode(t, s.replicaPath())
	baseCount := len(state0.Events)

	// Two fresh-process writes should append to replica.log without rewriting
	// replica.json, and should create/use cache/replica.index.
	for i := 1; i <= 2; i++ {
		newProcess(t)
		ts := now.Add(time.Duration(i) * time.Minute)
		s.Now = func() time.Time { return ts }
		if _, err := s.Touch(p.ID, 1, "calm-fox"); err != nil {
			t.Fatal(err)
		}
		if inode(t, s.replicaPath()) != baseIno {
			t.Fatalf("write %d rewrote replica.json instead of appending to replica.log", i)
		}
		if _, err := os.Stat(s.replicaLogPath()); err != nil {
			t.Fatalf("write %d left no replica.log: %v", i, err)
		}
		if _, err := os.Stat(s.replicaIndexPath()); err != nil {
			t.Fatalf("write %d left no replica.index: %v", i, err)
		}
	}
	newProcess(t)
	loaded, err := s.loadReplica()
	if err != nil || len(loaded.Events) != baseCount+2 {
		t.Fatalf("loadReplica after 2 appends: %d events (want %d), err=%v", len(loaded.Events), baseCount+2, err)
	}

	// Two more writes exceed journalLogMaxEvents (3) and must compact back into
	// replica.json and remove replica.log.
	for i := 3; i <= 4; i++ {
		newProcess(t)
		ts := now.Add(time.Duration(i) * time.Minute)
		s.Now = func() time.Time { return ts }
		if _, err := s.Touch(p.ID, 1, "calm-fox"); err != nil {
			t.Fatal(err)
		}
	}
	if inode(t, s.replicaPath()) == baseIno {
		t.Fatal("replica.json was not compacted after exceeding journalLogMaxEvents")
	}
	if _, err := os.Stat(s.replicaLogPath()); !os.IsNotExist(err) {
		t.Fatalf("replica.log still exists after compaction: %v", err)
	}
	raw, err := os.ReadFile(s.replicaPath())
	if err != nil {
		t.Fatal(err)
	}
	var compacted ReplicaState
	if err := json.Unmarshal(raw, &compacted); err != nil || len(compacted.Events) != baseCount+4 {
		t.Fatalf("compacted replica.json: %d events (want %d), err=%v", len(compacted.Events), baseCount+4, err)
	}
}

func TestJournalCrashRecoveryAndPartialTail(t *testing.T) {
	origMin := journalLogMinBaseBytes
	journalLogMinBaseBytes = 1
	t.Cleanup(func() { journalLogMinBaseBytes = origMin })

	s, p, now := journalBoard(t)
	state0, _ := s.loadReplica()
	if err := s.saveReplica(state0); err != nil {
		t.Fatal(err)
	}
	req1Before, _ := os.ReadFile(s.requestPath(p.ID, 1))
	appliedBefore, _ := os.ReadFile(filepath.Join(s.root(), "replica-applied.json"))

	// Confirmed write appended to replica.log.
	r1, err := s.Request(p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	later := now.Add(time.Hour)
	s.Now = func() time.Time { return later }
	if _, err := s.Progress(p.ID, 1, r1.Session, r1.Agent, "Confirmed progress"); err != nil {
		t.Fatal(err)
	}

	// Simulate crash after replica.log fsync but before request/replica-applied
	// were written, PLUS an unconfirmed partial trailing write in replica.log.
	if err := os.WriteFile(s.requestPath(p.ID, 1), req1Before, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.root(), "replica-applied.json"), appliedBefore, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(s.replicaLogPath(), os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte("JREC\x00\x00\x01\x00\xde\xad\xbe\xef{\"partial\":true"))
	f.Close()

	// Fresh process recovers the confirmed write and ignores the partial tail.
	newProcess(t)
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	r, err := s.Request(p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range r.Messages {
		if m.Body == "Confirmed progress" {
			found = true
		}
	}
	if !found {
		t.Fatalf("confirmed write lost after crash recovery: %+v", r.Messages)
	}

	// A subsequent write truncates the partial tail and appends cleanly.
	newProcess(t)
	if _, err := s.Progress(p.ID, 1, r1.Session, r1.Agent, "After recovery"); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	r, err = s.Request(p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	foundAfter := false
	for _, m := range r.Messages {
		if m.Body == "After recovery" {
			foundAfter = true
		}
	}
	if !foundAfter {
		t.Fatalf("post-recovery write missing: %+v", r.Messages)
	}
}

func TestJournalMixedVersionCompatibility(t *testing.T) {
	origMin := journalLogMinBaseBytes
	journalLogMinBaseBytes = 1
	t.Cleanup(func() { journalLogMinBaseBytes = origMin })

	s, p, now := journalBoard(t)
	state0, _ := s.loadReplica()
	if err := s.saveReplica(state0); err != nil {
		t.Fatal(err)
	}
	baseCount := len(state0.Events)

	// New build appends two confirmed writes to replica.log (replica.json stays at base).
	r1, err := s.Request(p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := s.Request(p.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	if _, err := s.Progress(p.ID, 1, r1.Session, r1.Agent, "New build confirmed 1"); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	if _, err := s.Progress(p.ID, 2, r2.Session, r2.Agent, "New build confirmed 2"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.replicaLogPath()); err != nil {
		t.Fatalf("expected replica.log after new-build appends: %v", err)
	}

	// Old build reads replica.json (still valid JSON without error), writes a new
	// event colliding on the exact same Lamport clock, and overwrites replica.json
	// in the pre-header-first layout plus replica-applied.json.
	raw, err := os.ReadFile(s.replicaPath())
	if err != nil {
		t.Fatal(err)
	}
	var oldRead ReplicaState
	if err := json.Unmarshal(raw, &oldRead); err != nil || oldRead.ID != state0.ID || len(oldRead.Events) != baseCount {
		t.Fatalf("old build could not read base replica.json: %v (events=%d)", err, len(oldRead.Events))
	}
	oldRead.Clock++
	oldRead.Seen[oldRead.ID] = oldRead.Clock
	oldRead.Events = append(oldRead.Events, Mutation{
		Version: Version{oldRead.Clock, oldRead.ID},
		Object:  "projects/" + p.ID + "/requests/3.json",
		Fields:  map[string]json.RawMessage{"title": json.RawMessage(`"Written by old build"`)},
	})
	events, _ := json.Marshal(oldRead.Events)
	seen, _ := json.Marshal(oldRead.Seen)
	oldLayout := fmt.Appendf(nil, `{"id":"%s","clock":%d,"events":%s,"seen":%s}`, oldRead.ID, oldRead.Clock, events, seen)
	if err := writeFile(s.replicaPath(), oldLayout); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(s.root(), "replica-applied.json"), len(oldRead.Events)); err != nil {
		t.Fatal(err)
	}

	// New build reads/recovers: must merge replica.log's missing events with
	// the old build's event (re-stamping colliding clocks), compact into
	// replica.json, remove replica.log, and preserve BOTH sides' writes.
	newProcess(t)
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.replicaLogPath()); !os.IsNotExist(err) {
		t.Fatalf("replica.log not cleaned up after merge+compaction: %v", err)
	}
	got1, err := s.Request(p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	got2, err := s.Request(p.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	got3, err := s.Request(p.ID, 3)
	if err != nil {
		t.Fatal(err)
	}
	hasBody := func(r Request, body string) bool {
		for _, m := range r.Messages {
			if m.Body == body {
				return true
			}
		}
		return false
	}
	if !hasBody(got1, "New build confirmed 1") {
		t.Fatalf("lost new-build write 1 after old-build overwrite: %+v", got1.Messages)
	}
	if !hasBody(got2, "New build confirmed 2") {
		t.Fatalf("lost new-build write 2 after old-build overwrite: %+v", got2.Messages)
	}
	if got3.Title != "Written by old build" {
		t.Fatalf("lost old-build write: %q", got3.Title)
	}
	// Verify compacted replica.json has all events with no duplicates and matches replica-applied.json.
	newProcess(t)
	compacted, err := s.loadReplica()
	if err != nil {
		t.Fatal(err)
	}
	var applied int
	if err := readJSON(filepath.Join(s.root(), "replica-applied.json"), &applied); err != nil || applied != len(compacted.Events) {
		t.Fatalf("applied=%d, compacted events=%d, err=%v", applied, len(compacted.Events), err)
	}
	// Also verify idempotency: a stale replica.log whose events are all already
	// in replica.json (e.g. crash right after compaction rename before unlink)
	// must not duplicate events and is removed on recovery.
	lastEv := compacted.Events[len(compacted.Events)-1]
	staleBase := journalLogBase{ID: compacted.ID, Count: len(compacted.Events) - 1, Clock: compacted.Clock - 1, Size: 1}
	frame, err := encodeJournalLogRecord(journalLogRecord{
		Clock:  lastEv.Clock,
		Seen:   map[string]uint64{lastEv.Origin: lastEv.Clock},
		Events: []Mutation{lastEv},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := appendJournalLog(s.replicaLogPath(), staleBase, false, 0, 0, frame); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.replicaLogPath()); !os.IsNotExist(err) {
		t.Fatalf("redundant replica.log not removed: %v", err)
	}
	afterIdempotent, err := s.loadReplica()
	if err != nil || len(afterIdempotent.Events) != len(compacted.Events) {
		t.Fatalf("idempotent recovery changed event count: got %d want %d (err=%v)", len(afterIdempotent.Events), len(compacted.Events), err)
	}
	s.Now = func() time.Time { return now.Add(2 * time.Hour) }
	if _, err := s.Touch(p.ID, 1, r1.Session); err != nil {
		t.Fatal(err)
	}
}

func TestJournalCacheInvalidationOnExternalLogAppend(t *testing.T) {
	origMin := journalLogMinBaseBytes
	journalLogMinBaseBytes = 1
	t.Cleanup(func() { journalLogMinBaseBytes = origMin })

	s, p, _ := journalBoard(t)
	state0, _ := s.loadReplica()
	if err := s.saveReplica(state0); err != nil {
		t.Fatal(err)
	}
	newProcess(t)
	// Warm the in-process cache.
	h0, err := s.replicaHeader()
	if err != nil {
		t.Fatal(err)
	}
	baseInfo, err := os.Stat(s.replicaPath())
	if err != nil {
		t.Fatal(err)
	}
	// Externally append a valid record to replica.log (simulating another process).
	nextClock := h0.Clock + 1
	ev := Mutation{
		Version: Version{nextClock, h0.ID},
		Object:  "projects/" + p.ID + "/requests/1.json",
		Fields:  map[string]json.RawMessage{"title": json.RawMessage(`"External log append"`)},
	}
	frame, err := encodeJournalLogRecord(journalLogRecord{
		Clock:  nextClock,
		Seen:   map[string]uint64{h0.ID: nextClock},
		Events: []Mutation{ev},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := appendJournalLog(s.replicaLogPath(), baseOf(h0, baseInfo.Size()), false, 0, 0, frame); err != nil {
		t.Fatal(err)
	}
	// Without clearing in-process caches, replicaHeader and Recover must see it.
	h1, err := s.replicaHeader()
	if err != nil || h1.Events != h0.Events+1 || h1.Clock != nextClock {
		t.Fatalf("stale replicaHeader after external log append: %+v (want events=%d clock=%d), err=%v", h1, h0.Events+1, nextClock, err)
	}
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	if r, err := s.Request(p.ID, 1); err != nil || r.Title != "External log append" {
		t.Fatalf("external log append not applied: %q %v", r.Title, err)
	}
}

func TestJournalMultiProcessConcurrentWrites(t *testing.T) {
	if home := os.Getenv("FENNEC_TEST_CONCURRENT_HOME"); home != "" {
		journalLogMinBaseBytes = 1
		journalLogMaxEvents = 5
		digestDeltaMaxRecs = 4
		digestWrites.Store(true)
		project := os.Getenv("FENNEC_TEST_CONCURRENT_PROJECT")
		worker := os.Getenv("FENNEC_TEST_CONCURRENT_WORKER")
		s := Store{Home: home, Role: "cloud"}
		r1, err := s.Request(project, 1)
		if err != nil {
			t.Fatalf("worker %s read request: %v", worker, err)
		}
		for i := range 5 {
			if _, err := s.Progress(project, 1, r1.Session, r1.Agent, fmt.Sprintf("w%s-step-%d", worker, i)); err != nil {
				t.Fatalf("worker %s step %d: %v", worker, i, err)
			}
		}
		return
	}

	origMin := journalLogMinBaseBytes
	journalLogMinBaseBytes = 1
	t.Cleanup(func() { journalLogMinBaseBytes = origMin })

	s, p, _ := journalBoard(t)
	state0, _ := s.loadReplica()
	if err := s.saveReplica(state0); err != nil {
		t.Fatal(err)
	}

	const workers = 6
	const steps = 5
	errs := make(chan error, workers)
	for w := range workers {
		go func(id int) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestJournalMultiProcessConcurrentWrites$")
			cmd.Env = append(os.Environ(),
				"FENNEC_TEST_CONCURRENT_HOME="+s.Home,
				"FENNEC_TEST_CONCURRENT_PROJECT="+p.ID,
				fmt.Sprintf("FENNEC_TEST_CONCURRENT_WORKER=%d", id),
			)
			out, err := cmd.CombinedOutput()
			if err != nil {
				errs <- fmt.Errorf("worker %d: %v\n%s", id, err, out)
				return
			}
			errs <- nil
		}(w)
	}
	for range workers {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}

	newProcess(t)
	r, err := s.Request(p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, m := range r.Messages {
		seen[m.Body] = true
	}
	for w := range workers {
		for i := range steps {
			want := fmt.Sprintf("w%d-step-%d", w, i)
			if !seen[want] {
				t.Errorf("missing concurrent write %q", want)
			}
		}
	}
	loaded, err := s.loadReplica()
	if err != nil {
		t.Fatal(err)
	}
	var applied int
	if err := readJSON(filepath.Join(s.root(), "replica-applied.json"), &applied); err != nil || applied != len(loaded.Events) {
		t.Fatalf("applied %d of %d events (%v)", applied, len(loaded.Events), err)
	}
}
