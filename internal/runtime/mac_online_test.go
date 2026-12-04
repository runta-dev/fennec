package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"fennec/internal/localssh"
	"strings"
	"testing"
)

func onlineFixture(address, state, agent string) LocalTerminal {
	return onlineFixtureForSession(address, "fresh-grade", state, agent, map[string]string{"fennec.mac_device": "aabbccdd"})
}

func onlineFixtureForSession(address, session, state, agent string, extra map[string]string) LocalTerminal {
	status, _ := json.Marshal(map[string]string{"state": state, "app": agent})
	labels := map[string]string{"fennec.session": session, "fennec.agent": agent}
	for k, v := range extra {
		labels[k] = v
	}
	return LocalTerminal{Address: address, State: "live", Status: status, Labels: labels}
}

func TestMacOnlineOutboxDefersDeduplicatesAndFences(t *testing.T) {
	terminals := []LocalTerminal{onlineFixture("t1", "idle", "codex"), onlineFixture("t2", "blocked", "claude"), onlineFixture("t3", "idle", "bash"), onlineFixture("t4", "working", "codex")}
	sent := map[string]int{}
	probes := 0
	r := &LocalRuntime{Home: t.TempDir(), Query: func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method == "terminal.list" {
			return json.Marshal(map[string]any{"terminals": terminals})
		}
		if method != "terminal.send" {
			t.Fatal(method)
		}
		p := params.(map[string]any)
		if p["force"] != false || (p["if"] != "idle" && p["if"] != "working") {
			t.Fatal("unsafe submission", p)
		}
		text := p["text"].(string)
		if !strings.Contains(text, "Mac is back online.") || !strings.Contains(text, "<fennec-event") {
			t.Fatal(text)
		}
		for _, char := range text {
			if char > 127 {
				t.Fatal("notification must be English ASCII")
			}
		}
		if probes == 0 {
			t.Fatal("sent before end-to-end probe")
		}
		sent[p["terminal"].(string)]++
		return json.RawMessage(`{"started":true}`), nil
	}}
	h := localssh.LinkHealth{Device: "aabbccdd", Generation: strings.Repeat("a", 32), Since: 100}
	deliver := func(h localssh.LinkHealth) {
		t.Helper()
		if _, e := r.deliverMacOnline(context.Background(), h, func() error { probes++; return nil }); e != nil {
			t.Fatal(e)
		}
	}
	deliver(h)
	deliver(h)
	if sent["t1"] != 1 || sent["t2"] != 0 || sent["t3"] != 0 || sent["t4"] != 1 {
		t.Fatal(sent)
	}
	// A replacement resident loads the same on-disk outbox.
	r = &LocalRuntime{Home: r.Home, Query: r.Query}
	terminals[1] = onlineFixture("t2", "idle", "claude")
	deliver(h)
	if sent["t2"] != 1 {
		t.Fatal("deferred message missing", sent)
	}
	newer := h
	newer.Generation = strings.Repeat("b", 32)
	newer.Since = 200
	deliver(newer)
	deliver(h)
	if sent["t1"] != 2 || sent["t2"] != 1 {
		t.Fatal("obsolete event replayed", sent)
	}
}

func TestMacOnlineReachesAgentsByTheirReportedName(t *testing.T) {
	// Claude Code reports app=claude-code while Fennec labels it claude.
	claude := onlineFixture("t1", "idle", "claude")
	claude.Status = json.RawMessage(`{"state":"idle","app":"claude-code"}`)
	sent := 0
	r := &LocalRuntime{Home: t.TempDir(), Query: func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method == "terminal.list" {
			return json.Marshal(map[string]any{"terminals": []LocalTerminal{claude}})
		}
		sent++
		return json.RawMessage(`{"started":true}`), nil
	}}
	h := localssh.LinkHealth{Device: "aabbccdd", Generation: strings.Repeat("a", 32), Since: 100}
	if _, err := r.deliverMacOnline(context.Background(), h, func() error { return nil }); err != nil || sent != 1 {
		t.Fatal(err, sent)
	}
}

