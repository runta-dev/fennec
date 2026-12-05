package fennecmobile

import (
	"encoding/json"
	"sort"

	"fennec/internal/cloudops"
	"fennec/internal/tailnet"
)

// WorkerComputer is one computer added to the cloud computer's tailnet as a
// worker, as the iPhone shows it. Adding, removing and choosing the primary
// worker stay on the Mac.
type WorkerComputer struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	OS      string `json:"os,omitempty"`
	Online  bool   `json:"online"`
	Primary bool   `json:"primary,omitempty"`
	// InUse names the requests whose builds or tests run there now.
	InUse []string `json:"in_use,omitempty"`
	// Error is the last sign-in's problem (tailnet.ErrAuthFailed and so on).
	Error   string           `json:"error,omitempty"`
	Metrics *tailnet.Metrics `json:"metrics,omitempty"`
}

// WorkerComputersState is the cloud computer's worker computers. Running is
// false while its Tailscale is not signed in; then there are none to show.
type WorkerComputersState struct {
	Running bool             `json:"running"`
	Workers []WorkerComputer `json:"workers"`
}

// WorkerComputers returns WorkerComputersState as JSON. Without probe it
// answers at once from Tailscale's own state; with probe the cloud computer
// first signs in to each online worker, so CPU, memory and disk are filled in.
func (s *Sessions) WorkerComputers(probe bool) (out0 string, err error) {
	defer func() { err = classify(err) }()
	raw, err := s.read(cloudops.TailnetStatusScript(probe))
	if err != nil {
		return "", err
	}
	var status tailnet.Status
	if err := json.Unmarshal(raw, &status); err != nil {
		return "", err
	}
	data, err := json.Marshal(workerComputers(status))
	return string(data), err
}

// workerComputers keeps the tailnet devices that were added as workers,
// primary first, then online ones, then by name.
func workerComputers(status tailnet.Status) WorkerComputersState {
	state := WorkerComputersState{Running: status.State == "running", Workers: []WorkerComputer{}}
	if !state.Running {
		return state
	}
	for _, device := range status.Devices {
		computer := device.Computer
		if computer == nil || computer.Alias == "" {
			continue
		}
		worker := WorkerComputer{
			ID:      device.ID,
			Name:    device.Name,
			OS:      device.OS,
			Online:  device.Online,
			Primary: status.Primary != "" && status.Primary == device.ID,
			InUse:   computer.InUse,
			Error:   computer.Error,
		}
		if device.Online && computer.Error == "" {
			worker.Metrics = computer.Metrics
		}
		if worker.Name == "" {
			worker.Name = computer.Name
		}
		state.Workers = append(state.Workers, worker)
	}
	sort.SliceStable(state.Workers, func(i, j int) bool {
		a, b := state.Workers[i], state.Workers[j]
		if a.Primary != b.Primary {
			return a.Primary
		}
		if a.Online != b.Online {
			return a.Online
		}
		return a.Name < b.Name
	})
	return state
}
