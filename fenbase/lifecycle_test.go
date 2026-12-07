package fenbase

import (
	"context"
	"encoding/json"
	"fennec/internal/agentservice"
	"fennec/internal/board"
	"fennec/internal/builddispatch"
	"fennec/internal/placement"
	"fennec/internal/tailnet"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupGroup5Fixture(t *testing.T) (*Server, *peer, *peer, Workspace) {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.AddUser("alice", "alice-secret-password", true); err != nil {
		t.Fatal(err)
	}
	if err := store.AddUser("bob", "bob-secret-password", false); err != nil {
		t.Fatal(err)
	}
	state := store.Snapshot()
	alice, _ := userByName(state, "alice")
	bob, _ := userByName(state, "bob")
	workspace, err := store.CreateWorkspace(alice, "ws")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(next *State) error {
		w := next.Workspaces[workspace.ID]
		w.Grants[bob.ID] = true
		next.Workspaces[workspace.ID] = w
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	server := NewServer(store, Config{
		InsecureLoopback: true,
		Lifecycle: LifecycleConfig{
			IdleUnloadSeconds:    60,
			ArchiveRetentionDays: 7,
		},
	})
	alicePeer := &peer{user: alice, epoch: alice.Epoch, workspace: workspace.ID, done: make(chan struct{}), attached: map[string]uint64{}}
	bobPeer := &peer{user: bob, epoch: bob.Epoch, workspace: workspace.ID, done: make(chan struct{}), attached: map[string]uint64{}}
	return server, alicePeer, bobPeer, workspace
}

func TestArchiveUnarchiveDeleteAndHistoryReadability(t *testing.T) {
	server, alice, _, workspace := setupGroup5Fixture(t)
	created, err := server.dispatch(alice, Message{Version: 1, ID: "1", Type: "session.create", Workspace: workspace.ID, Data: payload(map[string]string{"harness": "codex"})})
	if err != nil {
		t.Fatal(err)
	}
	session := created.(Session)
	if _, err := server.Store.AppendEvent(session, "turn.started", agentservice.TurnItem{Turn: "t1", State: "in_progress"}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Store.AppendEvent(session, "turn.completed", agentservice.TurnItem{Turn: "t1", State: "completed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "2", Type: "session.archive", Workspace: workspace.ID, Session: session.ID}); err != nil {
		t.Fatal(err)
	}
	archived := server.Store.Snapshot().Sessions[session.ID]
	if archived.State != "archived" || archived.ArchivedAt == nil {
		t.Fatalf("expected archived session, got %+v", archived)
	}
	events, err := server.Store.Events(archived, 0, 32)
	if err != nil || len(events) < 3 {
		t.Fatalf("archived history must remain readable: len=%d err=%v", len(events), err)
	}
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "3", Type: "session.input", Workspace: workspace.ID, Session: session.ID, Data: payload(map[string]string{"text": "hi", "operation_id": "op1"})}); err == nil {
		t.Fatal("expected archived session to reject input")
	}
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "4", Type: "session.unarchive", Workspace: workspace.ID, Session: session.ID}); err != nil {
		t.Fatal(err)
	}
	restored := server.Store.Snapshot().Sessions[session.ID]
	if restored.State != "stopped" || restored.ArchivedAt != nil {
		t.Fatalf("expected unarchived stopped session, got %+v", restored)
	}
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "5", Type: "session.delete", Workspace: workspace.ID, Session: session.ID}); err != nil {
		t.Fatal(err)
	}
	if _, exists := server.Store.Snapshot().Sessions[session.ID]; exists {
		t.Fatal("deleted session still present in store")
	}
}

