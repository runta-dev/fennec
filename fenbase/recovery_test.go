package fenbase

import (
	"context"
	"encoding/json"
	"fennec/internal/agentservice"
	"fennec/internal/control"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func recoveryFixture(t *testing.T) (*Store, *Server, Session, *peer) {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	user := User{ID: "owner", Name: "owner", Epoch: 1}
	if err := store.Update(func(state *State) error { state.Users[user.ID] = user; return nil }); err != nil {
		t.Fatal(err)
	}
	workspace, err := store.CreateWorkspace(user, "shared")
	if err != nil {
		t.Fatal(err)
	}
	session := Session{ID: "quiet-river", Owner: user.ID, Workspace: workspace.ID, Harness: "codex", State: "created"}
	if err := store.Update(func(state *State) error { state.Sessions[session.ID] = session; return nil }); err != nil {
		t.Fatal(err)
	}
	server := NewServer(store, Config{})
	// Cleanups run last-in first-out: the server finishes its notification
	// goroutines before the store closes and the data directory is removed.
	t.Cleanup(server.Close)
	connection := &peer{user: user, epoch: user.Epoch, workspace: workspace.ID, attached: map[string]uint64{}}
	return store, server, session, connection
}

func TestAttachCursorAndPendingRuntimeRecovery(t *testing.T) {
	store, _, session, _ := recoveryFixture(t)
	request := agentservice.PendingRequest{ID: "request", Session: session.ID, Owner: session.Owner, Generation: "old-runtime", State: "pending", Deadline: time.Now().Add(time.Hour)}
	if _, err := store.AppendEvent(session, "turn.started", agentservice.TurnItem{Turn: "turn"}); err != nil {
		t.Fatal(err)
	}
	event, err := store.AppendEvent(session, "request.pending", request)
	if err != nil {
		t.Fatal(err)
	}
	attached, err := store.Attach(session, 1, "old-runtime")
	if err != nil || attached.Cursor != event.Sequence || attached.After != 1 || len(attached.Pending) != 1 || attached.Turn != "turn" {
		t.Fatalf("attach: %#v %v", attached, err)
	}
	if _, err := store.Attach(session, event.Sequence+1, "old-runtime"); err == nil {
		t.Fatal("future cursor accepted")
	}
	attached, err = store.Attach(session, event.Sequence, "")
	if err != nil || len(attached.Pending) != 0 || attached.Turn != "" || attached.Cursor != event.Sequence+2 {
		t.Fatalf("lost runtime: %#v %v", attached, err)
	}
	events, err := store.Events(session, event.Sequence, 10)
	if err != nil || len(events) != 2 || events[0].Kind != "request.expired" || events[1].Kind != "turn.completed" {
		t.Fatalf("recovery events: %#v %v", events, err)
	}
}

func TestInputDeduplicationSurvivesRestartAndRaces(t *testing.T) {
	store, _, session, _ := recoveryFixture(t)
	var group sync.WaitGroup
	winners := make(chan bool, 10)
	for range 10 {
		group.Add(1)
		go func() {
			defer group.Done()
			_, fresh, err := store.ReserveInput(session, "durable-operation", "one input")
			if err != nil {
				t.Error(err)
			}
			winners <- fresh
		}()
	}
	group.Wait()
	close(winners)
	count := 0
	for fresh := range winners {
		if fresh {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("submitted %d times", count)
	}
	if _, _, err := store.ReserveInput(session, "durable-operation", "different input"); err == nil {
		t.Fatal("operation identity rebound")
	}
	store.Close()
	reopened, err := OpenStore(store.Directory)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	operation, fresh, err := reopened.ReserveInput(session, "durable-operation", "one input")
	if err != nil || fresh || operation.State != "uncertain" {
		t.Fatalf("replayed mutation: %#v %v", operation, err)
	}
}

func TestPendingApprovalReconnectOwnershipAndCAS(t *testing.T) {
	store, server, session, connection := recoveryFixture(t)
	input := &runtimeInput{}
	host := &Host{session: session, server: server, input: input, generation: "runtime", key: agentservice.RuntimeKey{PrincipalEpoch: 1}, trajectoryTurn: "turn"}
	params := map[string]any{"toolCall": map[string]any{"title": "mcp__fenbase__thread_report"}, "options": []any{map[string]any{"kind": "allow_once", "optionId": "once"}}}
	if err := host.queueApproval(17, "session/request_permission", params); err != nil {
		t.Fatal(err)
	}
	attached, err := store.Attach(session, 0, "runtime")
	if err != nil || len(attached.Pending) != 1 {
		t.Fatalf("missing pending request: %#v %v", attached, err)
	}
	id := attached.Pending[0].ID
	other := &peer{user: User{ID: "intruder"}, epoch: connection.epoch, workspace: connection.workspace}
	if _, err := host.respond(other, id, "allow_once"); err == nil {
		t.Fatal("foreign principal resolved approval")
	}
	result, err := host.respond(connection, id, "allow_once")
	if err != nil || result.State != "resolved" {
		t.Fatalf("resolve: %#v %v", result, err)
	}
	before := input.Len()
	if _, err := host.respond(connection, id, "allow_once"); err != nil || input.Len() != before {
		t.Fatal("duplicate native response", err)
	}
	if _, err := host.respond(connection, id, "reject"); err == nil {
		t.Fatal("conflicting response accepted")
	}
	if err := host.expireApprovalsLocked(); err != nil {
		t.Fatal(err)
	}
	attached, err = store.Attach(session, attached.Cursor, "runtime")
	if err != nil || len(attached.Pending) != 0 {
		t.Fatalf("resolved request replayed: %#v %v", attached, err)
	}
	if err := host.queueApproval(18, "session/request_permission", params); err != nil {
		t.Fatal(err)
	}
	attached, err = store.Attach(session, 0, "runtime")
	if err != nil || len(attached.Pending) != 1 {
		t.Fatal(err)
	}
	stale := attached.Pending[0].ID
	if _, err := store.Attach(session, 0, "replacement"); err != nil {
		t.Fatal(err)
	}
	before = input.Len()
	result, err = host.respond(connection, stale, "allow_once")
	if err != nil || result.State != "expired" || input.Len() != before {
		t.Fatal("expired callback reused", result, err)
	}
}

func TestControlEnvelopeUsesSharedSessionParameters(t *testing.T) {
	raw := payload(control.Request{Version: control.Version, ID: "rpc", Method: "sessions.send", Params: payload(agentservice.SessionParams{SessionID: "session", Text: "hello"})})
	message, standard, err := decodeRequest(raw, "workspace")
	if err != nil || !standard || message.Type != "session.input" || message.Session != "session" || message.Workspace != "workspace" {
		t.Fatalf("decode: %#v %v", message, err)
	}
	legacy := Message{Version: 1, ID: "old", Type: "session.attach", Session: "session"}
	message, standard, err = decodeRequest(payload(legacy), "workspace")
	if err != nil || standard || message.ID != legacy.ID {
		t.Fatal("legacy envelope lost", err)
	}
}

func TestIndexedReplayAndStableLiveItemIdentity(t *testing.T) {
	store, server, session, _ := recoveryFixture(t)
	for range 40 {
		if _, err := store.AppendEvent(session, "fixture", map[string]bool{"ok": true}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := store.Events(session, 17, 7)
	if err != nil || len(page) != 7 || page[0].Sequence != 18 || page[6].Sequence != 24 {
		t.Fatalf("cursor page: %#v %v", page, err)
	}
	host := &Host{server: server, session: session, protocol: "codex"}
	if err := host.beginTurnLocked("hello", "turn"); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`{"method":"item/agentMessage/delta","params":{"itemId":"item","delta":"hello"}}`,
		`{"method":"item/completed","params":{"item":{"id":"item","type":"agentMessage","text":"hello"}}}`,
	} {
		var message map[string]any
		if err := json.Unmarshal([]byte(line), &message); err != nil {
			t.Fatal(err)
		}
		if err := host.recordTrajectory(line, message); err != nil {
			t.Fatal(err)
		}
	}
	page, err = store.Events(session, 41, 10)
	if err != nil || len(page) != 2 {
		t.Fatalf("items: %#v %v", page, err)
	}
	var first, second agentservice.TurnItem
	if json.Unmarshal(page[0].Data, &first) != nil || json.Unmarshal(page[1].Data, &second) != nil {
		t.Fatal("invalid projection")
	}
	if first.Item == nil || second.Item == nil || first.Item.ID != 42 || first.Item.ID != second.Item.ID || first.ItemID != second.ItemID {
		t.Fatalf("identity changed: %#v %#v", first, second)
	}
}

func TestTwoClientsAttachAndReplayFromAppliedCursor(t *testing.T) {
	store, server, session, _ := recoveryFixture(t)
	if err := store.AddUser("reader", "test-only-reader-password", true); err != nil {
		t.Fatal(err)
	}
	server.Config.HBA = []HBARule{{"127.0.0.0/8", "*", "*", "scram-sha-256"}}
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	uri := ConnectionURI{Endpoint: "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/v1", Username: "reader", Password: "test-only-reader-password", Workspace: "shared"}
	dial := func() *Client {
		client, err := Dial(ctx, uri)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { client.Close() })
		return client
	}
	first, second := dial(), dial()
	event, err := store.AppendEvent(session, "item.updated", agentservice.TurnItem{Turn: "turn", ItemID: "item"})
	if err != nil {
		t.Fatal(err)
	}
	for _, client := range []*Client{first, second} {
		var attached agentservice.AttachResult
		if err := client.Call(ctx, "sessions.attach", session.ID, agentservice.AttachParams{}, &attached); err != nil {
			t.Fatal(err)
		}
		if attached.Cursor != event.Sequence {
			t.Fatal("wrong attach boundary", attached)
		}
		select {
		case message := <-client.Events():
			var received Event
			if json.Unmarshal(message.Data, &received) != nil || received.Sequence != event.Sequence {
				t.Fatal("bad replay", message)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	first.Close()
	if _, err := store.AppendEvent(session, "item.updated", agentservice.TurnItem{Turn: "turn", ItemID: "second"}); err != nil {
		t.Fatal(err)
	}
	reconnected := dial()
	if err := reconnected.Call(ctx, "sessions.attach", session.ID, agentservice.AttachParams{After: event.Sequence}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case message := <-reconnected.Events():
		var received Event
		if json.Unmarshal(message.Data, &received) != nil || received.Sequence != event.Sequence+1 {
			t.Fatal("duplicate or gap after reconnect", message)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
