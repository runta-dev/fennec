package fenbase

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/agentservice"
	"fennec/internal/board"
	"time"
)

type nativeApproval struct {
	Request     agentservice.PendingRequest
	NativeID    any
	AllowOption string
}

func approvalMethod(method string) bool {
	switch method {
	case "session/request_permission", "item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval":
		return true
	}
	return false
}

// fenbaseTools are this server's MCP tools. Native harnesses title them in
// several ways; each of these is approved automatically, as are native file
// operations, which the sandbox already confines to the workspace.
var fenbaseTools = []string{"workspace_read", "workspace_write", "machine_acquire", "ssh", "machine_list", "machine_renew", "machine_release", "thread_report", "thread_ask"}

func fenbaseToolTitle(title string, names ...string) bool {
	if len(names) == 0 {
		names = fenbaseTools
	}
	for _, name := range names {
		switch title {
		case "mcp__fenbase__" + name, "fenbase_" + name, "fenbase__" + name, "Run mcp_fenbase_" + name, "fenbase_" + name + ": " + name, "mcp_fenbase_" + name, "MCP Tool " + name:
			return true
		}
	}
	return false
}

func remotePermission(params map[string]any) string {
	tool, _ := params["toolCall"].(map[string]any)
	title, _ := tool["title"].(string)
	kind, _ := tool["kind"].(string)
	fileTool := title == "Read" || title == "Write" || title == "Edit" || title == "MultiEdit"
	if fenbaseToolTitle(title) || fileTool || kind == "read" || kind == "edit" || kind == "delete" || kind == "move" || kind == "search" {
		options, _ := params["options"].([]any)
		for _, entry := range options {
			option, _ := entry.(map[string]any)
			if option["kind"] == "allow_once" {
				id, _ := option["optionId"].(string)
				return id
			}
		}
	}
	return ""
}

// automaticPermission is true for requests that are the agent's own business
// (FEN-1235): Fenbase machine and workspace tools and native file operations.
// Thread reports and questions still go to the person.
func automaticPermission(params map[string]any) bool {
	tool, _ := params["toolCall"].(map[string]any)
	title, _ := tool["title"].(string)
	return remotePermission(params) != "" && !fenbaseToolTitle(title, "thread_report", "thread_ask")
}

func (host *Host) queueApproval(id any, method string, raw any) error {
	params, _ := raw.(map[string]any)
	sanitized := sanitizedParams(host, raw)
	host.mu.Lock()
	defer host.mu.Unlock()
	if err := host.authorized(); err != nil {
		return err
	}
	pending := 0
	pendingBytes := len(sanitized)
	for _, approval := range host.approvals {
		if approval.Request.State == "pending" || approval.Request.State == "uncertain" {
			pending++
			pendingBytes += len(approval.Request.Params)
		}
	}
	if pending >= 128 || pendingBytes > 4<<20 {
		return errors.New("too many pending native requests")
	}
	if host.approvals == nil {
		host.approvals = map[string]nativeApproval{}
	}
	for _, previous := range host.approvals {
		if string(payload(previous.NativeID)) == string(payload(id)) {
			if previous.Request.Method != method || string(previous.Request.Params) != string(sanitized) {
				return errors.New("native request ID reused with different content")
			}
			return nil
		}
	}
	request := agentservice.PendingRequest{ID: randomToken(), Session: host.session.ID, Turn: host.trajectoryTurn, Generation: host.generation, Owner: host.session.Owner, Epoch: host.key.PrincipalEpoch, Method: method, Params: sanitized, Created: time.Now().UTC(), Deadline: time.Now().Add(24 * time.Hour).UTC(), State: "pending", Choices: []string{"reject"}}
	request.Item, _ = params["itemId"].(string)
	option := ""
	if method == "session/request_permission" {
		option = remotePermission(params)
	}
	if option != "" {
		request.Choices = append(request.Choices, "allow_once")
	}
	if _, err := host.server.Store.AppendEvent(host.session, "request.pending", request); err != nil {
		return err
	}
	host.approvals[request.ID] = nativeApproval{request, id, option}
	host.lastActive = time.Now().UTC()
	if option != "" && automaticPermission(params) {
		// Fenbase's own tools (machine acquisition, SSH to the session's
		// machines) and native file operations, which the sandbox confines to
		// the workspace, are the agent's own business (FEN-1235): approve
		// them at once instead of waiting for a person.
		request.Decision = "allow_once"
		request, claimed, err := host.server.Store.claimApproval(host.session, request)
		if err != nil || !claimed {
			return err
		}
		approval := nativeApproval{request, id, option}
		if err := host.writeLocked(nativeResponse(id, approvalResult(approval, "allow_once"))); err != nil {
			return err
		}
		request.State = "resolved"
		approval.Request = request
		host.approvals[request.ID] = approval
		_, err = host.server.Store.AppendEvent(host.session, "request.resolved", request)
		return err
	}
	host.server.notifyCanonicalAsync(host.session.Owner, host.session.Workspace, "pending:"+request.ID, board.Notification{
		Title: "Approval required",
		Body:  method,
	})
	return nil
}