func TestForkLineageAndParentRetentionIsolation(t *testing.T) {
	server, alice, _, workspace := setupGroup5Fixture(t)
	created, err := server.dispatch(alice, Message{Version: 1, ID: "1", Type: "session.create", Workspace: workspace.ID, Data: payload(map[string]string{"harness": "codex"})})
	if err != nil {
		t.Fatal(err)
	}
	parent := created.(Session)
	if err := os.MkdirAll(filepath.Join(server.Store.SessionPath(workspace.ID, parent.ID), "home"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(server.Store.SessionPath(workspace.ID, parent.ID), "home", "secret.json"), []byte("top-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Store.AppendEvent(parent, "turn.started", agentservice.TurnItem{Turn: "t1", State: "in_progress"}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Store.AppendEvent(parent, "request.pending", agentservice.PendingRequest{ID: "req1", Session: parent.ID, State: "pending", Deadline: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	forkedAny, err := server.dispatch(alice, Message{Version: 1, ID: "2", Type: "session.fork", Workspace: workspace.ID, Session: parent.ID, Data: payload(map[string]any{"at_sequence": 2})})
	if err != nil {
		t.Fatal(err)
	}
	child := forkedAny.(Session)
	if child.ParentID != parent.ID || child.ForkSequence != 2 {
		t.Fatalf("unexpected fork metadata: %+v", child)
	}
	if _, err := os.Stat(filepath.Join(server.Store.SessionPath(workspace.ID, child.ID), "home", "secret.json")); !os.IsNotExist(err) {
		t.Fatal("fork must never copy parent home secrets")
	}
	// Delete parent and confirm child trajectory survives intact with pending request expired.
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "3", Type: "session.delete", Workspace: workspace.ID, Session: parent.ID}); err != nil {
		t.Fatal(err)
	}
	childEvents, err := server.Store.Events(child, 0, 32)
	if err != nil || len(childEvents) != 3 {
		t.Fatalf("child fork history broken after parent deletion: len=%d err=%v", len(childEvents), err)
	}
	if childEvents[1].Kind != "request.expired" {
		t.Fatalf("pending request in fork must be expired, got %s", childEvents[1].Kind)
	}
	// Unsupported harness must reject fork explicitly.
	claudeCreated, err := server.dispatch(alice, Message{Version: 1, ID: "4", Type: "session.create", Workspace: workspace.ID, Data: payload(map[string]string{"harness": "claude"})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "5", Type: "session.fork", Workspace: workspace.ID, Session: claudeCreated.(Session).ID}); err == nil {
		t.Fatal("expected unsupported harness to reject fork")
	}
}

func TestIdleUnloadAndEvictionProtectPendingWork(t *testing.T) {
	server, alice, _, workspace := setupGroup5Fixture(t)
	created, err := server.dispatch(alice, Message{Version: 1, ID: "1", Type: "session.create", Workspace: workspace.ID, Data: payload(map[string]string{"harness": "codex"})})
	if err != nil {
		t.Fatal(err)
	}
	session := created.(Session)
	host := &Host{
		session:    session,
		server:     server,
		lastActive: time.Now().UTC().Add(-10 * time.Minute),
		approvals:  map[string]nativeApproval{"a1": {Request: agentservice.PendingRequest{ID: "a1", State: "pending"}}},
	}
	if server.hostCanEvict(host) {
		t.Fatal("host with pending approval must not be evictable")
	}
	host.approvals = nil
	host.trajectoryTurn = "t1"
	if server.hostCanEvict(host) {
		t.Fatal("host with active turn must not be evictable")
	}
	host.trajectoryTurn = ""
	if !server.hostCanEvict(host) {
		t.Fatal("idle host with no active turn, approvals or jobs should be evictable")
	}
}

func TestRetentionRespectsPinAndPurgesExpiredArchive(t *testing.T) {
	server, alice, _, workspace := setupGroup5Fixture(t)
	old := time.Now().UTC().Add(-30 * 24 * time.Hour)
	future := time.Now().UTC().Add(30 * 24 * time.Hour)

	s1 := (func() Session {
		v, _ := server.dispatch(alice, Message{Version: 1, ID: "1", Type: "session.create", Workspace: workspace.ID, Data: payload(map[string]string{"harness": "codex"})})
		return v.(Session)
	})()
	s2 := (func() Session {
		v, _ := server.dispatch(alice, Message{Version: 1, ID: "2", Type: "session.create", Workspace: workspace.ID, Data: payload(map[string]string{"harness": "codex"})})
		return v.(Session)
	})()
	if err := server.Store.Update(func(state *State) error {
		a := state.Sessions[s1.ID]
		a.State, a.ArchivedAt = "archived", &old
		state.Sessions[s1.ID] = a
		b := state.Sessions[s2.ID]
		b.State, b.ArchivedAt, b.RetainUntil = "archived", &old, &future
		state.Sessions[s2.ID] = b
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	purged, err := server.sweepRetention(workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(purged) != 1 || purged[0] != s1.ID {
		t.Fatalf("expected only unpinned expired session purged, got %v", purged)
	}
	if _, exists := server.Store.Snapshot().Sessions[s2.ID]; !exists {
		t.Fatal("pinned archived session should not have been purged")
	}
}

func TestWorkspaceBackupInspectAndRestore(t *testing.T) {
	server, alice, _, workspace := setupGroup5Fixture(t)
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "b0", Type: "board.initialize", Workspace: workspace.ID, Data: payload(map[string]string{"agent": "codex"})}); err != nil {
		t.Fatal(err)
	}
	created, err := server.dispatch(alice, Message{Version: 1, ID: "b1", Type: "session.create", Workspace: workspace.ID, Data: payload(map[string]string{"harness": "codex"})})
	if err != nil {
		t.Fatal(err)
	}
	session := created.(Session)
	if _, err := server.Store.AppendEvent(session, "turn.started", agentservice.TurnItem{Turn: "t1", State: "in_progress"}); err != nil {
		t.Fatal(err)
	}
	manifestAny, err := server.dispatch(alice, Message{Version: 1, ID: "b2", Type: "backup.create", Workspace: workspace.ID})
	if err != nil {
		t.Fatal(err)
	}
	manifest := manifestAny.(BackupManifest)
	if manifest.Sessions != 1 || manifest.Board == nil {
		t.Fatalf("unexpected backup manifest: %+v", manifest)
	}
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "b3", Type: "backup.inspect", Workspace: workspace.ID, Data: payload(map[string]string{"id": manifest.ID})}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "b4", Type: "session.delete", Workspace: workspace.ID, Session: session.ID}); err != nil {
		t.Fatal(err)
	}
	restoredAny, err := server.dispatch(alice, Message{Version: 1, ID: "b5", Type: "backup.restore", Workspace: workspace.ID, Data: payload(map[string]string{"id": manifest.ID})})
	if err != nil {
		t.Fatal(err)
	}
	restoredMap := restoredAny.(map[string]any)
	if restoredMap["sessions_restored"] != 1 {
		t.Fatalf("expected 1 restored session, got %+v", restoredMap)
	}
	events, err := server.Store.Events(server.Store.Snapshot().Sessions[session.ID], 0, 32)
	if err != nil || len(events) != 1 {
		t.Fatalf("expected restored trajectory event, got len=%d err=%v", len(events), err)
	}
}

