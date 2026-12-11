package fenbase

import (
	"fennec/internal/agentservice"
	"fennec/internal/board"
	"fennec/internal/transcript"
	"strings"
	"sync"
	"testing"
)

func boardFixture(t *testing.T) (*Store, *Server, *peer, board.Store, BoardService) {
	t.Helper()
	store, server, session, connection := recoveryFixture(t)
	value, err := server.dispatch(connection, Message{Type: "board.initialize", Data: payload(map[string]string{"agent": "codex"})})
	if err != nil {
		t.Fatal(err)
	}
	config := value.(BoardService)
	scoped, err := server.scopedBoard(connection.user, store.Snapshot().Workspaces[session.Workspace])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(board.WaitLaunches)
	return store, server, connection, scoped, config
}

func TestBoardUsesSharedWorkspaceAndAuthenticatedRunPrincipal(t *testing.T) {
	store, server, connection, scoped, config := boardFixture(t)
	guest := User{ID: "guest", Name: "guest", Epoch: 3}
	if err := store.Update(func(state *State) error { state.Users[guest.ID] = guest; return nil }); err != nil {
		t.Fatal(err)
	}
	other := &peer{user: guest, epoch: guest.Epoch, workspace: connection.workspace}
	if _, err := server.dispatch(other, Message{Type: "board.channel.read"}); err == nil {
		t.Fatal("board bypassed GRANT")
	}
	if _, err := server.dispatch(connection, Message{Type: "workspace.grant", Data: payload(map[string]string{"user": guest.Name})}); err != nil {
		t.Fatal(err)
	}
	value, err := server.dispatch(other, Message{Type: "board.thread.create", Data: payload(map[string]string{"title": "Check scope", "body": "Read the isolated fixture", "agent": "codex"})})
	if err != nil {
		t.Fatal(err)
	}
	request := value.(board.Request)
	run := request.Runs[len(request.Runs)-1]
	if run.Principal != guest.ID || run.Epoch != guest.Epoch {
		t.Fatalf("wrong run authority: %#v", run)
	}
	if _, err := scoped.Request(config.Project, request.Number); err != nil {
		t.Fatal("workspace members do not share the board", err)
	}
	second, err := store.CreateWorkspace(connection.user, "separate")
	if err != nil {
		t.Fatal(err)
	}
	isolated, err := server.scopedBoard(connection.user, second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := isolated.Request(config.Project, request.Number); err == nil {
		t.Fatal("workspace board leaked")
	}
	if _, err := server.dispatch(other, Message{Type: "board.owner.configure", Data: payload(map[string]string{"agent": "codex"})}); err == nil {
		t.Fatal("guest configured owner's account")
	}
}

func TestBoardApprovalProjectionPreservesLiveCallbackAndOneWinner(t *testing.T) {
	store, server, connection, _, _ := boardFixture(t)
	session := store.Snapshot().Sessions["quiet-river"]
	input := &runtimeInput{}
	host := &Host{session: session, server: server, input: input, generation: "runtime", key: agentservice.RuntimeKey{PrincipalEpoch: connection.epoch}, trajectoryTurn: "turn"}
	server.hosts[session.ID] = host
	params := map[string]any{"toolCall": map[string]any{"title": "mcp__fenbase__thread_report"}, "options": []any{map[string]any{"kind": "allow_once", "optionId": "once"}}}
	if err := host.queueApproval(42, "session/request_permission", params); err != nil {
		t.Fatal(err)
	}
	value, err := server.dispatch(connection, Message{Type: "board.approvals"})
	if err != nil {
		t.Fatal(err)
	}
	forms := value.([]ApprovalForm)
	if len(forms) != 1 || forms[0].Form.Fields[0].Kind != "single" || forms[0].Request.State != "pending" {
		t.Fatalf("approval lost: %#v", forms)
	}
	message := Message{Type: "board.approval.respond", Data: payload(map[string]string{"session_id": session.ID, "request_id": forms[0].Request.ID, "decision": "allow_once"})}
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			peer := &peer{user: connection.user, epoch: connection.epoch, workspace: connection.workspace}
			if _, err := server.dispatch(peer, message); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	if strings.Count(input.String(), "\n") != 1 {
		t.Fatal("two devices delivered more than one native answer")
	}
	before := input.Len()
	if _, err := server.dispatch(connection, message); err != nil || input.Len() != before {
		t.Fatal("callback was delivered again", err)
	}
	request, err := store.Request(session, forms[0].Request.ID)
	if err != nil || request.State != "resolved" {
		t.Fatal("canonical request was not resolved", err)
	}
}

func TestBoardCompletionReplayAndFollowUpReuseRunStateMachine(t *testing.T) {
	store, server, connection, scoped, config := boardFixture(t)
	request, err := scoped.CreateRequest(config.Project, "owner", "Fixture", "Do this work")
	if err != nil {
		t.Fatal(err)
	}
	session := Session{ID: request.Session, Workspace: connection.workspace, Owner: connection.user.ID, Harness: request.Agent, State: "running"}
	if err := store.Update(func(state *State) error { state.Sessions[session.ID] = session; return nil }); err != nil {
		t.Fatal(err)
	}
	binding := BoardRun{Workspace: session.Workspace, Project: config.Project, Number: request.Number, Run: request.Session, Epoch: connection.epoch}
	for _, event := range []struct {
		kind string
		item agentservice.TurnItem
	}{
		{"turn.started", agentservice.TurnItem{Turn: "turn"}},
		{"item.updated", agentservice.TurnItem{Turn: "turn", ItemID: "answer", Delta: true, Item: &transcript.Item{Kind: "agent", Text: "Done"}}},
		{"item.updated", agentservice.TurnItem{Turn: "turn", ItemID: "answer", Item: &transcript.Item{Kind: "agent", Text: "Done once"}}},
		{"turn.completed", agentservice.TurnItem{Turn: "turn", Item: &transcript.Item{Kind: "end"}}},
	} {
		if _, err := store.AppendEvent(session, event.kind, event.item); err != nil {
			t.Fatal(err)
		}
	}
	if finished, err := server.projectBoardEvents(scoped, session, &binding); err != nil || !finished {
		t.Fatal("completion not projected", err)
	}
	result, err := scoped.Request(config.Project, request.Number)
	if err != nil || result.Status != board.Review || result.Messages[len(result.Messages)-1].Body != "Done once" {
		t.Fatalf("completion: %#v %v", result, err)
	}
	count := len(result.Messages)
	binding.After = 0
	if _, err := server.projectBoardEvents(scoped, session, &binding); err != nil {
		t.Fatal(err)
	}
	result, _ = scoped.Request(config.Project, request.Number)
	if len(result.Messages) != count {
		t.Fatal("replay duplicated a report")
	}
	value, err := server.dispatch(connection, Message{Type: "board.thread.reply", Data: payload(map[string]any{"number": request.Number, "body": "One more change"})})
	if err != nil {
		t.Fatal(err)
	}
	continued := value.(board.Request)
	if continued.Status != board.Working || continued.Session == request.Session {
		t.Fatal("follow-up did not use board's new-run transition")
	}
}

func TestBoardUncertainInputIsNotRelaunched(t *testing.T) {
	store, server, connection, scoped, config := boardFixture(t)
	request, err := scoped.CreateRequest(config.Project, "owner", "Fixture", "Do this work")
	if err != nil {
		t.Fatal(err)
	}
	session := Session{ID: request.Session, Workspace: connection.workspace, Owner: connection.user.ID, Harness: request.Agent, State: "running"}
	binding := BoardRun{Workspace: session.Workspace, Project: config.Project, Number: request.Number, Run: request.Session, Epoch: connection.epoch}
	if err := store.Update(func(state *State) error {
		state.Sessions[session.ID] = session
		state.BoardRuns = map[string]BoardRun{session.ID: binding}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ReserveInput(session, "board-"+request.Session, "previous input"); err != nil {
		t.Fatal(err)
	}
	workspace := store.Snapshot().Workspaces[connection.workspace]
	if err := server.reconcileBoardRun(scoped, workspace, config.Project, request); err != nil {
		t.Fatal(err)
	}
	result, _ := scoped.Request(config.Project, request.Number)
	if result.Status != board.Unknown || len(server.hosts) != 0 {
		t.Fatalf("uncertain input relaunched: %#v", result)
	}
}

func TestBoardFormAnswerHasOneWinnerAndStartsOneFollowUp(t *testing.T) {
	_, server, connection, scoped, config := boardFixture(t)
	request, err := scoped.CreateRequest(config.Project, "owner", "Choose region", "Ask for a region")
	if err != nil {
		t.Fatal(err)
	}
	form := board.MessageForm{Kind: "form", Number: request.Number, Session: request.Session, Fields: []board.FormField{{ID: "region", Label: "Region", Kind: "single", Required: true, Options: []board.FormOption{{ID: "sg", Label: "Singapore"}, {ID: "jp", Label: "Japan"}}}}}
	posted, err := scoped.PostForm(config.Project, "Which region?", form)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scoped.CompleteWithKey(config.Project, request.Number, request.Session, request.Agent, "Please choose a region", board.NeedsYou, "ask"); err != nil {
		t.Fatal(err)
	}
	message := Message{Type: "board.form.submit", Data: payload(map[string]any{"message": posted.ID, "submission": board.FormSubmission{Values: map[string]board.FormValue{"region": {Picks: []string{"sg"}}}}})}
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := server.dispatch(connection, message); results <- err }()
	}
	winners := 0
	for range 2 {
		if <-results == nil {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("form winners: %d", winners)
	}
	continued, err := scoped.Request(config.Project, request.Number)
	if err != nil || len(continued.Runs) != 2 || continued.Status != board.Working {
		t.Fatalf("form follow-up: %#v %v", continued, err)
	}
}
