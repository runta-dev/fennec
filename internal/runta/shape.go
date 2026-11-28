package runta

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Shape is the size of the Fennec cloud computer: what it holds when idle
// (requests) and what it can burst to (limits).
type Shape struct {
	VCPUs        uint32
	MaxVCPUs     uint32
	MemoryMiB    uint64
	MaxMemoryMiB uint64
	DiskGiB      uint32
}

// StarterShape is the default Fennec machine; the Starter plan's monthly hours
// cover it at its limits for a whole month.
var StarterShape = Shape{
	VCPUs:        SharedRuntimeVCPUs,
	MaxVCPUs:     SharedRuntimeMaxVCPUs,
	MemoryMiB:    SharedRuntimeBaselineMemoryMiB,
	MaxMemoryMiB: SharedRuntimeMaxMemoryMiB,
	DiskGiB:      SharedRuntimeDiskGiB,
}

// ProShape is the Pro plan machine: 8 vCPU and 16 GiB held, bursting to
// 16 vCPU and 32 GiB, with 200 GiB of disk.
var ProShape = Shape{VCPUs: 8, MaxVCPUs: 16, MemoryMiB: 16384, MaxMemoryMiB: 32768, DiskGiB: 200}

// ShapeForPlan returns the machine a plan pays for ("pro", "starter", or ""
// without a plan).
func ShapeForPlan(plan string) Shape {
	if plan == "pro" {
		return ProShape
	}
	return StarterShape
}

// HasShape reports whether r has the vCPU and memory of s. Disk is not
// compared: it only grows, and only when SetShape changes the size.
func HasShape(r Runtime, s Shape) bool {
	if r.Resources == nil {
		return false
	}
	q, l := r.Resources.Requests, r.Resources.Limits
	return q.VCPUs == s.VCPUs && l.VCPUs == s.MaxVCPUs && q.Memory == s.MemoryMiB &&
		l.Memory == s.MaxMemoryMiB
}

// SetShape configures r as s. Runta applies new vCPU, memory and disk limits
// to the guest at its next start, so the caller restarts the machine to use
// them. The disk keeps its current size when that is larger than s.DiskGiB.
// When Runta refuses the disk change, the vCPU and memory change is sent
// without it, so a disk limit never blocks the plan's compute size.
func (c *Client) SetShape(ctx context.Context, r Runtime, s Shape) (Runtime, error) {
	if r.ID == "" || r.Resources == nil {
		return Runtime{}, fmt.Errorf("runtime resources unavailable")
	}
	disk := s.DiskGiB
	if r.Resources.Requests.DiskGiB > disk {
		disk = r.Resources.Requests.DiskGiB
	}
	requests := map[string]any{"vcpus": s.VCPUs, "memory_mib": s.MemoryMiB}
	if disk != r.Resources.Requests.DiskGiB {
		requests["disk_gib"] = disk
	}
	body := map[string]any{"resources": map[string]any{
		"requests": requests,
		"limits":   map[string]any{"vcpus": s.MaxVCPUs, "memory_mib": s.MaxMemoryMiB},
	}}
	var updated struct {
		Data Runtime `json:"data"`
	}
	path := fmt.Sprintf("/v2/runtimes/%s?expected_revision=%d", url.PathEscape(r.ID), r.Revision)
	err := c.request(ctx, http.MethodPatch, path, body, "", &updated)
	if err != nil && requests["disk_gib"] != nil {
		delete(requests, "disk_gib")
		err = c.request(ctx, http.MethodPatch, path, body, "", &updated)
	}
	if err != nil {
		return Runtime{}, err
	}
	if updated.Data.ID != r.ID {
		return Runtime{}, fmt.Errorf("runtime resize returned another runtime")
	}
	return updated.Data, nil
}

// Stop shuts the runtime down gracefully and waits until it is stopped.
func (c *Client) Stop(ctx context.Context, id string) error {
	r, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := c.request(ctx, http.MethodPost, fmt.Sprintf("/v2/runtimes/%s/stop?expected_revision=%d", url.PathEscape(id), r.Revision), nil, "", nil); err != nil {
		return err
	}
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		r, err := c.Get(ctx, id)
		if err != nil {
			return err
		}
		switch r.Status {
		// Fennec's connection may start the runtime again as soon as it sees
		// it stopped; a runtime already starting again was stopped too.
		case "shutdown", "stopped", "starting", "provisioning":
			return nil
		case "deleted", "deleting", "failed", "error", "crashed":
			return fmt.Errorf("runtime %s while stopping", r.Status)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