func TestPushScopedPerUserAndCanonicalDedup(t *testing.T) {
	server, alice, bob, workspace := setupGroup5Fixture(t)
	origSend := board.PushSend
	defer func() { board.PushSend = origSend }()
	sent := 0
	board.PushSend = func(_ context.Context, _ string, _ board.Notification) error {
		sent++
		return nil
	}
	handle := strings.Repeat("a", 48)
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "p1", Type: "push.register", Workspace: workspace.ID, Data: payload(map[string]string{"device": "iphone-alice", "handle": handle, "name": "Alice iPhone"})}); err != nil {
		t.Fatal(err)
	}
	bobListAny, err := server.dispatch(bob, Message{Version: 1, ID: "p2", Type: "push.list", Workspace: workspace.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(bobListAny.([]board.PushDevice)) != 0 {
		t.Fatal("bob must not see alice's push devices")
	}
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "p3", Type: "push.notify", Workspace: workspace.ID, Data: payload(map[string]string{"title": "Done", "body": "Turn finished", "key": "turn:1"})}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "p4", Type: "push.notify", Workspace: workspace.ID, Data: payload(map[string]string{"title": "Done", "body": "Turn finished", "key": "turn:1"})}); err != nil {
		t.Fatal(err)
	}
	if sent != 1 {
		t.Fatalf("expected deduplicated push delivery count 1, got %d", sent)
	}
}

