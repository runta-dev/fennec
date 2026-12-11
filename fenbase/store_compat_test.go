package fenbase

import (
	"encoding/json"
	"fennec/internal/agentservice"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// legacyStatePreDeletedSessions mirrors State before DeletedSessions was added
// so tests write a genuine pre-upgrade state.log snapshot without that field.
type legacyStatePreDeletedSessions struct {
	Users      map[string]User      `json:"users"`
	Workspaces map[string]Workspace `json:"workspaces"`
	Sessions   map[string]Session   `json:"sessions"`
	Leases     map[string]Lease     `json:"leases"`
}

func writeLegacyStateLog(t *testing.T, dir string, legacy legacyStatePreDeletedSessions) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "deleted_sessions") {
		t.Fatalf("legacy fixture unexpectedly contains deleted_sessions: %s", data)
	}
	entry := record{
		Version:  1,
		Sequence: 1,
		CRC:      crc32.Checksum(data, crc32.MakeTable(crc32.Castagnoli)),
		Data:     data,
	}
	line, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	line = append(line, '\n')
	if err := os.WriteFile(filepath.Join(dir, "state.log"), line, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOpenStoreReadsLegacyJournalWithoutDeletedSessions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "legacy-store")
	verifier, err := NewVerifier("legacy-test-password")
	if err != nil {
		t.Fatal(err)
	}
	alice := User{ID: "user-alice", Name: "alice", Admin: true, Verifier: verifier, Epoch: 1}
	ws := Workspace{ID: "ws-legacy", Name: "legacy", Owner: alice.ID, Grants: map[string]bool{}, Quota: NominalQuota}
	runningSession := Session{
		ID:        "11111111-1111-4111-8111-111111111111",
		Workspace: ws.ID,
		Owner:     alice.ID,
		Harness:   "codex",
		State:     "running",
		Created:   time.Now().UTC().Add(-time.Hour),
	}
	stoppedSession := Session{
		ID:        "22222222-2222-4222-8222-222222222222",
		Workspace: ws.ID,
		Owner:     alice.ID,
		Harness:   "claude",
		State:     "stopped",
		Created:   time.Now().UTC().Add(-2 * time.Hour),
	}

	writeLegacyStateLog(t, dir, legacyStatePreDeletedSessions{
		Users:      map[string]User{alice.ID: alice},
		Workspaces: map[string]Workspace{ws.ID: ws},
		Sessions: map[string]Session{
			runningSession.ID: runningSession,
			stoppedSession.ID: stoppedSession,
		},
		Leases: map[string]Lease{},
	})

	store, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore on legacy state.log failed: %v", err)
	}
	snap := store.Snapshot()
	if snap.DeletedSessions != 0 {
		t.Fatalf("legacy store DeletedSessions = %d, want 0", snap.DeletedSessions)
	}
	if len(snap.Users) != 1 || len(snap.Workspaces) != 1 || len(snap.Sessions) != 2 {
		t.Fatalf("legacy store missing records: users=%d workspaces=%d sessions=%d", len(snap.Users), len(snap.Workspaces), len(snap.Sessions))
	}
	if got := snap.Sessions[runningSession.ID].State; got != "stopped" {
		t.Fatalf("legacy running session recovery state = %q, want stopped", got)
	}

	server := NewServer(store, Config{InsecureLoopback: true})
	adminPeer := &peer{user: alice, epoch: alice.Epoch, workspace: ws.ID, done: make(chan struct{}), attached: map[string]uint64{}}
	if _, err := server.dispatch(adminPeer, Message{Version: 1, ID: "del-1", Type: "session.delete", Workspace: ws.ID, Session: stoppedSession.ID}); err != nil {
		t.Fatalf("session.delete on upgraded legacy store failed: %v", err)
	}
	statusAny, err := server.dispatch(adminPeer, Message{Version: 1, ID: "adm-1", Type: "admin.status"})
	if err != nil {
		t.Fatalf("admin.status failed: %v", err)
	}
	status := statusAny.(AdminStatus)
	if status.Counts.SessionsStored != 1 || status.Counts.SessionsDeleted != 1 || status.Counts.SessionsTotal != 2 {
		t.Fatalf("unexpected admin counts after deleting from legacy store: %+v", status.Counts)
	}
	server.Close()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("reopen upgraded store failed: %v", err)
	}
	defer reopened.Close()
	reopenedSnap := reopened.Snapshot()
	if reopenedSnap.DeletedSessions != 1 || len(reopenedSnap.Sessions) != 1 {
		t.Fatalf("reopened upgraded store: deleted=%d sessions=%d, want 1/1", reopenedSnap.DeletedSessions, len(reopenedSnap.Sessions))
	}
}