func TestMacOnlineNeverRetriesUncertainInput(t *testing.T) {
	for _, known := range []bool{false, true} {
		t.Run(map[bool]string{false: "uncertain", true: "refused"}[known], func(t *testing.T) {
			calls := 0
			r := &LocalRuntime{Home: t.TempDir(), Query: func(_ context.Context, method string, _ any) (json.RawMessage, error) {
				if method == "terminal.list" {
					return json.Marshal(map[string]any{"terminals": []LocalTerminal{onlineFixture("t1", "idle", "codex")}})
				}
				calls++
				if known {
					return decodeHerdrReply([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"data":{"kind":"status_mismatch"}}}`))
				}
				return nil, errors.New("receipt lost")
			}}
			h := localssh.LinkHealth{Device: "aabbccdd", Generation: strings.Repeat("a", 32), Since: 100}
			for range 2 {
				if _, e := r.deliverMacOnline(context.Background(), h, func() error { return nil }); e != nil {
					t.Fatal(e)
				}
			}
			expected := 1
			if known {
				expected = 2
			}
			if calls != expected {
				t.Fatal(calls)
			}
		})
	}
}

func TestMacOnlineDoesNotSendAfterProbeFailure(t *testing.T) {
	r := &LocalRuntime{Home: t.TempDir(), Query: func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method != "terminal.list" {
			t.Fatal("sent offline")
		}
		return json.Marshal(map[string]any{"terminals": []LocalTerminal{onlineFixture("t1", "idle", "codex")}})
	}}
	_, err := r.deliverMacOnline(context.Background(), localssh.LinkHealth{Device: "aabbccdd", Generation: strings.Repeat("a", 32), Since: 100}, func() error { return errors.New("Mac offline") })
	if err == nil {
		t.Fatal("failed probe accepted")
	}
}

func TestMacOnlineTargetsOnlyMacDependentSessions(t *testing.T) {
	home := t.TempDir()
	const device = "aabbccdd"
	const otherDevice = "11223344"

	relayFailedSession := strings.Repeat("1", 32)
	if err := localssh.MarkMacOnlineInterest(home, device, relayFailedSession); err != nil {
		t.Fatal(err)
	}

	boardWaitSession := strings.Repeat("2", 32)
	store := board.Store{Home: home, Role: "cloud", RunID: func() string { return boardWaitSession }}
	project, err := store.CreateProject(board.Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	req, err := store.CreateRequest(project.ID, "Jordan Lee", "Need Mac", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Reconcile(project.ID, req.Number, boardWaitSession, "live"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetMacWait(boardWaitSession, device, "Jordans-MacBook-Pro", true); err != nil {
		t.Fatal(err)
	}

	otherDeviceSession := strings.Repeat("3", 32)
	if err := localssh.MarkMacOnlineInterest(home, otherDevice, otherDeviceSession); err != nil {
		t.Fatal(err)
	}

	labeledSession := strings.Repeat("4", 32)
	cloudOnlySession := strings.Repeat("5", 32)
	jarvisSession := strings.Repeat("6", 32)

	terminals := []LocalTerminal{
		onlineFixtureForSession("t1", relayFailedSession, "idle", "codex", nil),
		onlineFixtureForSession("t2", boardWaitSession, "working", "claude", nil),
		onlineFixtureForSession("t3", labeledSession, "idle", "codex", map[string]string{"fennec.mac_device": device}),
		onlineFixtureForSession("t4", otherDeviceSession, "idle", "codex", nil),
		onlineFixtureForSession("t5", cloudOnlySession, "idle", "claude", nil),
		onlineFixtureForSession("t6", jarvisSession, "working", "codex", nil),
	}

	sent := map[string]int{}
	r := &LocalRuntime{Home: home, Query: func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method == "terminal.list" {
			return json.Marshal(map[string]any{"terminals": terminals})
		}
		p := params.(map[string]any)
		sent[p["terminal"].(string)]++
		return json.RawMessage(`{"started":true}`), nil
	}}
	h := localssh.LinkHealth{Device: device, Generation: strings.Repeat("a", 32), Since: 100}
	for range 5 {
		if _, err := r.deliverMacOnline(context.Background(), h, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if sent["t1"] != 1 || sent["t2"] != 1 || sent["t3"] != 1 {
		t.Fatalf("expected all Mac-dependent sessions notified once, got %v", sent)
	}
	if sent["t4"] != 0 || sent["t5"] != 0 || sent["t6"] != 0 {
		t.Fatalf("unrelated or other-Mac sessions must not be notified, got %v", sent)
	}
}

func TestMacOnlineSkipsProbeWhenNoSessionDependsOnMac(t *testing.T) {
	home := t.TempDir()
	terminals := []LocalTerminal{
		onlineFixtureForSession("t1", strings.Repeat("a", 32), "idle", "claude", nil),
		onlineFixtureForSession("t2", strings.Repeat("b", 32), "working", "codex", nil),
	}
	probes := 0
	r := &LocalRuntime{Home: home, Query: func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method != "terminal.list" {
			t.Fatalf("unexpected query %s for cloud-only sessions", method)
		}
		return json.Marshal(map[string]any{"terminals": terminals})
	}}
	h := localssh.LinkHealth{Device: "aabbccdd", Generation: strings.Repeat("a", 32), Since: 100}
	raw, err := r.deliverMacOnline(context.Background(), h, func() error { probes++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if probes != 0 || string(raw) != "{}" {
		t.Fatalf("probes=%d result=%s, want 0 and {}", probes, raw)
	}
}

func TestMacOnlineClearsOneShotRelayInterestAfterDelivery(t *testing.T) {
	home := t.TempDir()
	const device = "aabbccdd"
	session := strings.Repeat("9", 32)
	if err := localssh.MarkMacOnlineInterest(home, device, session); err != nil {
		t.Fatal(err)
	}
	terminals := []LocalTerminal{onlineFixtureForSession("t1", session, "idle", "codex", nil)}
	sent := 0
	r := &LocalRuntime{Home: home, Query: func(_ context.Context, method string, _ any) (json.RawMessage, error) {
		if method == "terminal.list" {
			return json.Marshal(map[string]any{"terminals": terminals})
		}
		sent++
		return json.RawMessage(`{"started":true}`), nil
	}}
	gen1 := localssh.LinkHealth{Device: device, Generation: strings.Repeat("a", 32), Since: 100}
	if _, err := r.deliverMacOnline(context.Background(), gen1, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if sent != 1 || localssh.HasMacOnlineInterest(home, device, session) {
		t.Fatalf("sent=%d interest=%v", sent, localssh.HasMacOnlineInterest(home, device, session))
	}
	// A later recovery without another failed Mac attempt must not wake the session again.
	gen2 := localssh.LinkHealth{Device: device, Generation: strings.Repeat("b", 32), Since: 200}
	if _, err := r.deliverMacOnline(context.Background(), gen2, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if sent != 1 {
		t.Fatalf("session woken again without renewed Mac dependency: sent=%d", sent)
	}
	// If the session retries Mac and fails again, the next recovery notifies it.
	if err := localssh.MarkMacOnlineInterest(home, device, session); err != nil {
		t.Fatal(err)
	}
	gen3 := localssh.LinkHealth{Device: device, Generation: strings.Repeat("c", 32), Since: 300}
	if _, err := r.deliverMacOnline(context.Background(), gen3, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if sent != 2 {
		t.Fatalf("re-armed session missed recovery: sent=%d", sent)
	}
}
