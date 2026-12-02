package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	"fennec/internal/account"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/runta"
)

type fakeComputersBackend struct {
	owner     string
	runtimes  map[string]runta.Runtime
	createErr error
	deleted   []string
}

func (f *fakeComputersBackend) CurrentUser(context.Context) (string, error) {
	return f.owner, nil
}

func (f *fakeComputersBackend) ListFennec(context.Context) (string, []runta.Runtime, error) {
	var out []runta.Runtime
	for _, r := range f.runtimes {
		if r.Environment["FENNEC_PURPOSE"] == runta.PurposeShared {
			out = append([]runta.Runtime{r}, out...)
		} else {
			out = append(out, r)
		}
	}
	return f.owner, out, nil
}

func (f *fakeComputersBackend) Get(_ context.Context, id string) (runta.Runtime, error) {
	r, ok := f.runtimes[id]
	if !ok {
		return runta.Runtime{}, &runta.APIError{Status: http.StatusNotFound, Code: "not_found"}
	}
	return r, nil
}

func (f *fakeComputersBackend) CreateIsolated(_ context.Context, name string) (runta.Runtime, error) {
	if f.createErr != nil {
		return runta.Runtime{}, f.createErr
	}
	if name == "" {
		name = "Fennec"
	}
	rt := runta.Runtime{
		ID:          "iso-new",
		Name:        name,
		Owner:       f.owner,
		Status:      "running",
		Revision:    1,
		Environment: map[string]string{"FENNEC_PURPOSE": runta.PurposeIsolated},
	}
	f.runtimes[rt.ID] = rt
	return rt, nil
}

func (f *fakeComputersBackend) DeleteOwned(_ context.Context, id, owner string, revision uint64) error {
	rt, ok := f.runtimes[id]
	if !ok || rt.Owner != owner || rt.Revision != revision {
		return errors.New("mismatch")
	}
	delete(f.runtimes, id)
	f.deleted = append(f.deleted, id)
	return nil
}

func TestCloudComputersLifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	home := t.TempDir()
	mgr := account.New(ctx, serviceCredentials{}, "")
	if err := mgr.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	ctrl := &controlplane.Controller{
		Account:    mgr,
		Additional: map[string]control.Handler{},
		Prepare: func(context.Context, account.Principal, io.Writer) error {
			return nil
		},
	}
	backend := &fakeComputersBackend{
		owner: "owner-1",
		runtimes: map[string]runta.Runtime{
			"shared-1": {
				ID:          "shared-1",
				Name:        "Fennec",
				Owner:       "owner-1",
				Status:      "running",
				Revision:    2,
				Environment: map[string]string{"FENNEC_PURPOSE": runta.PurposeShared},
			},
		},
	}
	installCloudComputers(home, nil, ctrl, func(string) cloudComputersBackend { return backend })

	// Create without confirmation is rejected.
	if _, err := ctrl.Additional["cloud.computers.create"](ctx, json.RawMessage(`{"name":"QA"}`)); err == nil {
		t.Fatalf("expected confirmation_required error")
	}

	// Billing restriction maps cleanly to billing_restricted fault.
	backend.createErr = &runta.APIError{Status: http.StatusPaymentRequired, Code: "billing_restricted"}
	if _, err := ctrl.Additional["cloud.computers.create"](ctx, json.RawMessage(`{"name":"QA","confirmed":true}`)); err == nil {
		t.Fatalf("expected billing_restricted error")
	} else {
		var fault *control.Fault
		if !errors.As(err, &fault) || fault.Code != "billing_restricted" {
			t.Fatalf("expected billing_restricted fault, got %v", err)
		}
	}
	backend.createErr = nil

	// Confirmed creation creates isolated machine and selects it.
	if _, err := ctrl.Additional["cloud.computers.create"](ctx, json.RawMessage(`{"name":"QA","confirmed":true}`)); err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if got := runta.LoadSelectedRuntime(home, "owner-1"); got != "iso-new" {
		t.Fatalf("expected selected runtime iso-new, got %q", got)
	}

	// List shows both computers with iso-new active and deletable, shared-1 primary and protected.
	rawList, err := ctrl.Additional["cloud.computers.list"](ctx, nil)
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	listMap := rawList.(map[string]any)
	items := listMap["computers"].([]cloudComputerItem)
	if len(items) != 2 || !items[0].Primary || items[0].CanDelete || items[1].Primary || !items[1].CanDelete || !items[1].Active {
		t.Fatalf("unexpected list items: %+v", items)
	}

	// Switching back to primary clears the isolated selection.
	if _, err := ctrl.Additional["cloud.computers.select"](ctx, json.RawMessage(`{"runtime_id":"shared-1"}`)); err != nil {
		t.Fatalf("select shared-1 failed: %v", err)
	}
	if got := runta.LoadSelectedRuntime(home, "owner-1"); got != "" {
		t.Fatalf("expected empty selection for primary, got %q", got)
	}

	// Deleting primary is refused.
	if _, err := ctrl.Additional["cloud.computers.delete"](ctx, json.RawMessage(`{"runtime_id":"shared-1","confirmed":true}`)); err == nil {
		t.Fatalf("expected refusal when deleting primary computer")
	}

	// Deleting isolated computer succeeds.
	if _, err := ctrl.Additional["cloud.computers.delete"](ctx, json.RawMessage(`{"runtime_id":"iso-new","confirmed":true}`)); err != nil {
		t.Fatalf("delete iso-new failed: %v", err)
	}
	if len(backend.deleted) != 1 || backend.deleted[0] != "iso-new" {
		t.Fatalf("expected iso-new deleted, got %v", backend.deleted)
	}
}
