package fenbase

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/builddispatch"
	"fennec/internal/placement"
	"fennec/internal/tailnet"
	"fmt"
	"time"
)

var buildMethods = []string{"build.plan", "build.dispatch", "build.stats", "worker.metrics"}

func (server *Server) updateWorkerMetrics(connection *peer, workspace Workspace, osName string, metrics *tailnet.Metrics) (any, error) {
	server.mu.Lock()
	defer server.mu.Unlock()
	worker := server.workers[workspace.ID]
	if worker == nil || worker.peer != connection {
		return nil, errors.New("connection is not the workspace execution worker")
	}
	if osName != "" {
		worker.os = osName
	} else if metrics != nil {
		worker.os = placement.OSOf(metrics)
	}
	worker.metrics = metrics
	return map[string]bool{"ok": true}, nil
}

func (server *Server) buildCandidates(workspace Workspace) []placement.Worker {
	candidates := []placement.Worker{}
	server.mu.Lock()
	worker := server.workers[workspace.ID]
	if worker != nil {
		active := 0
		if worker.job != "" {
			active = 1
		}
		osName := worker.os
		if osName == "" && worker.metrics != nil {
			osName = placement.OSOf(worker.metrics)
		}
		candidates = append(candidates, placement.Worker{
			Alias:   worker.name,
			Name:    worker.name,
			OS:      osName,
			Primary: true,
			Metrics: worker.metrics,
			Online:  true,
			Active:  active,
		})
	}
	server.mu.Unlock()

	snapshot := server.Store.Snapshot()
	if machine, ok := snapshot.Machines[workspace.ID]; ok {
		active := 0
		server.jobsMu.Lock()
		for _, job := range server.jobs {
			if job.record.Workspace == workspace.ID {
				active++
			}
		}
		server.jobsMu.Unlock()
		osName := machine.OS
		if osName == "" && machine.Metrics != nil {
			osName = placement.OSOf(machine.Metrics)
		}
		candidates = append(candidates, placement.Worker{
			ID:      machine.Device,
			Alias:   machine.Alias,
			Name:    machine.Alias,
			OS:      osName,
			Metrics: machine.Metrics,
			Online:  true,
			Active:  active,
		})
	}

	for _, lease := range snapshot.Leases {
		if lease.Workspace != workspace.ID || lease.Provider != "runta" || lease.State != "ready" || !time.Now().Before(lease.Expires) {
			continue
		}
		active := 0
		server.jobsMu.Lock()
		for _, job := range server.jobs {
			if job.record.Workspace == workspace.ID {
				active++
			}
		}
		server.jobsMu.Unlock()
		candidates = append(candidates, placement.Worker{
			ID:     lease.ID,
			Alias:  "runta:" + lease.ID,
			Name:   "runta-" + lease.ID,
			OS:     placement.PlatformLinux,
			Online: true,
			Active: active,
			Metrics: &tailnet.Metrics{
				OSName:     "Linux",
				CPUCount:   4,
				MemTotal:   8 << 30,
				MemUsed:    1 << 30,
				CPUPercent: 10,
				Load1:      0.2,
			},
		})
	}
	return candidates
}

func planWorkspaceBuild(workers []placement.Worker, platform, prefer, explicitWorker string, reserve bool) (placement.Plan, []placement.Worker, error) {
	if platform == "" {
		platform = placement.PlatformLinux
	}
	switch platform {
	case placement.PlatformAny, placement.PlatformLinux, placement.PlatformMacOS:
	default:
		return placement.Plan{}, nil, errors.New("platform must be linux, macos or any")
	}
	if reserve && explicitWorker == "" {
		return placement.Plan{}, nil, errors.New("reserve requires an explicit worker")
	}
	if explicitWorker != "" {
		var selected []placement.Worker
		for _, w := range workers {
			if w.Alias == explicitWorker {
				selected = append(selected, w)
			}
		}
		if len(selected) == 0 {
			return placement.Plan{}, nil, fmt.Errorf("worker %q is not configured or online", explicitWorker)
		}
		workers = selected
	}
	need := placement.Need{Platform: platform, Prefer: prefer}
	// Central Fenbase server never executes builds locally, so cloud metrics/OS are empty.
	plan := placement.Decide(nil, "", workers, need)
	if explicitWorker != "" && (plan.Destination == placement.Cloud || plan.Destination == placement.Unavailable) {
		plan.Destination = placement.Deferred
		plan.Reason = placement.ReasonWorkersBusy
	}
	if reserve && plan.Destination == placement.Deferred {
		for _, w := range placement.Rank(workers, "") {
			if w.Alias != explicitWorker || !placement.ReservedRoom(w) {
				continue
			}
			plan = placement.Plan{
				Destination: w.Alias,
				Reason:      placement.ReasonReserved,
				Order:       []placement.Worker{w},
			}
			break
		}
	}
	return plan, placement.Rank(workers, prefer), nil
}

