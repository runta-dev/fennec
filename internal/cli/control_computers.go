package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/runta"
	"fennec/internal/sshcarrier"
)

type cloudComputersBackend interface {
	CurrentUser(ctx context.Context) (string, error)
	ListFennec(ctx context.Context) (string, []runta.Runtime, error)
	Get(ctx context.Context, id string) (runta.Runtime, error)
	CreateIsolated(ctx context.Context, name string) (runta.Runtime, error)
	DeleteOwned(ctx context.Context, id, owner string, revision uint64) error
}

type cloudComputerItem struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Status       string `json:"status"`
	Active       bool   `json:"active"`
	Primary      bool   `json:"primary"`
	CanDelete    bool   `json:"can_delete"`
	VCPUs        uint32 `json:"vcpus,omitempty"`
	MemoryMaxMiB uint64 `json:"memory_max_mib,omitempty"`
	DiskGiB      uint32 `json:"disk_gib,omitempty"`
}

type cloudComputersControl struct {
	home       string
	services   *daemonServices
	controller *controlplane.Controller
	backend    func(token string) cloudComputersBackend

	actions      sync.Mutex
	mu           sync.Mutex
	creating     bool
	creatingName string
	deletingID   string
}

func installCloudComputers(home string, s *daemonServices, c *controlplane.Controller, backend func(string) cloudComputersBackend) *cloudComputersControl {
	if backend == nil {
		backend = func(token string) cloudComputersBackend {
			client := runta.NewClient(home, token)
			client.ResolveCreateShape = client.CurrentPlanShape
			return client
		}
	}
	h := &cloudComputersControl{home: home, services: s, controller: c, backend: backend}
	c.Additional["cloud.computers.list"] = h.list
	c.Additional["cloud.computers.create"] = h.create
	c.Additional["cloud.computers.select"] = h.selectComputer
	c.Additional["cloud.computers.delete"] = h.deleteComputer
	return h
}

func (h *cloudComputersControl) session() (context.Context, cloudComputersBackend, uint64, error) {
	lifecycle, principal, epoch, ok := h.controller.Account.Session()
	if !ok {
		return nil, nil, 0, &control.Fault{Code: "login_required", Message: "Sign in to manage cloud computers"}
	}
	token, isRunta := principal.RuntaToken()
	if !isRunta {
		return nil, nil, 0, &control.Fault{Code: "runta_account_required", Message: "Your own server manages this cloud computer"}
	}
	return lifecycle, h.backend(token), epoch, nil
}

func (h *cloudComputersControl) activeRuntimeID(owner string, epoch uint64) string {
	if selected := runta.LoadSelectedRuntime(h.home, owner); selected != "" {
		return selected
	}
	if h.services != nil {
		h.services.mu.Lock()
		id := ""
		if h.services.epoch == epoch && h.services.user == owner {
			id = h.services.config.RuntimeID
		}
		h.services.mu.Unlock()
		if id != "" {
			return id
		}
	}
	return ""
}

func (h *cloudComputersControl) teardownActive(ctx context.Context, owner string, epoch uint64) error {
	if h.services == nil {
		return nil
	}
	h.services.mu.Lock()
	prevID := ""
	if h.services.epoch == epoch && h.services.user == owner {
		prevID = h.services.config.RuntimeID
	}
	h.services.mu.Unlock()
	if prevID != "" {
		if err := h.services.quiesceCloud(ctx, owner, prevID, epoch); err != nil {
			return err
		}
	}
	h.services.boardScopes.clear(h.home)
	_ = sshcarrier.Revoke(h.home)
	return nil
}

func (h *cloudComputersControl) list(ctx context.Context, _ json.RawMessage) (any, error) {
	lifecycle, api, epoch, err := h.session()
	if err != nil {
		return nil, err
	}
	owner, runtimes, err := api.ListFennec(ctx)
	if err != nil {
		return nil, err
	}
	if lifecycle.Err() != nil {
		return nil, &control.Fault{Code: "account_changed", Message: "Account changed"}
	}
	activeID := h.activeRuntimeID(owner, epoch)
	if activeID == "" {
		for _, rt := range runtimes {
			if rt.Environment["FENNEC_PURPOSE"] == runta.PurposeShared {
				activeID = rt.ID
				break
			}
		}
	}
	items := make([]cloudComputerItem, 0, len(runtimes))
	for _, rt := range runtimes {
		primary := rt.Environment["FENNEC_PURPOSE"] == runta.PurposeShared
		name := strings.TrimSpace(rt.Name)
		if name == "" {
			name = "Fennec"
		}
		item := cloudComputerItem{
			ID:        rt.ID,
			Name:      name,
			Status:    rt.Status,
			Active:    rt.ID == activeID,
			Primary:   primary,
			CanDelete: rt.Environment["FENNEC_PURPOSE"] == runta.PurposeIsolated,
		}
		if rt.Resources != nil {
			if rt.Resources.Current.VCPUs > 0 {
				item.VCPUs = rt.Resources.Current.VCPUs
			} else if rt.Resources.Limits.VCPUs > 0 {
				item.VCPUs = rt.Resources.Limits.VCPUs
			} else {
				item.VCPUs = rt.Resources.Requests.VCPUs
			}
			if rt.Resources.Limits.Memory > 0 {
				item.MemoryMaxMiB = rt.Resources.Limits.Memory
			} else {
				item.MemoryMaxMiB = rt.Resources.Requests.Memory
			}
			item.DiskGiB = rt.Resources.Requests.DiskGiB
		}
		items = append(items, item)
	}
	h.mu.Lock()
	creating, creatingName, deletingID := h.creating, h.creatingName, h.deletingID
	h.mu.Unlock()
	return map[string]any{
		"computers":     items,
		"active_id":     activeID,
		"creating":      creating,
		"creating_name": creatingName,
		"deleting_id":   deletingID,
	}, nil
}

