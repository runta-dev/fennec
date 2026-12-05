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
	for _, m := range []interface{ Clear() }{&replicas, &summaries, &requestLists, &counts, &attachmentsPresent, &graphs, &fullRequests, &seededDirs, &projectFiles, &threadDocs, &mirrored, &mentionLists, &digests, &noMissingAttachments} {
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
