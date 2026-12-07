package fenbase

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/localssh"
	"fennec/internal/tailnet"
)

type PairedMachine struct {
	User     string           `json:"user"`
	Epoch    uint64           `json:"epoch"`
	Device   string           `json:"device"`
	Alias    string           `json:"alias"`
	Revision string           `json:"revision"`
	OS       string           `json:"os,omitempty"`
	Metrics  *tailnet.Metrics `json:"metrics,omitempty"`
}

func (server *Server) machineOperation(connection *peer, workspace Workspace, message Message) (any, error) {
	if connection.user.ID != workspace.Owner {
		return nil, errors.New("workspace owner required")
	}
	service, err := server.service(connection.user.ID, workspace.ID)
	if err != nil {
		return nil, err
	}
	switch message.Type {
	case "machine.read":
		return server.Store.Snapshot().Machines[workspace.ID], nil
	case "machine.remove":
		err := server.Store.Update(func(state *State) error { delete(state.Machines, workspace.ID); return nil })
		if err == nil {
			server.cancelWorkspaceExecutions(workspace.ID)
		}
		return nil, err
	case "machine.enroll":
		var input localssh.LinkBootstrap
		if err := json.Unmarshal(message.Data, &input); err != nil {
			return nil, err
		}
		result, err := localssh.EnrollExistingRelay(context.Background(), service.Scope.Home, input)
		if err != nil {
			return nil, err
		}
		if !result.Ready {
			return nil, errors.New("pairing and resident relay must be installed in this user's workspace scope first")
		}
		machine := PairedMachine{User: connection.user.ID, Epoch: connection.epoch, Device: input.Device, Alias: input.Alias, Revision: randomToken()}
		err = server.Store.Update(func(state *State) error {
			if state.Machines == nil {
				state.Machines = map[string]PairedMachine{}
			}
			state.Machines[workspace.ID] = machine
			return nil
		})
		if err == nil {
			server.cancelWorkspaceExecutions(workspace.ID)
		}
		return machine, err
	}
	return nil, errors.New("unknown machine operation")
}

func (server *Server) executePaired(ctx context.Context, workspace Workspace, job ToolJob, machine PairedMachine) (ToolResult, error) {
	service, err := server.service(machine.User, workspace.ID)
	if err != nil {
		return ToolResult{}, err
	}
	state := server.Store.Snapshot()
	if state.Users[machine.User].Epoch != machine.Epoch || !canAccess(state.Users[machine.User], state.Workspaces[workspace.ID]) {
		return ToolResult{}, errors.New("machine enrollment revoked")
	}
	connection, err := localssh.DialPairedRelay(ctx, service.Scope.Home, machine.Device)
	if err != nil {
		return ToolResult{}, err
	}
	defer connection.Close()
	result, err := server.executeSSH(ctx, workspace, job, connection, "fenbase execute-job")
	current := server.Store.Snapshot().Machines[workspace.ID]
	if current.Revision != machine.Revision || current.User != machine.User || current.Epoch != machine.Epoch || current.Device != machine.Device || current.Alias != machine.Alias {
		return ToolResult{}, errors.New("machine enrollment changed during execution")
	}
	return result, err
}
