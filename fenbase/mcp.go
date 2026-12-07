package fenbase

import (
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"net/http"
	"strings"
)

func (server *Server) serveMCP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != "POST" {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if request.Header.Get("Origin") != "" {
		http.Error(writer, "origin denied", http.StatusForbidden)
		return
	}
	token := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
	session, err := server.tokenSession(token)
	if err != nil {
		http.Error(writer, "unauthorized", http.StatusUnauthorized)
		return
	}
	state := server.Store.Snapshot()
	owner, exists := state.Users[session.Owner]
	workspace := state.Workspaces[session.Workspace]
	if !exists || !canAccess(owner, workspace) {
		http.Error(writer, "access revoked", http.StatusForbidden)
		return
	}
	var message struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      any             `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if err = json.NewDecoder(http.MaxBytesReader(writer, request.Body, 12<<20)).Decode(&message); err != nil || message.JSONRPC != "2.0" {
		http.Error(writer, "invalid request", http.StatusBadRequest)
		return
	}
	if message.ID == nil {
		writer.WriteHeader(http.StatusAccepted)
		return
	}
	var result any
	switch message.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "fenbase", "version": "1"}}
	case "ping":
		result = map[string]any{}
	case "tools/list":
		result = map[string]any{"tools": []any{
			map[string]any{"name": "preview_register", "description": "Register an immutable artifact from this session's shared workspace using the existing Fennec preview service.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]string{"type": "string"}, "title": map[string]string{"type": "string"}}, "required": []string{"path"}}},
			map[string]any{"name": "workspace_read", "description": "Read a file from the central shared workspace; no process is executed.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]string{"type": "string"}}, "required": []string{"path"}}},
			map[string]any{"name": "workspace_write", "description": "Write a shared workspace file against its SHA-256 base revision (empty for a new file).", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]string{"type": "string"}, "content": map[string]string{"type": "string"}, "base": map[string]string{"type": "string"}}, "required": []string{"path", "content", "base"}}},
			map[string]any{"name": "remote_exec", "description": "Explicitly execute argv on the connected workspace execution machine. Reuse operation_id to prevent replay; query operations.job for an uncertain result. There is no local fallback.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"operation_id": map[string]string{"type": "string"}, "command": map[string]any{"type": "array", "items": map[string]string{"type": "string"}}}, "required": []string{"command"}}},
			map[string]any{"name": "thread_report", "description": "Report this session's assigned thread result for human review (resolved), ask for input (you), or report failure (failed). Reuse operation_id when retrying.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"body": map[string]string{"type": "string"}, "previews": map[string]any{"type": "array", "items": map[string]string{"type": "object"}}, "outcome": map[string]any{"type": "string", "enum": []string{"resolved", "you", "failed"}}, "operation_id": map[string]string{"type": "string"}}, "required": []string{"body", "outcome", "operation_id"}}},
			map[string]any{"name": "thread_ask", "description": "Ask the person using an existing Fennec form bound to this run. Form fields support text, single and multi choices; never request secrets. Finish the turn after asking; submission resumes the thread.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"body": map[string]string{"type": "string"}, "form": map[string]string{"type": "object"}}, "required": []string{"body", "form"}}},
			map[string]any{"name": "computer_action", "description": "Run an allowlisted browser/desktop action (tabs, open, nav, wait, snapshot, click, fill, select, press, eval, screenshot, upload, download, close-tab, desktop) on the workspace's remote execution endpoint.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"action": map[string]string{"type": "string"}, "args": map[string]any{"type": "array", "items": map[string]string{"type": "string"}}, "operation_id": map[string]string{"type": "string"}}, "required": []string{"action"}}},
			map[string]any{"name": "build_dispatch", "description": "Schedule a heavy build or test command on an authorized remote worker using Fennec placement admission. Returns deferred (exit 75) when workers are busy.", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"platform": map[string]string{"type": "string"}, "prefer": map[string]string{"type": "string"}, "worker": map[string]string{"type": "string"}, "reserve": map[string]string{"type": "boolean"}, "command": map[string]any{"type": "array", "items": map[string]string{"type": "string"}}, "operation_id": map[string]string{"type": "string"}}, "required": []string{"command", "operation_id"}}},
		}}
	case "tools/call":
		var call struct {
			Name      string `json:"name"`
			Arguments struct {
				Path      string                   `json:"path"`
				Title     string                   `json:"title"`
				Previews  []board.PreviewReference `json:"previews"`
				Content   string                   `json:"content"`
				Base      string                   `json:"base"`
				Command   []string                 `json:"command"`
				Body      string                   `json:"body"`
				Outcome   string                   `json:"outcome"`
				Operation string                   `json:"operation_id"`
				Form      board.MessageForm        `json:"form"`
				Action    string                   `json:"action"`
				Args      []string                 `json:"args"`
				Platform  string                   `json:"platform"`
				Prefer    string                   `json:"prefer"`
				Worker    string                   `json:"worker"`
				Reserve   bool                     `json:"reserve"`
			} `json:"arguments"`
		}
		if err = json.Unmarshal(message.Params, &call); err != nil {
			break
		}
		var value any
		lock := server.workspaceLock(workspace.ID)
		switch call.Name {
		case "preview_register":
			epoch := owner.Epoch
			if session.Runtime != nil {
				epoch = session.Runtime.Key.PrincipalEpoch
			}
			value, err = server.previewOperation(&peer{user: owner, epoch: epoch}, workspace, Message{Type: "preview.register", Session: session.ID, Data: payload(map[string]string{"path": call.Arguments.Path, "title": call.Arguments.Title})})
		case "thread_report", "thread_ask":
			binding, ok := state.BoardRuns[session.ID]
			if !ok || binding.Workspace != workspace.ID || binding.Run != session.ID || binding.Epoch != owner.Epoch {
				err = errors.New("session has no authorized thread run")
				break
			}
			connection := &peer{user: owner, epoch: binding.Epoch, workspace: workspace.ID}
			if call.Name == "thread_report" {
				value, err = server.boardOperation(connection, workspace, Message{Type: "board.thread.report", Data: payload(map[string]any{"number": binding.Number, "run": binding.Run, "body": call.Arguments.Body, "outcome": call.Arguments.Outcome, "operation_id": call.Arguments.Operation, "previews": call.Arguments.Previews})})
			} else {
				form := call.Arguments.Form
				form.Number, form.Session, form.QuestionID = binding.Number, binding.Run, ""
				value, err = server.boardOperation(connection, workspace, Message{Type: "board.form.post", Data: payload(map[string]any{"body": call.Arguments.Body, "form": form})})
			}
		case "workspace_read":
			lock.Lock()
			var data []byte
			data, err = readFile(server.Store.WorkPath(workspace.ID), call.Arguments.Path, 0, MaxFileBytes)
			lock.Unlock()
			value = map[string]string{"content": string(data), "hash": digest(data)}
		case "workspace_write":
			lock.Lock()
			err = writeFile(server.Store.WorkPath(workspace.ID), workspace.Quota, FileWrite{Path: call.Arguments.Path, Data: []byte(call.Arguments.Content), Base: call.Arguments.Base})
			lock.Unlock()
			value = map[string]string{"hash": digest([]byte(call.Arguments.Content))}
		case "remote_exec":
			epoch := owner.Epoch
			if session.Runtime != nil {
				epoch = session.Runtime.Key.PrincipalEpoch
			}
			value, err = server.executeOperation(request.Context(), &peer{user: owner, epoch: epoch}, session, call.Arguments.Command, call.Arguments.Operation)
		case "computer_action":
			epoch := owner.Epoch
			if session.Runtime != nil {
				epoch = session.Runtime.Key.PrincipalEpoch
			}
			value, err = server.computerOperation(&peer{user: owner, epoch: epoch}, workspace, Message{Type: "computer.action", Session: session.ID, Data: payload(map[string]any{"action": call.Arguments.Action, "args": call.Arguments.Args, "operation_id": call.Arguments.Operation})})
		case "build_dispatch":
			epoch := owner.Epoch
			if session.Runtime != nil {
				epoch = session.Runtime.Key.PrincipalEpoch
			}
			value, err = server.buildOperation(&peer{user: owner, epoch: epoch}, workspace, Message{Type: "build.dispatch", Session: session.ID, Data: payload(map[string]any{"platform": call.Arguments.Platform, "prefer": call.Arguments.Prefer, "worker": call.Arguments.Worker, "reserve": call.Arguments.Reserve, "command": call.Arguments.Command, "operation_id": call.Arguments.Operation})})
		default:
			err = errors.New("unsupported tool")
		}
		text := string(payload(value))
		if err != nil {
			text = err.Error()
		}
		result = map[string]any{"content": []any{map[string]string{"type": "text", "text": text}}, "isError": err != nil}
		err = nil
	default:
		err = errors.New("unsupported MCP method")
	}
	writer.Header().Set("Content-Type", "application/json")
	response := map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": result}
	if err != nil {
		delete(response, "result")
		response["error"] = map[string]any{"code": -32601, "message": err.Error()}
	}
	json.NewEncoder(writer).Encode(response)
}
