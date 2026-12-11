package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"fennec/fenbase"
	"fennec/fenbase/sshmachine"
)

func serverSmoke(def definition, maximum, budget int, capacity bool) (report result) {
	report = result{Harness: def.ID, Protocol: def.Protocol, Scope: "Fenbase SCRAM -> workspace -> confined harness -> mock-model turn -> durable streamed trajectory", Timestamp: time.Now().In(time.FixedZone("UTC+8", 8*3600)).Format(time.RFC3339)}
	report.Host, _ = os.Hostname()
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	report.Kernel = strings.TrimSpace(string(kernel))
	version, _ := exec.Command(def.Binary, "--version").CombinedOutput()
	report.Version = strings.TrimSpace(string(version))
	if capacity {
		report.Scope = "Fenbase API resident sessions with sequential completed mock turns; PSS includes supervisor, model fixture, confined hosts and their network helpers; not simultaneous inference throughput"
		report.BudgetMiB = budget
	}
	mock := newMockProvider()
	defer mock.server.Close()
	defer func() { report.MockRequests = mock.counts() }()
	directory, err := os.MkdirTemp("", "fenbase-server-probe-")
	if err != nil {
		report.Error = err.Error()
		return report
	}
	defer os.RemoveAll(directory)
	limit := 10 * time.Minute
	if value, err := time.ParseDuration(os.Getenv("FENBASE_BENCH_TIMEOUT")); err == nil {
		limit = value
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	profile, err := mockProfile(def, mock.server.URL)
	if err != nil {
		report.Error = err.Error()
		return report
	}
	store, err := fenbase.OpenStore(filepath.Join(directory, "data"))
	if err != nil {
		report.Error = err.Error()
		return report
	}
	defer store.Close()
	if err = store.AddUser("bench", "fenbase-mock-password", true); err != nil {
		report.Error = err.Error()
		return report
	}
	var user fenbase.User
	for _, candidate := range store.Snapshot().Users {
		user = candidate
	}
	workspace, err := store.CreateWorkspace(user, "bench")
	if err != nil {
		report.Error = err.Error()
		return report
	}
	mock.work = store.WorkPath(workspace.ID)
	var machine *sshmachine.Machine
	var hosts []fenbase.SSHHost
	var cloud fenbase.CloudConfig
	if os.Getenv("FENBASE_BENCH_MACHINE_PROVIDER") == "runta" {
		// A real cloud computer on the endpoint's (test) account, funded by
		// a token the caller passes in FENBASE_BENCH_RUNTA_TOKEN.
		cloud = fenbase.CloudConfig{Endpoint: os.Getenv("FENBASE_BENCH_RUNTA_ENDPOINT"), TokenEnv: "FENBASE_BENCH_RUNTA_TOKEN", MaxRuntimes: 1}
	} else if os.Getenv("FENBASE_BENCH_TOOLS") == "1" {
		if machine, err = sshmachine.Start(filepath.Join(directory, "machine")); err != nil {
			report.Error = err.Error()
			return report
		}
		defer machine.Close()
		hosts = []fenbase.SSHHost{{Name: "bench-machine", Address: machine.Address, User: machine.User, HostKey: machine.HostKey, IdentityFile: machine.IdentityFile, Workspaces: []string{"bench"}}}
	}
	httpServer := httptest.NewUnstartedServer(nil)
	server := fenbase.NewServer(store, fenbase.Config{SSHHosts: hosts, Cloud: cloud, Listen: httpServer.Listener.Addr().String(), InsecureLoopback: true, HBA: []fenbase.HBARule{{CIDR: "127.0.0.0/8", User: "*", Workspace: "*", Method: "scram-sha-256"}}, Harnesses: map[string]fenbase.HarnessConfig{def.ID: profile}})
	defer server.Close()
	httpServer.Config.Handler = server.Handler()
	httpServer.Start()
	defer httpServer.Close()
	uri, err := fenbase.ParseURI("fennec://bench:fenbase-mock-password@"+httpServer.Listener.Addr().String()+"/bench", true)
	if err != nil {
		report.Error = err.Error()
		return report
	}
	client, err := fenbase.Dial(ctx, uri)
	if err != nil {
		report.Error = err.Error()
		return report
	}
	defer client.Close()
	started := time.Now()
	processTree := []*process{{command: &exec.Cmd{Process: &os.Process{Pid: os.Getpid()}}}}
	baseline := resourceSample(processTree, 0, started)
sessions:
	for count := 1; count <= maximum; count++ {
		var session fenbase.Session
		if err = client.Call(ctx, "session.create", "", map[string]string{"harness": def.ID}, &session); err != nil {
			report.Error = err.Error()
			return report
		}
		if err = client.Call(ctx, "session.attach", session.ID, nil, nil); err != nil {
			report.Error = err.Error()
			return report
		}
		if err = client.Call(ctx, "session.start", session.ID, nil, nil); err != nil {
			report.Error = err.Error()
			return report
		}
		report.SessionIDs = append(report.SessionIDs, session.ID)
		inputSent := false
		sawMarker := false
		for {
			select {
			case <-ctx.Done():
				report.Stop = "server-timeout"
				report.Error = ctx.Err().Error()
				for _, id := range report.SessionIDs {
					events, _ := store.Events(fenbase.Session{ID: id, Workspace: workspace.ID}, 0, 1000)
					for _, entry := range events {
						if entry.Kind != "harness.output" || strings.Contains(string(entry.Data), "request_permission") || strings.Contains(string(entry.Data), "tool_call") {
							report.Error += "\n" + entry.Kind + " " + string(entry.Data)
						}
					}
				}
				return report
			case message, open := <-client.Events():
				if !open {
					report.Stop = "connection-closed"
					return report
				}
				var event fenbase.Event
				json.Unmarshal(message.Data, &event)
				if message.Session != session.ID {
					continue
				}
				if event.Kind == "session.ready" && !inputSent {
					inputSent = true
					if err = client.Call(ctx, "session.input", session.ID, map[string]string{"text": "Reply with the mock marker."}, nil); err != nil {
						report.Error = err.Error()
						return report
					}
				}
				if strings.Contains(string(event.Data), "FENBASE_MOCK_OK") {
					sawMarker = true
				}
				var entry struct {
					Line string `json:"line"`
				}
				json.Unmarshal(event.Data, &entry)
				var native map[string]any
				json.Unmarshal([]byte(entry.Line), &native)
				completed := event.Kind == "turn.completed" || native["method"] == "turn/completed" || native["type"] == "result" || native["type"] == "agent_end"
				if id, ok := native["id"].(string); ok && strings.HasPrefix(id, "turn-") && (def.Protocol == "acp" || def.Protocol == "grok") && native["result"] != nil {
					completed = true
				}
				if def.Protocol == "zcode" && strings.Contains(entry.Line, `"reason":"prompt_completed"`) {
					completed = true
				}
				if sawMarker && completed {
					if os.Getenv("FENBASE_BENCH_TOOLS") == "1" {
						if failure := verifyMachineFlow(store, session, workspace, machine, mock, &report); failure != "" {
							report.Stop = "agent-flow-unverified"
							report.Error = failure
							events, _ := store.Events(session, 0, 1000)
							if trace := os.Getenv("FENBASE_BENCH_TRACE"); trace != "" {
								data, _ := json.Marshal(events)
								os.WriteFile(filepath.Join(trace, def.ID+"-server.json"), data, 0600)
							}
							return report
						}
					}
					report.CompletedTurns++
					if capacity {
						value := resourceSample(processTree, count, started)
						value.CPUTicks -= baseline.CPUTicks
						value.ReadBytes -= baseline.ReadBytes
						value.WriteBytes -= baseline.WriteBytes
						report.Samples = append(report.Samples, value)
						if value.PSSKiB > int64(budget)*1024 {
							report.Stop = "memory-budget"
							return report
						}
						continue sessions
					}
					report.Stop = "server-turn-completed"
					return report
				}
				if event.Kind == "host.exit" || event.Kind == "session.error" {
					report.Stop = "server-harness-failed"
					report.Error = fmt.Sprintf("%s: %s", event.Kind, event.Data)
					events, _ := store.Events(session, 0, 1000)
					for _, entry := range events {
						if entry.Kind != "session.created" {
							report.Error += " " + string(entry.Data)
						}
					}
					return report
				}
			}
			_ = workspace
		}
	}
	report.Stop = "session-cap-lower-bound"
	return report
}

// verifyMachineFlow checks the scripted agent turn end to end: the native
// write landed in the workspace, the blocked command came back with Fenbase's
// guidance, the plain ssh command ran on the machine (and nothing came back
// into the workspace), and a cloud computer was released.
func verifyMachineFlow(store *fenbase.Store, session fenbase.Session, workspace fenbase.Workspace, machine *sshmachine.Machine, mock *mockProvider, report *result) string {
	work := store.WorkPath(workspace.ID)
	counts := mock.counts()
	flow := []string{}
	if data, err := os.ReadFile(filepath.Join(work, "native-proof.txt")); err != nil || string(data) != "FENBASE_NATIVE_WRITE_OK" {
		return fmt.Sprintf("native write did not reach the workspace: %v", err)
	} else if counts["step:shell_write"] > 0 {
		flow = append(flow, "write-with-shell")
	} else {
		flow = append(flow, "native-write")
	}
	if counts["step:blocked_command"] == 0 || counts["step:blocked_guidance_seen"] == 0 {
		return fmt.Sprintf("the blocked command's guidance never reached the agent (blocked=%d guidance=%d)", counts["step:blocked_command"], counts["step:blocked_guidance_seen"])
	}
	flow = append(flow, "python3-blocked-with-guidance")
	if counts["step:ssh"] == 0 || counts["step:ssh_output_seen"] == 0 {
		return fmt.Sprintf("ssh output never reached the agent (ssh=%d)", counts["step:ssh"])
	}
	if machine != nil {
		if data, err := os.ReadFile(filepath.Join(machine.Directory, "ssh-proof.txt")); err != nil || string(data) != "FENBASE_SSH_OK" {
			return fmt.Sprintf("ssh command did not run on the machine: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(work, "ssh-proof.txt")); err == nil {
		return "machine output leaked into the workspace"
	}
	events, _ := store.Events(session, 0, 1000)
	for _, event := range events {
		if strings.HasPrefix(event.Kind, "machine.") {
			report.MachineEvents = append(report.MachineEvents, map[string]any{"kind": event.Kind, "time": event.Time, "data": event.Data})
		}
	}
	if machine == nil {
		released := false
		for _, event := range events {
			if event.Kind == "machine.released" {
				released = true
			}
		}
		for _, lease := range store.Snapshot().Leases {
			if lease.Session == session.ID && lease.State != "released" {
				released = false
			}
			if lease.Session == session.ID {
				report.Leases = append(report.Leases, map[string]any{"lease": lease.ID, "provider": lease.Provider, "runtime": lease.Runtime, "state": lease.State, "created": lease.Created, "error": lease.Error})
			}
		}
		if !released {
			return "cloud computer was not released"
		}
		flow = append(flow, "fenbase machine new", "ssh", "fenbase machine rm")
	} else {
		flow = append(flow, "fenbase machine ls", "ssh")
	}
	report.Flow = strings.Join(flow, " -> ")
	return ""
}
