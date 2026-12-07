package fenbase

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

type ToolResult struct {
	Exit    int         `json:"exit"`
	Output  string      `json:"output"`
	Error   string      `json:"error,omitempty"`
	Changes []FileWrite `json:"changes,omitempty"`
}
type ToolJob struct {
	ID       string     `json:"id"`
	Session  string     `json:"session"`
	Command  []string   `json:"command"`
	Files    []FileInfo `json:"files"`
	Deadline time.Time  `json:"deadline"`
}
type executionWorker struct {
	peer      *peer
	workspace string
	name      string
	job       string
}

func (server *Server) addWorker(connection *peer, workspace Workspace, name string) (any, error) {
	if !validName(name) {
		return nil, errors.New("invalid worker name")
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if _, exists := server.workers[workspace.ID]; exists {
		return nil, errors.New("workspace already has an execution worker")
	}
	server.workers[workspace.ID] = &executionWorker{peer: connection, workspace: workspace.ID, name: name}
	return map[string]bool{"ready": true}, nil
}

func (server *Server) removeWorker(connection *peer) {
	server.mu.Lock()
	defer server.mu.Unlock()
	for id, worker := range server.workers {
		if worker.peer == connection {
			if reply := server.pending[worker.job]; reply != nil {
				select {
				case reply <- ToolResult{Error: "execution worker disconnected; outcome unknown"}:
				default:
				}
			}
			delete(server.workers, id)
		}
	}
}

func (server *Server) workerResult(connection *peer, job string, result ToolResult) (any, error) {
	server.mu.Lock()
	defer server.mu.Unlock()
	for _, worker := range server.workers {
		if worker.peer == connection && worker.job == job && job != "" {
			reply := server.pending[job]
			if reply != nil {
				select {
				case reply <- result:
					return map[string]bool{"received": true}, nil
				default:
				}
			}
		}
	}
	return nil, errors.New("unknown or already completed execution")
}

func (server *Server) execute(ctx context.Context, connection *peer, session Session, command []string) (ToolResult, error) {
	if len(command) == 0 || len(command) > 128 {
		return ToolResult{}, errors.New("explicit remote command required")
	}
	workspace, err := server.authorize(connection, session.Workspace)
	if err != nil {
		return ToolResult{}, err
	}
	lock := server.workspaceLock(workspace.ID)
	lock.Lock()
	files, _, err := manifest(server.Store.WorkPath(workspace.ID))
	lock.Unlock()
	if err != nil {
		return ToolResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	deadline, _ := ctx.Deadline()
	job := ToolJob{randomToken(), session.ID, command, files, deadline}
	reply := make(chan ToolResult, 1)
	server.mu.Lock()
	worker := server.workers[workspace.ID]
	if worker == nil {
		server.mu.Unlock()
		if _, err = server.Store.AppendEvent(session, "tool.request", map[string]any{"job": job.ID, "command": command, "provider": "runta"}); err != nil {
			return ToolResult{}, err
		}
		result, err := server.executeCloud(ctx, workspace, job)
		if err != nil {
			result.Error = err.Error()
		}
		return server.applyToolResult(connection, session, workspace, files, job.ID, result)
	}
	if worker.job != "" {
		server.mu.Unlock()
		return ToolResult{}, errors.New("no available execution worker; no local fallback")
	}
	worker.job = job.ID
	server.pending[job.ID] = reply
	server.mu.Unlock()
	defer func() {
		server.mu.Lock()
		delete(server.pending, job.ID)
		if worker.job == job.ID {
			worker.job = ""
		}
		server.mu.Unlock()
	}()
	if _, err = server.authorize(worker.peer, workspace.ID); err != nil {
		return ToolResult{}, err
	}
	if _, err = server.Store.AppendEvent(session, "tool.request", map[string]any{"job": job.ID, "command": command, "worker": worker.name}); err != nil {
		return ToolResult{}, err
	}
	if err = worker.peer.send(Message{Version: 1, Type: "worker.execute", Session: session.ID, Workspace: workspace.ID, Data: payload(job)}); err != nil {
		return ToolResult{}, err
	}
	var result ToolResult
	select {
	case result = <-reply:
	case <-connection.done:
		return ToolResult{}, errors.New("requesting client disconnected; remote outcome unknown")
	case <-ctx.Done():
		return ToolResult{}, errors.New("execution timed out; remote outcome unknown")
	}
	if _, err = server.authorize(connection, workspace.ID); err != nil {
		return ToolResult{}, err
	}
	if _, err = server.authorize(worker.peer, workspace.ID); err != nil {
		return ToolResult{}, err
	}
	return server.applyToolResult(connection, session, workspace, files, job.ID, result)
}

func (server *Server) applyToolResult(connection *peer, session Session, workspace Workspace, files []FileInfo, job string, result ToolResult) (ToolResult, error) {
	if _, err := server.authorize(connection, workspace.ID); err != nil {
		return ToolResult{}, err
	}
	lock := server.workspaceLock(workspace.ID)
	lock.Lock()
	defer lock.Unlock()
	current, _, err := manifest(server.Store.WorkPath(workspace.ID))
	if err != nil {
		return ToolResult{}, err
	}
	if string(payload(current)) != string(payload(files)) {
		result.Error = "workspace changed during execution; remote changes were not applied"
	}
	if result.Error == "" {
		for _, change := range result.Changes {
			if err = writeFile(server.Store.WorkPath(workspace.ID), workspace.Quota, change); err != nil {
				result.Error = "applying remote changes failed: " + err.Error()
				break
			}
		}
	}
	if _, err = server.Store.AppendEvent(session, "tool.result", map[string]any{"job": job, "result": result}); err != nil {
		return ToolResult{}, err
	}
	result.Changes = nil
	return result, nil
}

type limitedOutput struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (output *limitedOutput) Write(data []byte) (int, error) {
	output.mu.Lock()
	defer output.mu.Unlock()
	count := len(data)
	remaining := (64 << 10) - output.data.Len()
	if remaining > 0 {
		if len(data) > remaining {
			data = data[:remaining]
		}
		output.data.Write(data)
	}
	return count, nil
}

func RunWorker(ctx context.Context, client *Client, name, directory string) error {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	if err := client.Call(ctx, "worker.attach", "", map[string]string{"name": name}, nil); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case message, open := <-client.Events():
			if !open {
				return errors.New("worker connection closed")
			}
			if message.Type != "worker.execute" {
				continue
			}
			var job ToolJob
			if err := json.Unmarshal(message.Data, &job); err != nil {
				return err
			}
			result := runJob(ctx, client, directory, job)
			if err := client.Call(ctx, "worker.result", "", map[string]any{"job": job.ID, "result": result}, nil); err != nil {
				return err
			}
		}
	}
}

