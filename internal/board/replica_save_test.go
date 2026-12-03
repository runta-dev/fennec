package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// FEN-836: saveReplica reuses the encoding of events it already saved. The
// file must stay exactly what encoding the whole journal gives.
func TestSaveReplicaWritesWholeJournalEncoding(t *testing.T) {
	s := Store{Home: t.TempDir()}
	if err := os.MkdirAll(s.root(), 0700); err != nil {
		t.Fatal(err)
	}
	check := func(state ReplicaState) {
		t.Helper()
		got, err := os.ReadFile(s.replicaPath())
		if err != nil {
			t.Fatal(err)
		}
		want, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, append(want, '\n')) {
			t.Fatalf("replica.json\n got %s\nwant %s", got, want)
		}
		loaded, err := s.loadReplica()
		if err != nil || len(loaded.Events) != len(state.Events) || loaded.Clock != state.Clock {
			t.Fatalf("reload: %d events clock %d, %v", len(loaded.Events), loaded.Clock, err)
		}
	}
	add := func(state ReplicaState, n int) ReplicaState {
		for range n {
			state.Clock++
			state.Events = append(state.Events, Mutation{Version: Version{state.Clock, state.ID}, Object: "routing.json", Fields: map[string]json.RawMessage{"note": json.RawMessage(fmt.Sprintf(`"<%d> é"`, state.Clock))}})
		}
		state.Seen[state.ID] = state.Clock
		return state
	}

	state, err := s.replica()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.saveReplica(state); err != nil { // empty journal
		t.Fatal(err)
	}
	check(state)
	for _, n := range []int{1, 3, 0, 2} {
		if state, err = s.replica(); err != nil {
			t.Fatal(err)
		}
		state = add(state, n)
		if err = s.saveReplica(state); err != nil {
			t.Fatal(err)
		}
		check(state)
	}

	// Another process replaced the journal: the cached encoding must not be
	// reused for it.
	replicas.Delete(s.replicaPath())
	other := ReplicaState{ID: state.ID, Clock: 100, Seen: map[string]uint64{"peer": 100}}
	other.Events = []Mutation{{Version: Version{100, "peer"}, Object: "routing.json", Fields: map[string]json.RawMessage{"device": json.RawMessage(`"mac"`)}}}
	if err = writeCompactJSON(s.replicaPath(), other); err != nil {
		t.Fatal(err)
	}
	if state, err = s.replica(); err != nil {
		t.Fatal(err)
	}
	state = add(state, 2)
	if err = s.saveReplica(state); err != nil {
		t.Fatal(err)
	}
	check(state)
	if state, err = s.replica(); err != nil {
		t.Fatal(err)
	}
	state = add(state, 1)
	if err = s.saveReplica(state); err != nil {
		t.Fatal(err)
	}
	check(state)
}
