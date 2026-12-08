package fenbase

import (
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/ssh"
	"io"
	"os"
	"path/filepath"
	"sync"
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
	decoder := json.NewDecoder(io.LimitReader(input, 12<<20))
	if err := decoder.Decode(&envelope); err != nil {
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
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if envelope.Job.Control {
		if closer, ok := input.(io.Closer); ok {
			defer closer.Close()
		}
		go func() { var control json.RawMessage; _ = decoder.Decode(&control); cancel() }()
	}
	encoder := json.NewEncoder(output)
	var encoding sync.Mutex
	result := runJob(ctx, localJobFiles(envelope.Files), directory, envelope.Job, func(data []byte, stderr bool) {
		encoding.Lock()
		defer encoding.Unlock()
		if envelope.Job.Stream {
			_ = encoder.Encode(executionPacket{Output: data, Stderr: stderr})
		}
	})
	if envelope.Job.Stream {
		return encoder.Encode(executionPacket{Result: &result})
	}
	return encoder.Encode(result)
}

func (server *Server) executeCloud(ctx context.Context, workspace Workspace, job ToolJob) (ToolResult, error) {
	if machine, ok := server.Store.Snapshot().Machines[workspace.ID]; ok {
		lock := server.workspaceLock("paired-job-" + workspace.ID)
		lock.Lock()
		defer lock.Unlock()
		return server.executePaired(ctx, workspace, job, machine)
	}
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
	client, err := server.cloudClient()
	if err != nil {
		return ToolResult{}, err
	}
	connection, err := client.ConnectOwned(ctx, selected.Runtime, filepath.Join(server.Store.Directory, "machines", selected.ID))
	if err != nil {
		return ToolResult{}, err
	}
	defer connection.Close()
	if err = ensureWorker(connection, selected.ID); err != nil {
		return ToolResult{}, err
	}
	return server.executeSSH(ctx, workspace, job, connection, "'/tmp/fenbase-"+selected.ID+"/fenbase' execute-job")
}

func (server *Server) executeSSH(ctx context.Context, workspace Workspace, job ToolJob, connection *ssh.Client, command string) (ToolResult, error) {
	if err := ctx.Err(); err != nil {
		return ToolResult{}, err
	}
	stop := context.AfterFunc(ctx, func() { connection.Close() })
	defer stop()
	job.Control = true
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
	session, err := connection.NewSession()
	if err != nil {
		return ToolResult{}, err
	}
	defer session.Close()
	input, err := session.StdinPipe()
	if err != nil {
		return ToolResult{}, err
	}
	defer input.Close()
	output, err := session.StdoutPipe()
	if err != nil {
		return ToolResult{}, err
	}
	if err := server.submitExecution(job.ID); err != nil {
		return ToolResult{}, err
	}
	if err = session.Start(command); err != nil {
		return ToolResult{}, err
	}
	if err = json.NewEncoder(input).Encode(envelope); err != nil {
		return ToolResult{}, err
	}
	var result ToolResult
	decoder := json.NewDecoder(io.LimitReader(output, 12<<20))
	if job.Stream {
		for {
			var packet executionPacket
			if err := decoder.Decode(&packet); err != nil {
				return ToolResult{}, err
			}
			if packet.Result != nil {
				result = *packet.Result
				break
			}
			if err := server.executionOutput(job.ID, packet.Output, packet.Stderr); err != nil {
				return ToolResult{}, err
			}
		}
	} else if err = decoder.Decode(&result); err != nil {
		return ToolResult{}, err
	}
	if err = session.Wait(); err != nil {
		return ToolResult{}, err
	}
	return result, nil
}
