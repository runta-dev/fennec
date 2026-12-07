package fenbase

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/audit"
	"fennec/internal/telemetry"
	"io"
	"time"
)

type ExecutionRecord struct {
	ID          string    `json:"id"`
	User        string    `json:"user"`
	Workspace   string    `json:"workspace"`
	Session     string    `json:"session"`
	Turn        string    `json:"turn,omitempty"`
	Generation  string    `json:"generation,omitempty"`
	CommandHash string    `json:"command_hash"`
	State       string    `json:"state"`
	Started     time.Time `json:"started"`
	Finished    time.Time `json:"finished,omitempty"`
	ErrorKind   string    `json:"error_kind,omitempty"`
	Resolution  string    `json:"resolution,omitempty"`
	ExitCode    int       `json:"exit_code"`
}

type activeExecution struct {
	record    ExecutionRecord
	cancel    context.CancelFunc
	stream    io.Writer
	stderr    io.Writer
	submitted bool
}

func (server *Server) submitExecution(id string) error {
	server.jobsMu.Lock()
	defer server.jobsMu.Unlock()
	job := server.jobs[id]
	if job == nil {
		return errors.New("execution expired before submission")
	}
	if err := server.Store.Update(func(state *State) error {
		record := state.Jobs[id]
		record.State = "running"
		state.Jobs[id] = record
		return nil
	}); err != nil {
		return err
	}
	job.submitted = true
	return nil
}

type executionStreamKey struct{}
type executionStream struct {
	output      io.Writer
	stderr      io.Writer
	directory   string
	environment []string
}

type executionPacket struct {
	Output []byte      `json:"output,omitempty"`
	Stderr bool        `json:"stderr,omitempty"`
	Result *ToolResult `json:"result,omitempty"`
}

func (server *Server) executionOutput(id string, data []byte, stderr bool) error {
	if len(data) > 64<<10 {
		return errors.New("execution output chunk too large")
	}
	server.jobsMu.Lock()
	job := server.jobs[id]
	server.jobsMu.Unlock()
	if job == nil || job.stream == nil {
		return errors.New("execution stream expired")
	}
	writer := job.stream
	if stderr && job.stderr != nil {
		writer = job.stderr
	}
	_, err := writer.Write(data)
	return err
}

func (server *Server) workerOutput(connection *peer, id string, data []byte, stderr bool) (any, error) {
	server.mu.Lock()
	valid := false
	for _, worker := range server.workers {
		if worker.peer == connection && worker.job == id && id != "" {
			valid = true
		}
	}
	server.mu.Unlock()
	if !valid {
		return nil, errors.New("execution stream expired")
	}
	return nil, server.executionOutput(id, data, stderr)
}

func (server *Server) recoverExecutions() {
	_ = server.Store.Update(func(state *State) error {
		for id, job := range state.Jobs {
			if job.State == "reserved" {
				job.State = "failed"
				job.ErrorKind = "not_submitted"
				state.Jobs[id] = job
			}
			if job.State == "running" {
				job.State = "unknown"
				job.ErrorKind = "server_restarted"
				state.Jobs[id] = job
			}
		}
		return nil
	})
}

func (server *Server) cancelExecutions(session, turn string) {
	server.jobsMu.Lock()
	defer server.jobsMu.Unlock()
	for _, job := range server.jobs {
		if job.record.Session == session && (turn == "" || job.record.Turn == turn) {
			job.cancel()
		}
	}
}

func (server *Server) cancelWorkspaceExecutions(workspace string) {
	server.jobsMu.Lock()
	defer server.jobsMu.Unlock()
	for _, job := range server.jobs {
		if job.record.Workspace == workspace {
			job.cancel()
		}
	}
}

func (server *Server) executionCurrent(ctx context.Context, session Session, record ExecutionRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if record.Generation == "" {
		return nil
	}
	server.mu.Lock()
	host := server.hosts[session.ID]
	server.mu.Unlock()
	if host == nil || host.generation != record.Generation || host.currentTurn() != record.Turn {
		return errors.New("execution belongs to an expired runtime or turn")
	}
	return nil
}

