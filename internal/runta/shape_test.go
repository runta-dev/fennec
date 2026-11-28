package runta

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func shapedRuntime(s Shape, disk uint32) Runtime {
	r := Runtime{ID: "rt", Revision: 7, Resources: &RuntimeResources{}}
	r.Resources.Requests.VCPUs, r.Resources.Limits.VCPUs = s.VCPUs, s.MaxVCPUs
	r.Resources.Requests.Memory, r.Resources.Limits.Memory = s.MemoryMiB, s.MaxMemoryMiB
	r.Resources.Requests.DiskGiB = disk
	return r
}

func TestShapeForPlanAndMatching(t *testing.T) {
	if ShapeForPlan("pro") != ProShape || ShapeForPlan("starter") != StarterShape || ShapeForPlan("") != StarterShape {
		t.Fatal("plan shapes")
	}
	if !HasShape(shapedRuntime(ProShape, 200), ProShape) || HasShape(shapedRuntime(StarterShape, 100), ProShape) {
		t.Fatal("pro matching")
	}
	// Disk is not compared.
	if !HasShape(shapedRuntime(StarterShape, 200), StarterShape) || !HasShape(shapedRuntime(ProShape, 100), ProShape) {
		t.Fatal("disk must not affect matching")
	}
	if HasShape(Runtime{}, StarterShape) {
		t.Fatal("missing resources must not match")
	}
}

func TestSetShapeKeepsTheLargerDisk(t *testing.T) {
	var body map[string]map[string]map[string]float64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/v2/runtimes/rt" || r.URL.Query().Get("expected_revision") != "7" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Error(err)
		}
		fmt.Fprint(w, `{"data":{"id":"rt"}}`)
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL, Token: "secret"}
	if _, err := c.SetShape(context.Background(), shapedRuntime(ProShape, 200), StarterShape); err != nil {
		t.Fatal(err)
	}
	requests, limits := body["resources"]["requests"], body["resources"]["limits"]
	if _, sent := requests["disk_gib"]; sent || requests["vcpus"] != 2 || requests["memory_mib"] != 4096 || limits["vcpus"] != 8 || limits["memory_mib"] != 16384 {
		t.Fatalf("body %+v", body)
	}
}

func TestSetShapeRetriesWithoutARefusedDisk(t *testing.T) {
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(raw))
		if len(bodies) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"code":"invalid_argument","message":"disk cannot change"}}`)
			return
		}
		fmt.Fprint(w, `{"data":{"id":"rt"}}`)
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL, Token: "secret"}
	if _, err := c.SetShape(context.Background(), shapedRuntime(StarterShape, 100), ProShape); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 || !strings.Contains(bodies[0], `"disk_gib":200`) || strings.Contains(bodies[1], "disk_gib") || !strings.Contains(bodies[1], `"vcpus":16`) {
		t.Fatalf("bodies %q", bodies)
	}
}

func TestStopAcceptsARuntimeAlreadyStartingAgain(t *testing.T) {
	polls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			fmt.Fprint(w, `{"data":{}}`)
		default:
			polls++
			status := "running"
			if polls > 1 {
				status = "starting"
			}
			fmt.Fprintf(w, `{"data":{"id":"rt","revision":3,"status":%q}}`, status)
		}
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL, Token: "secret"}
	if err := c.Stop(context.Background(), "rt"); err != nil {
		t.Fatal(err)
	}
}

func TestCreateIntentsUseThePlanShape(t *testing.T) {
	resources := func(intent map[string]any) (map[string]any, map[string]any) {
		r := intent["resources"].(map[string]any)
		return r["requests"].(map[string]any), r["limits"].(map[string]any)
	}
	requests, limits := resources(sharedCreateIntents(ProShape)[0])
	if requests["vcpus"] != 8 || requests["memory_mib"] != uint64(16384) || requests["disk_gib"] != uint32(200) ||
		limits["vcpus"] != uint32(16) || limits["memory_mib"] != uint64(32768) {
		t.Fatalf("pro intent %v %v", requests, limits)
	}
	requests, limits = resources(sharedCreateIntents(Shape{})[0])
	if requests["vcpus"] != 2 || limits["vcpus"] != uint32(8) || requests["disk_gib"] != uint32(100) {
		t.Fatalf("default intent %v %v", requests, limits)
	}
}
