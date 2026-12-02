package cli

import (
	"encoding/json"
	"testing"

	"fennec/internal/runta"
)

func TestSessionsIdle(t *testing.T) {
	cases := map[string]bool{
		`{"loaded":true,"terminals":[]}`:                                                                     true,
		`{"loaded":true,"terminals":[{"status":"idle"},{"status":{"state":"error"}}]}`:                       true,
		`{"loaded":true,"terminals":[{"status":"working"}]}`:                                                 false,
		`{"loaded":true,"terminals":[{"status":{"state":"blocked"}}]}`:                                       false,
		`{"loaded":true,"terminals":[{"status":{"state":"done"},"records":{"bash-1":{"state":"working"}}}]}`: false,
		`{"loaded":true,"terminals":[{"status":{"state":"done"},"records":{"bash-1":{"state":"done"}}}]}`:    true,
		`{"loaded":true,"terminals":[{"foreground":{"argv":["-zsh"]}}]}`:                                     true,
		`{"loaded":true,"terminals":[{"foreground":{"argv":["make","build"]}}]}`:                             false,
		`{"loaded":false,"terminals":[]}`:                                                                    false,
		`not json`:                                                                                           false,
	}
	for raw, want := range cases {
		if got := sessionsIdle(json.RawMessage(raw)); got != want {
			t.Errorf("%s: got %v", raw, got)
		}
	}
}

func TestPlanShapeName(t *testing.T) {
	pro := runta.Runtime{Resources: &runta.RuntimeResources{}}
	pro.Resources.Requests.VCPUs, pro.Resources.Limits.VCPUs = 4, 8
	pro.Resources.Requests.Memory, pro.Resources.Limits.Memory = 8192, 16384
	pro.Resources.Requests.DiskGiB = 100
	legacy := runta.Runtime{Resources: &runta.RuntimeResources{}}
	legacy.Resources.Requests.VCPUs = 4
	if planShapeName("pro", legacy) != "pro" || planShapeName("starter", pro) != "starter" || planShapeName("", pro) != "legacy" {
		t.Fatal("managed shapes")
	}
	// Older machine shapes without Pro are left alone.
	if planShapeName("starter", legacy) != "starter" || planShapeName("", legacy) != "" {
		t.Fatal("legacy shapes must not be touched")
	}
}

func TestPlanShapeStateRoundTrip(t *testing.T) {
	home := t.TempDir()
	if state := loadPlanShape(home); state != (planShapeState{}) {
		t.Fatalf("empty state %+v", state)
	}
	want := planShapeState{RuntimeID: "rt", Shape: "pro", Pending: true}
	if err := savePlanShape(home, want); err != nil {
		t.Fatal(err)
	}
	if got := loadPlanShape(home); got != want {
		t.Fatalf("got %+v", got)
	}
}