func TestLegacyStoreBackupInspectAndRestoreWithDeletedSessions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "legacy-backup-store")
	verifier, err := NewVerifier("legacy-test-password")
	if err != nil {
		t.Fatal(err)
	}
	alice := User{ID: "user-alice", Name: "alice", Admin: true, Verifier: verifier, Epoch: 1}
	ws := Workspace{ID: "ws-legacy", Name: "legacy", Owner: alice.ID, Grants: map[string]bool{}, Quota: NominalQuota}
	session := Session{
		ID:        "33333333-3333-4333-8333-333333333333",
		Workspace: ws.ID,
		Owner:     alice.ID,
		Harness:   "codex",
		State:     "stopped",
		Created:   time.Now().UTC().Add(-time.Hour),
	}

	writeLegacyStateLog(t, dir, legacyStatePreDeletedSessions{
		Users:      map[string]User{alice.ID: alice},
		Workspaces: map[string]Workspace{ws.ID: ws},
		Sessions:   map[string]Session{session.ID: session},
		Leases:     map[string]Lease{},
	})

	store, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore failed: %v", err)
	}
	defer store.Close()

	// Seed work file and session trajectory event on the upgraded legacy store.
	if err := os.MkdirAll(store.WorkPath(ws.ID), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.WorkPath(ws.ID), "README.txt"), []byte("legacy work file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendEvent(session, "turn.started", agentservice.TurnItem{Turn: "t1", State: "in_progress"}); err != nil {
		t.Fatal(err)
	}

	server := NewServer(store, Config{InsecureLoopback: true})
	defer server.Close()
	ownerPeer := &peer{user: alice, epoch: alice.Epoch, workspace: ws.ID, done: make(chan struct{}), attached: map[string]uint64{}}

	manifestAny, err := server.dispatch(ownerPeer, Message{Version: 1, ID: "bk-1", Type: "backup.create", Workspace: ws.ID})
	if err != nil {
		t.Fatalf("backup.create failed: %v", err)
	}
	manifest := manifestAny.(BackupManifest)
	if manifest.Sessions != 1 || manifest.WorkFiles != 1 {
		t.Fatalf("unexpected backup manifest: %+v", manifest)
	}
	if _, err := server.dispatch(ownerPeer, Message{Version: 1, ID: "bk-2", Type: "backup.inspect", Workspace: ws.ID, Data: payload(map[string]string{"id": manifest.ID})}); err != nil {
		t.Fatalf("backup.inspect failed: %v", err)
	}

	// Delete the session (incrementing DeletedSessions) and wipe the work file, then restore.
	if _, err := server.dispatch(ownerPeer, Message{Version: 1, ID: "bk-3", Type: "session.delete", Workspace: ws.ID, Session: session.ID}); err != nil {
		t.Fatalf("session.delete failed: %v", err)
	}
	if err := os.Remove(filepath.Join(store.WorkPath(ws.ID), "README.txt")); err != nil {
		t.Fatal(err)
	}
	restoredAny, err := server.dispatch(ownerPeer, Message{Version: 1, ID: "bk-4", Type: "backup.restore", Workspace: ws.ID, Data: payload(map[string]string{"id": manifest.ID})})
	if err != nil {
		t.Fatalf("backup.restore failed: %v", err)
	}
	if restoredAny.(map[string]any)["sessions_restored"] != 1 {
		t.Fatalf("expected 1 restored session, got %+v", restoredAny)
	}
	data, err := os.ReadFile(filepath.Join(store.WorkPath(ws.ID), "README.txt"))
	if err != nil || string(data) != "legacy work file" {
		t.Fatalf("restored work file = %q, err=%v", data, err)
	}
	events, err := store.Events(store.Snapshot().Sessions[session.ID], 0, 16)
	if err != nil || len(events) != 1 {
		t.Fatalf("restored events = len:%d err:%v", len(events), err)
	}
	if store.Snapshot().DeletedSessions != 1 {
		t.Fatalf("DeletedSessions after restore = %d, want 1", store.Snapshot().DeletedSessions)
	}
}