func (server *Server) buildOperation(connection *peer, workspace Workspace, message Message) (any, error) {
	if _, err := server.authorize(connection, workspace.ID); err != nil {
		return nil, err
	}
	service, err := server.service(connection.user.ID, workspace.ID)
	if err != nil {
		return nil, err
	}
	var input struct {
		Platform  string   `json:"platform"`
		Prefer    string   `json:"prefer"`
		Worker    string   `json:"worker"`
		Reserve   bool     `json:"reserve"`
		Command   []string `json:"command"`
		Operation string   `json:"operation_id"`
		Since     string   `json:"since"`
	}
	if len(message.Data) > 0 {
		if err := json.Unmarshal(message.Data, &input); err != nil {
			return nil, err
		}
	}
	switch message.Type {
	case "build.plan":
		candidates := server.buildCandidates(workspace)
		plan, ranked, err := planWorkspaceBuild(candidates, input.Platform, input.Prefer, input.Worker, input.Reserve)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"plan":      plan,
			"workers":   ranked,
			"deferred":  plan.Destination == placement.Deferred,
			"exit_code": map[bool]int{true: builddispatch.ExitDeferred, false: 0}[plan.Destination == placement.Deferred],
		}, nil

	case "build.dispatch":
		if len(input.Command) == 0 || len(input.Command) > 128 {
			return nil, errors.New("explicit remote build command required")
		}
		if input.Operation == "" {
			return nil, errors.New("operation_id required for build dispatch")
		}
		session, exists := server.Store.Snapshot().Sessions[message.Session]
		if !exists || session.Workspace != workspace.ID || session.Owner != connection.user.ID {
			return nil, errors.New("session owner required for build dispatch")
		}
		begin := time.Now().UTC()
		candidates := server.buildCandidates(workspace)
		plan, ranked, err := planWorkspaceBuild(candidates, input.Platform, input.Prefer, input.Worker, input.Reserve)
		if err != nil {
			return nil, err
		}
		record := placement.Record{
			At:          begin,
			Kind:        "command",
			Session:     session.ID,
			Platform:    input.Platform,
			Destination: plan.Destination,
			Reason:      plan.Reason,
			Workers:     ranked,
		}
		if plan.Destination == placement.Deferred {
			record.ExitCode = builddispatch.ExitDeferred
			record.Failed = true
			record.DurationMS = time.Since(begin).Milliseconds()
			_ = placement.Append(service.Scope.Home, record)
			return map[string]any{
				"deferred":  true,
				"exit_code": builddispatch.ExitDeferred,
				"plan":      plan,
			}, nil
		}
		if plan.Destination == placement.Unavailable || plan.Destination == placement.Cloud {
			record.ExitCode = 1
			record.Failed = true
			record.DurationMS = time.Since(begin).Milliseconds()
			_ = placement.Append(service.Scope.Home, record)
			return nil, fmt.Errorf("no online worker computer runs %s commands", input.Platform)
		}
		command := input.Command
		if plan.Reason == placement.ReasonReserved {
			command = append([]string{"env", "FENNEC_BUILD_ADMISSION=reserved"}, command...)
		}
		result, execErr := server.executeOperation(context.Background(), connection, session, command, input.Operation)
		record.Started = true
		record.ExitCode = result.Exit
		record.Failed = execErr != nil || result.Exit != 0 || result.Error != ""
		record.DurationMS = time.Since(begin).Milliseconds()
		_ = placement.Append(service.Scope.Home, record)
		if execErr != nil {
			return nil, execErr
		}
		return map[string]any{
			"plan":   plan,
			"result": result,
		}, nil

	case "build.stats":
		window := 24 * time.Hour
		if input.Since != "" {
			parsed, err := time.ParseDuration(input.Since)
			if err != nil || parsed <= 0 {
				return nil, errors.New("invalid since duration")
			}
			window = parsed
		}
		records, err := placement.Read(service.Scope.Home, time.Now().Add(-window))
		if err != nil {
			return nil, err
		}
		return placement.Stats(records), nil

	default:
		return nil, errors.New("unknown build operation")
	}
}
