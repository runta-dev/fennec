package fenbase

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

type jobEnvelope struct {
	Job   ToolJob           `json:"job"`
	Files map[string][]byte `json:"files"`
}

type localJobFiles map[string][]byte

func (files localJobFiles) Call(ctx context.Context, operation, session string, input, output any) error {
	request, _ := input.(map[string]any)
	name, _ := request["path"].(string)
	data, ok := files[name]
	if !ok {
		return errors.New("snapshot file missing")
	}
	return json.Unmarshal(payload(map[string]any{"data": data}), output)
}

func ExecuteJob(input io.Reader, output io.Writer) error {
	var envelope jobEnvelope
	if err := json.NewDecoder(io.LimitReader(input, 12<<20)).Decode(&envelope); err != nil {
		return err
	}
	if envelope.Job.Deadline.IsZero() || envelope.Job.Deadline.After(time.Now().Add(10*time.Minute)) {
		return errors.New("invalid execution deadline")
	}
	directory, err := os.MkdirTemp("", "fenbase-execution-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	result := runJob(context.Background(), localJobFiles(envelope.Files), directory, envelope.Job)
	return json.NewEncoder(output).Encode(result)
}

func (server *Server) executeCloud(ctx context.Context, workspace Workspace, job ToolJob) (ToolResult, error) {
	var selected Lease
	for _, lease := range server.Store.Snapshot().Leases {
		if lease.Workspace == workspace.ID && lease.Provider == "runta" && lease.State == "ready" && time.Now().Before(lease.Expires) {
			selected = lease
			break
		}
	}
	if selected.ID == "" {
		return ToolResult{}, errors.New("no ready cloud lease or connected execution endpoint")
	}
	lock := server.workspaceLock("cloud-job-" + selected.ID)
	lock.Lock()
	defer lock.Unlock()
	current := server.Store.Snapshot().Leases[selected.ID]
	if current.State != "ready" || time.Now().After(current.Expires) {
		return ToolResult{}, errors.New("cloud lease expired")
	}
	envelope := jobEnvelope{Job: job, Files: map[string][]byte{}}
	var total int
	for _, entry := range job.Files {
		data, err := readFile(server.Store.WorkPath(workspace.ID), entry.Path, 0, MaxFileBytes)
		if err != nil {
			return ToolResult{}, err
		}
		if digest(data) != entry.Hash {
			return ToolResult{}, errors.New("workspace changed during cloud transfer")
		}
		total += len(data)
		if total > MaxFileBytes {
			return ToolResult{}, errors.New("cloud snapshot exceeds initial 8 MiB transfer limit")
		}
		envelope.Files[entry.Path] = data
	}
	client, err := server.cloudClient()
	if err != nil {
		return ToolResult{}, err
	}
	connection, err := client.ConnectOwned(ctx, selected.Runtime, filepath.Join(server.Store.Directory, "machines", selected.ID))
	if err != nil {
		return ToolResult{}, err
	}
	defer connection.Close()
	session, err := connection.NewSession()
	if err != nil {
		return ToolResult{}, err
	}
	defer session.Close()
	input, err := session.StdinPipe()
	if err != nil {
		return ToolResult{}, err
	}
	output, err := session.StdoutPipe()
	if err != nil {
		return ToolResult{}, err
	}
	if err = session.Start("'/tmp/fenbase-" + selected.ID + "/fenbase' execute-job"); err != nil {
		return ToolResult{}, err
	}
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-ctx.Done():
			connection.Close()
		case <-finished:
		}
	}()
	if err = json.NewEncoder(input).Encode(envelope); err != nil {
		return ToolResult{}, err
	}
	input.Close()
	var result ToolResult
	if err = json.NewDecoder(io.LimitReader(output, 12<<20)).Decode(&result); err != nil {
		return ToolResult{}, err
	}
	if err = session.Wait(); err != nil {
		return ToolResult{}, err
	}
	return result, nil
}