func (h *cloudComputersControl) create(ctx context.Context, raw json.RawMessage) (any, error) {
	var request struct {
		Name      string `json:"name"`
		Confirmed bool   `json:"confirmed"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &request) != nil {
		return nil, &control.Fault{Code: "invalid_params", Message: "Invalid request"}
	}
	if !request.Confirmed {
		return nil, &control.Fault{Code: "confirmation_required", Message: "Confirm creating a new cloud computer"}
	}
	h.actions.Lock()
	defer h.actions.Unlock()
	lifecycle, api, epoch, err := h.session()
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(request.Name)
	h.mu.Lock()
	h.creating = true
	h.creatingName = name
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.creating = false
		h.creatingName = ""
		h.mu.Unlock()
	}()
	rt, err := api.CreateIsolated(ctx, name)
	if err != nil {
		if runta.BillingRestricted(err) {
			return nil, &control.Fault{Code: "billing_restricted", Message: "Choose a plan or add credits to create a cloud computer"}
		}
		return nil, &control.Fault{Code: "create_failed", Message: "Could not create the cloud computer"}
	}
	if lifecycle.Err() != nil {
		return nil, &control.Fault{Code: "account_changed", Message: "Account changed"}
	}
	if err := runta.SaveSelectedRuntime(h.home, rt.Owner, rt.ID); err != nil {
		return nil, err
	}
	if err := h.controller.SwitchRuntime(ctx, epoch, func(teardownCtx context.Context) error {
		return h.teardownActive(teardownCtx, rt.Owner, epoch)
	}); err != nil {
		return nil, err
	}
	return map[string]any{
		"id":     rt.ID,
		"name":   rt.Name,
		"status": rt.Status,
	}, nil
}

func (h *cloudComputersControl) selectComputer(ctx context.Context, raw json.RawMessage) (any, error) {
	var request struct {
		RuntimeID string `json:"runtime_id"`
	}
	if json.Unmarshal(raw, &request) != nil || strings.TrimSpace(request.RuntimeID) == "" {
		return nil, &control.Fault{Code: "invalid_params", Message: "Cloud computer required"}
	}
	h.actions.Lock()
	defer h.actions.Unlock()
	lifecycle, api, epoch, err := h.session()
	if err != nil {
		return nil, err
	}
	owner, err := api.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	rt, err := api.Get(ctx, request.RuntimeID)
	if err != nil {
		return nil, &control.Fault{Code: "not_found", Message: "Cloud computer not found"}
	}
	if rt.Owner != owner || !runta.IsFennecRuntime(rt) || rt.Status == "deleted" || rt.Status == "deleting" {
		return nil, &control.Fault{Code: "invalid_target", Message: "Cloud computer is unavailable"}
	}
	if lifecycle.Err() != nil {
		return nil, &control.Fault{Code: "account_changed", Message: "Account changed"}
	}
	saveID := rt.ID
	if rt.Environment["FENNEC_PURPOSE"] == runta.PurposeShared {
		saveID = ""
	}
	if err := runta.SaveSelectedRuntime(h.home, owner, saveID); err != nil {
		return nil, err
	}
	if err := h.controller.SwitchRuntime(ctx, epoch, func(teardownCtx context.Context) error {
		return h.teardownActive(teardownCtx, owner, epoch)
	}); err != nil {
		return nil, err
	}
	return map[string]any{"active_id": rt.ID}, nil
}

func (h *cloudComputersControl) deleteComputer(ctx context.Context, raw json.RawMessage) (any, error) {
	var request struct {
		RuntimeID string `json:"runtime_id"`
		Confirmed bool   `json:"confirmed"`
	}
	if json.Unmarshal(raw, &request) != nil || strings.TrimSpace(request.RuntimeID) == "" {
		return nil, &control.Fault{Code: "invalid_params", Message: "Cloud computer required"}
	}
	if !request.Confirmed {
		return nil, &control.Fault{Code: "confirmation_required", Message: "Confirm deleting this cloud computer"}
	}
	h.actions.Lock()
	defer h.actions.Unlock()
	lifecycle, api, epoch, err := h.session()
	if err != nil {
		return nil, err
	}
	owner, err := api.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}
	rt, err := api.Get(ctx, request.RuntimeID)
	if err != nil {
		return nil, &control.Fault{Code: "not_found", Message: "Cloud computer not found"}
	}
	if rt.Owner != owner || rt.Environment["FENNEC_PURPOSE"] != runta.PurposeIsolated {
		return nil, &control.Fault{Code: "cannot_delete_primary", Message: "Only independent cloud computers can be deleted here"}
	}
	if lifecycle.Err() != nil {
		return nil, &control.Fault{Code: "account_changed", Message: "Account changed"}
	}
	h.mu.Lock()
	h.deletingID = rt.ID
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.deletingID = ""
		h.mu.Unlock()
	}()
	wasActive := h.activeRuntimeID(owner, epoch) == rt.ID
	if wasActive {
		if err := runta.SaveSelectedRuntime(h.home, owner, ""); err != nil {
			return nil, err
		}
		if err := h.teardownActive(ctx, owner, epoch); err != nil {
			return nil, fmt.Errorf("stopping active cloud computer: %w", err)
		}
	}
	if err := api.DeleteOwned(ctx, rt.ID, owner, rt.Revision); err != nil {
		return nil, &control.Fault{Code: "delete_failed", Message: "Could not delete the cloud computer"}
	}
	if wasActive && lifecycle.Err() == nil {
		_ = h.controller.SwitchRuntime(ctx, epoch, nil)
	}
	return map[string]any{"deleted": true, "runtime_id": rt.ID}, nil
}