func (server *Server) executeOperation(parent context.Context, connection *peer, session Session, command []string, operation string) (result ToolResult, err error) {
	if _, err = server.authorize(connection, session.Workspace); err != nil {
		return result, err
	}
	if session.Owner != connection.user.ID {
		return result, errors.New("session owner required")
	}
	if len(command) == 0 || len(command) > 128 || len(operation) > 128 {
		return result, errors.New("invalid execution request")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	record := ExecutionRecord{ID: randomToken(), User: connection.user.ID, Workspace: session.Workspace, Session: session.ID, State: "reserved", Started: time.Now().UTC(), CommandHash: digest(payload(command))}
	if operation != "" {
		record.ID = digest(payload([]string{record.User, record.Session, operation}))
	}
	server.mu.Lock()
	host := server.hosts[session.ID]
	server.mu.Unlock()
	if host != nil {
		record.Generation = host.generation
		record.Turn = host.currentTurn()
	}
	server.jobsMu.Lock()
	limit := server.Config.MaxJobsPerUser
	if limit <= 0 {
		limit = 4
	}
	count := 0
	for _, job := range server.jobs {
		if job.record.User == record.User {
			count++
		}
	}
	if count >= limit {
		server.jobsMu.Unlock()
		return result, errors.New("user execution limit reached")
	}
	err = server.Store.Update(func(state *State) error {
		if _, exists := state.Jobs[record.ID]; exists {
			return errors.New("operation already recorded; query operations.job before further action")
		}
		if state.Jobs == nil {
			state.Jobs = map[string]ExecutionRecord{}
		}
		state.Jobs[record.ID] = record
		return nil
	})
	if err != nil {
		server.jobsMu.Unlock()
		return result, err
	}
	if server.jobs == nil {
		server.jobs = map[string]*activeExecution{}
	}
	server.jobs[record.ID] = &activeExecution{record: record, cancel: cancel}
	if stream, ok := ctx.Value(executionStreamKey{}).(*executionStream); ok {
		server.jobs[record.ID].stream, server.jobs[record.ID].stderr = stream.output, stream.stderr
	}
	server.jobsMu.Unlock()
	go func(record ExecutionRecord) {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-connection.done:
				cancel()
				return
			case <-ticker.C:
				if _, authErr := server.authorize(connection, session.Workspace); authErr != nil {
					cancel()
					return
				}
				if currentErr := server.executionCurrent(ctx, session, record); currentErr != nil {
					cancel()
					return
				}
			}
		}
	}(record)
	defer func() {
		record.Finished = time.Now().UTC()
		record.State = "completed"
		record.ExitCode = result.Exit
		if err != nil || result.Error != "" {
			record.State = "unknown"
			record.ErrorKind = telemetry.ErrorKind(err)
			if err == nil {
				record.ErrorKind = telemetry.ErrorKind(errors.New(result.Error))
			}
		}
		if ctx.Err() != nil {
			record.State = "unknown"
			record.ErrorKind = "canceled"
		}
		server.jobsMu.Lock()
		submitted := server.jobs[record.ID].submitted
		server.jobsMu.Unlock()
		if !submitted {
			record.State = "failed"
		}
		saveErr := server.Store.Update(func(state *State) error { state.Jobs[record.ID] = record; return nil })
		if err == nil && saveErr != nil {
			err = saveErr
		}
		if service, serviceErr := server.service(record.User, record.Workspace); serviceErr == nil {
			_ = audit.NewStore(service.Scope.Home).Record(audit.Entry{ID: record.ID, TimestampMS: record.Started.UnixMilli(), Kind: "exec", Command: "remote execution", Workdir: record.Workspace, SandboxMode: "workspace", Decision: "auto_sandbox", DurationMS: record.Finished.Sub(record.Started).Milliseconds(), ExitCode: result.Exit, Detail: record.State + " " + record.ErrorKind})
		}
		server.jobsMu.Lock()
		delete(server.jobs, record.ID)
		server.jobsMu.Unlock()
	}()
	return server.executeJob(ctx, connection, session, command, record)
}

func (server *Server) operations(connection *peer, workspace Workspace, message Message) (any, error) {
	var input struct {
		ID         string `json:"id"`
		Operation  string `json:"operation_id"`
		Session    string `json:"session"`
		Limit      int    `json:"limit"`
		Resolution string `json:"resolution"`
	}
	if len(message.Data) > 0 {
		if err := json.Unmarshal(message.Data, &input); err != nil {
			return nil, err
		}
	}
	switch message.Type {
	case "operations.job", "operations.reconcile":
		if input.Operation != "" {
			input.ID = digest(payload([]string{connection.user.ID, input.Session, input.Operation}))
		}
		job, ok := server.Store.Snapshot().Jobs[input.ID]
		if !ok || job.Workspace != workspace.ID || job.User != connection.user.ID {
			return nil, errors.New("execution not found")
		}
		if message.Type == "operations.reconcile" {
			if input.Resolution != "verified" && input.Resolution != "abandoned" {
				return nil, errors.New("resolution must be verified or abandoned after checking the remote outcome")
			}
			server.jobsMu.Lock()
			defer server.jobsMu.Unlock()
			if server.jobs[job.ID] != nil {
				return nil, errors.New("execution is still active")
			}
			if job.State != "unknown" {
				return nil, errors.New("only uncertain executions need reconciliation")
			}
			job.State, job.Resolution = "reconciled", input.Resolution
			if err := server.Store.Update(func(state *State) error { state.Jobs[job.ID] = job; return nil }); err != nil {
				return nil, err
			}
		}
		return job, nil
	case "operations.audit":
		service, err := server.service(connection.user.ID, workspace.ID)
		if err != nil {
			return nil, err
		}
		return audit.NewStore(service.Scope.Home).Query(audit.QueryOptions{Limit: min(max(input.Limit, 1), 100)})
	case "operations.status":
		jobs := []ExecutionRecord{}
		for _, job := range server.Store.Snapshot().Jobs {
			if job.Workspace == workspace.ID && job.User == connection.user.ID && job.State != "completed" {
				jobs = append(jobs, job)
			}
		}
		server.mu.Lock()
		worker := server.workers[workspace.ID]
		name, busy := "", false
		if worker != nil {
			name, busy = worker.name, worker.job != ""
		}
		server.mu.Unlock()
		return map[string]any{"jobs": jobs, "worker": name, "busy": busy}, nil
	}
	return nil, errors.New("unknown operations method")
}
