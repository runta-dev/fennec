package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/board"
	"fennec/internal/localssh"
	"fennec/internal/proptest"
)

// macOnlineSends delivers one mac-online event for device to a runtime whose
// only terminal is terminal and returns the terminals the event was sent to.
func macOnlineSends(t *testing.T, home, device string, terminal LocalTerminal) []string {
	t.Helper()
	var sent []string
	runtime := &LocalRuntime{Home: home, Query: func(_ context.Context, method string, params any) (json.RawMessage, error) {
		switch method {
		case "terminal.list":
			return json.Marshal(map[string]any{"terminals": []LocalTerminal{terminal}})
		case "terminal.send":
			sent = append(sent, params.(map[string]any)["terminal"].(string))
			return json.RawMessage(`{}`), nil
		}
		return nil, fmt.Errorf("unexpected %s", method)
	}}
	health := localssh.LinkHealth{Device: device, Generation: "1", Since: 1}
	if _, err := runtime.deliverMacOnline(context.Background(), health, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	return sent
}

// A mac-online event wakes a live agent session only when that session depends
// on the recovering Mac: a relay failure or wait marker, a board request waiting
// on the device, or an explicit Mac label.
func TestPropertyMacOnlineWakesOnlyMacDependentSessions(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		n := r.Uint32() &^ 1
		device, other := fmt.Sprintf("%08x", n), fmt.Sprintf("%08x", n|1)
		session := fmt.Sprintf("%016x%016x", r.Uint64(), r.Uint64())
		if r.Intn(2) == 0 {
			session = proptest.Pick(r, "brave", "quiet", "amber") + "-" + proptest.Pick(r, "otter", "falcon", "maple")
		}
		agent := proptest.Pick(r, "codex", "claude", "pi", "kimi")
		labels := map[string]string{"fennec.session": session, "fennec.agent": agent}
		depends := false
		switch r.Intn(5) {
		case 1:
			target := proptest.Pick(r, device, other)
			labels["fennec.mac_device"] = target
			depends = target == device
		case 2:
			value := proptest.Pick(r, device, other, "1", "true", "false", "0")
			labels["fennec.mac_wait"] = value
			depends = value == device || value == "1" || value == "true"
		case 3:
			markerDevice := proptest.Pick(r, device, other)
			if r.Intn(2) == 0 {
				if err := localssh.MarkMacOnlineInterest(home, markerDevice, session); err != nil {
					t.Fatal(err)
				}
			} else {
				dir := filepath.Join(home, ".local/fennec/relay-"+markerDevice)
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "waiting-"+session), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			depends = markerDevice == device
		case 4:
			waitOn := proptest.Pick(r, device, other)
			store := board.Store{Home: home, Role: "cloud", RunID: func() string { return session }}
			project, err := store.CreateProject(board.Project{Name: "Fennec"})
			if err != nil {
				t.Fatal(err)
			}
			request, err := store.CreateRequest(project.ID, "Jordan Lee", "Need Mac", "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Reconcile(project.ID, request.Number, session, "live"); err != nil {
				t.Fatal(err)
			}
			if _, err := store.SetMacWait(session, waitOn, "Mac", true); err != nil {
				t.Fatal(err)
			}
			depends = waitOn == device
		}
		terminal := LocalTerminal{Address: "t1", State: "live", Status: json.RawMessage(`{"state":"idle","app":"` + agent + `"}`), Labels: labels}
		if sent := macOnlineSends(t, home, device, terminal); (len(sent) == 1) != depends {
			t.Fatalf("device %s labels %v: mac-online sent to %v, want dependent=%v", device, labels, sent, depends)
		}
	})
}