type jobFileClient interface {
	Call(context.Context, string, string, any, any) error
}

func runJob(parent context.Context, client jobFileClient, directory string, job ToolJob) ToolResult {
	ctx, cancel := context.WithDeadline(parent, job.Deadline)
	defer cancel()
	root, err := os.MkdirTemp(directory, "job-")
	if err != nil {
		return ToolResult{Error: err.Error()}
	}
	defer os.RemoveAll(root)
	base := map[string]FileInfo{}
	for _, entry := range job.Files {
		if err = safeRelative(entry.Path); err != nil {
			return ToolResult{Error: err.Error()}
		}
		if entry.Size > MaxFileBytes {
			return ToolResult{Error: fmt.Sprintf("file exceeds initial worker transfer limit: %s", entry.Path)}
		}
		var response struct {
			Data []byte `json:"data"`
		}
		if err = client.Call(ctx, "files.read", "", map[string]any{"path": entry.Path, "limit": MaxFileBytes}, &response); err != nil {
			return ToolResult{Error: err.Error()}
		}
		if digest(response.Data) != entry.Hash {
			return ToolResult{Error: "workspace changed during transfer"}
		}
		filename := filepath.Join(root, filepath.FromSlash(entry.Path))
		if err = os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			return ToolResult{Error: err.Error()}
		}
		if err = os.WriteFile(filename, response.Data, os.FileMode(entry.Mode&0777)); err != nil {
			return ToolResult{Error: err.Error()}
		}
		base[entry.Path] = entry
	}
	if len(job.Command) == 0 {
		return ToolResult{Error: "empty command"}
	}
	command := exec.CommandContext(ctx, job.Command[0], job.Command[1:]...)
	command.Dir = root
	command.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin:/opt/homebrew/bin", "HOME=" + root, "TMPDIR=" + root, "FENNEC_TEST_MODE=1"}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		if command.Process != nil {
			return syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	command.WaitDelay = 2 * time.Second
	output := &limitedOutput{}
	command.Stdout = output
	command.Stderr = output
	err = command.Run()
	if command.Process != nil {
		syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
	}
	result := ToolResult{Output: output.data.String()}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			result.Exit = exit.ExitCode()
		} else {
			result.Error = err.Error()
		}
	}
	if ctx.Err() != nil {
		return ToolResult{Output: result.Output, Error: "remote execution deadline exceeded"}
	}
	after, _, err := manifest(root)
	if err != nil {
		return ToolResult{Output: result.Output, Error: err.Error()}
	}
	var transferred int
	for _, entry := range after {
		previous := base[entry.Path]
		delete(base, entry.Path)
		if previous.Hash == entry.Hash {
			continue
		}
		if entry.Size > MaxFileBytes {
			return ToolResult{Output: result.Output, Error: "result file exceeds transfer limit"}
		}
		data, err := readFile(root, entry.Path, 0, MaxFileBytes)
		if err != nil {
			return ToolResult{Error: err.Error()}
		}
		transferred += len(data)
		if transferred > MaxFileBytes {
			return ToolResult{Output: result.Output, Error: "tool result exceeds transfer limit"}
		}
		result.Changes = append(result.Changes, FileWrite{Path: entry.Path, Data: data, Base: previous.Hash, Mode: entry.Mode})
	}
	for name, previous := range base {
		result.Changes = append(result.Changes, FileWrite{Path: name, Base: previous.Hash, Delete: true})
	}
	return result
}