func TestComputerSurfaceLifecycleAndRemoteActionValidation(t *testing.T) {
	server, alice, _, workspace := setupGroup5Fixture(t)
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "c0", Type: "board.initialize", Workspace: workspace.ID, Data: payload(map[string]string{"agent": "codex"})}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "c1", Type: "computer.start", Workspace: workspace.ID, Data: payload(map[string]string{"url": "javascript:alert(1)", "title": "Bad"})}); err == nil {
		t.Fatal("expected javascript URL to be rejected")
	}
	startedAny, err := server.dispatch(alice, Message{Version: 1, ID: "c2", Type: "computer.start", Workspace: workspace.ID, Data: payload(map[string]string{"url": "https://example.com/login", "title": "Sign in"})})
	if err != nil {
		t.Fatal(err)
	}
	surface := startedAny.(map[string]any)["surface"].(ComputerSurface)
	if surface.State != "active" || surface.MessageID == 0 {
		t.Fatalf("expected active computer surface posted to board, got %+v", surface)
	}
	doneAny, err := server.dispatch(alice, Message{Version: 1, ID: "c3", Type: "computer.done", Workspace: workspace.ID, Data: payload(map[string]string{"id": surface.ID, "state": "done"})})
	if err != nil {
		t.Fatal(err)
	}
	if doneAny.(ComputerSurface).State != "done" {
		t.Fatalf("expected done computer surface, got %+v", doneAny)
	}
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "c4", Type: "computer.action", Workspace: workspace.ID, Data: payload(map[string]any{"action": "rm", "args": []string{"-rf", "/"}})}); err == nil {
		t.Fatal("expected non-allowlisted computer action to be rejected")
	}
}

func TestBuildPlacementAdmissionAndDeferral(t *testing.T) {
	server, alice, _, workspace := setupGroup5Fixture(t)
	workerPeer := &peer{user: alice.user, epoch: alice.epoch, workspace: workspace.ID, done: make(chan struct{}), attached: map[string]uint64{}}
	if _, err := server.addWorker(workerPeer, workspace, "linux-box", "cancel_v1", "stream_v1"); err != nil {
		t.Fatal(err)
	}
	busyMetrics := &tailnet.Metrics{
		OSName:     "Linux",
		CPUCount:   8,
		MemTotal:   32 << 30,
		MemUsed:    8 << 30,
		CPUPercent: 95,
		Load1:      10,
		DiskTotal:  200 << 30,
		DiskUsed:   50 << 30,
	}
	if _, err := server.dispatch(workerPeer, Message{Version: 1, ID: "w1", Type: "worker.metrics", Workspace: workspace.ID, Data: payload(map[string]any{"os": placement.PlatformLinux, "metrics": busyMetrics})}); err != nil {
		t.Fatal(err)
	}
	planAny, err := server.dispatch(alice, Message{Version: 1, ID: "w2", Type: "build.plan", Workspace: workspace.ID, Data: payload(map[string]any{"platform": placement.PlatformLinux})})
	if err != nil {
		t.Fatal(err)
	}
	planMap := planAny.(map[string]any)
	if planMap["deferred"] != true || planMap["exit_code"] != builddispatch.ExitDeferred {
		t.Fatalf("expected deferred exit 75 for busy worker, got %+v", planMap)
	}
	reserveAny, err := server.dispatch(alice, Message{Version: 1, ID: "w3", Type: "build.plan", Workspace: workspace.ID, Data: payload(map[string]any{"platform": placement.PlatformLinux, "worker": "linux-box", "reserve": true})})
	if err != nil {
		t.Fatal(err)
	}
	var reservedPlan struct {
		Plan placement.Plan `json:"plan"`
	}
	_ = json.Unmarshal(payload(reserveAny), &reservedPlan)
	if reservedPlan.Plan.Destination != "linux-box" || reservedPlan.Plan.Reason != placement.ReasonReserved {
		t.Fatalf("expected reserved lane on linux-box, got %+v", reservedPlan.Plan)
	}
	if _, err := server.dispatch(alice, Message{Version: 1, ID: "w4", Type: "build.plan", Workspace: workspace.ID, Data: payload(map[string]any{"platform": placement.PlatformMacOS})}); err != nil {
		t.Fatal(err)
	}
}
