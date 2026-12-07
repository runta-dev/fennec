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
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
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
	httpServer := httptest.NewUnstartedServer(nil)
	server := fenbase.NewServer(store, fenbase.Config{Listen: httpServer.Listener.Addr().String(), InsecureLoopback: true, HBA: []fenbase.HBARule{{CIDR: "127.0.0.0/8", User: "*", Workspace: "*", Method: "scram-sha-256"}}, Harnesses: map[string]fenbase.HarnessConfig{def.ID: profile}})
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
	if os.Getenv("FENBASE_BENCH_TOOLS") == "1" {
		worker, failure := fenbase.Dial(ctx, uri)
		if failure != nil {
			report.Error = failure.Error()
			return report
		}
		defer worker.Close()
		go fenbase.RunWorker(ctx, worker, "mock-worker", filepath.Join(directory, "worker"))
	}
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
					if os.Getenv("FENBASE_BENCH_TOOLS") == "1" {
						started := time.Now()
						if err = client.Call(ctx, "compute.acquire", "", map[string]string{"provider": "connected"}, nil); err != nil {
							report.Error = err.Error()
							return report
						}
						report.LeaseMS = float64(time.Since(started).Microseconds()) / 1000
					}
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
				completed := native["method"] == "turn/completed" || native["type"] == "result" || native["type"] == "agent_end"
				if id, ok := native["id"].(string); ok && strings.HasPrefix(id, "turn-") && (def.Protocol == "acp" || def.Protocol == "grok") && native["result"] != nil {
					completed = true
				}
				if def.Protocol == "zcode" && strings.Contains(entry.Line, `"reason":"prompt_completed"`) {
					completed = true
				}
				if sawMarker && completed {
					if os.Getenv("FENBASE_BENCH_TOOLS") == "1" {
						data, failure := os.ReadFile(filepath.Join(store.WorkPath(workspace.ID), "remote-proof.txt"))
						if failure != nil || string(data) != "FENBASE_REMOTE_OK" {
							report.Stop = "remote-tool-unverified"
							report.Error = fmt.Sprintf("remote workspace result missing: %v", failure)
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