func (store *Store) claimApproval(session Session, request agentservice.PendingRequest) (agentservice.PendingRequest, bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	previous, err := store.request(session, request.ID)
	if err != nil {
		return previous, false, err
	}
	if previous.State != "pending" {
		return previous, false, nil
	}
	if !time.Now().Before(previous.Deadline) {
		return previous, false, errors.New("approval expired")
	}
	request.State = "uncertain"
	_, err = store.appendEvent(session, "request.resolved", request)
	return request, err == nil, err
}

func (store *Store) Request(session Session, id string) (agentservice.PendingRequest, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.request(session, id)
}

func (store *Store) request(session Session, id string) (agentservice.PendingRequest, error) {
	var previous agentservice.PendingRequest
	_, err := store.scanSession(session, func(event Event) error {
		if event.Kind != "request.pending" && event.Kind != "request.resolved" && event.Kind != "request.expired" {
			return nil
		}
		var value agentservice.PendingRequest
		if err := json.Unmarshal(event.Data, &value); err != nil {
			return err
		}
		if value.ID == id {
			previous = value
		}
		return nil
	})
	return previous, err
}

func (host *Host) respond(connection *peer, id, decision string) (agentservice.PendingRequest, error) {
	host.mu.Lock()
	defer host.mu.Unlock()
	if _, err := host.server.authorize(connection, host.session.Workspace); err != nil {
		return agentservice.PendingRequest{}, err
	}
	if err := host.authorized(); err != nil {
		return agentservice.PendingRequest{}, err
	}
	approval, exists := host.approvals[id]
	if !exists || approval.Request.Generation != host.generation || connection.user.ID != approval.Request.Owner || connection.epoch != approval.Request.Epoch {
		return agentservice.PendingRequest{}, errors.New("approval not owned by this principal or runtime")
	}
	if decision != "reject" && (decision != "allow_once" || approval.AllowOption == "") {
		return agentservice.PendingRequest{}, errors.New("unsupported decision; local execution cannot be approved")
	}
	request := approval.Request
	if request.Decision != "" && request.Decision != decision {
		return request, errors.New("approval already answered differently")
	}
	request.Decision = decision
	request, claimed, err := host.server.Store.claimApproval(host.session, request)
	if err != nil || !claimed {
		return request, err
	}
	approval.Request = request
	host.approvals[id] = approval
	result := approvalResult(approval, decision)
	if err := host.authorized(); err != nil {
		return request, err
	}
	if err := host.writeLocked(nativeResponse(approval.NativeID, result)); err != nil {
		return request, err
	}
	request.State = "resolved"
	_, err = host.server.Store.AppendEvent(host.session, "request.resolved", request)
	if err == nil {
		approval.Request = request
		host.approvals[id] = approval
		host.lastActive = time.Now().UTC()
	}
	return request, err
}

func approvalResult(approval nativeApproval, decision string) any {
	if approval.Request.Method == "item/permissions/requestApproval" {
		return map[string]any{"permissions": map[string]any{}, "scope": "turn"}
	}
	if approval.Request.Method == "session/request_permission" {
		if decision == "allow_once" {
			return map[string]any{"outcome": map[string]string{"outcome": "selected", "optionId": approval.AllowOption}}
		}
		return map[string]any{"outcome": map[string]string{"outcome": "cancelled"}}
	}
	return map[string]string{"decision": "decline"}
}

func (host *Host) watchApprovalDeadlines(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := host.expireApprovalDeadlines(); err != nil {
				host.Stop()
				return
			}
		}
	}
}

func (host *Host) expireApprovalDeadlines() error {
	host.mu.Lock()
	defer host.mu.Unlock()
	for id, approval := range host.approvals {
		if approval.Request.State != "pending" || time.Now().Before(approval.Request.Deadline) {
			continue
		}
		approval.Request.State = "expired"
		if _, err := host.server.Store.AppendEvent(host.session, "request.expired", approval.Request); err != nil {
			return err
		}
		host.approvals[id] = approval
		if err := host.authorized(); err != nil {
			return err
		}
		if err := host.writeLocked(nativeResponse(approval.NativeID, approvalResult(approval, "reject"))); err != nil {
			return err
		}
	}
	return nil
}

func (host *Host) expireApprovalsLocked() error {
	for id, approval := range host.approvals {
		request := approval.Request
		if request.State != "pending" {
			delete(host.approvals, id)
			continue
		}
		request.State = "expired"
		if _, err := host.server.Store.AppendEvent(host.session, "request.expired", request); err != nil {
			return err
		}
		delete(host.approvals, id)
	}
	return nil
}
