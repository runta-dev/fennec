package main

import (
	"reflect"
	"testing"
)

func TestSwiftCallsMapToGoNames(t *testing.T) {
	source := `
final class Auth {
    private let core: FennecmobileAuth
    let sessions: FennecmobileSessions? = nil
    func watch() {
        let snapshot = core.wait(forChange: 30_000) // core.ignored(inComment: 1)
        _ = try? goCall { sessions?.workerComputers(probe, error: $0) }
        _ = core.snapshot()
        _ = "core.inString(x)"
        _ = FennecmobileNewSessions(core, nil)
    }
}
`
	var got []string
	for _, c := range swiftCalls(source) {
		got = append(got, c.swift+" -> "+c.goName)
	}
	want := []string{
		"FennecmobileNewSessions(…) -> NewSessions",
		"core.wait(forChange:) -> WaitForChange",
		"core.snapshot() -> Snapshot",
		"sessions.workerComputers() -> WorkerComputers",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestMissingNamesTheDeclaration(t *testing.T) {
	a := api{funcs: map[string]bool{"NewSessions": true}, methods: map[string]map[string]bool{"Auth": {"Snapshot": true}}}
	for _, tc := range []struct {
		call call
		want string
	}{
		{call{goName: "NewSessions"}, ""},
		{call{goName: "PairingAPI"}, "func PairingAPI"},
		{call{types: []string{"Auth"}, goName: "Snapshot"}, ""},
		{call{types: []string{"Auth"}, goName: "WaitForChange"}, "(*Auth).WaitForChange"},
	} {
		if got := a.missing(tc.call); got != tc.want {
			t.Fatalf("missing(%+v) = %q, want %q", tc.call, got, tc.want)
		}
	}
}
