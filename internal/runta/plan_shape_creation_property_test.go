package runta

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"fennec/internal/proptest"
)

// A new shared runtime is requested at the size it is created for: the first
// creation request carries the whole shape and every older-API fallback keeps
// its memory and, when it sizes the disk at all, its disk.
func TestPropertySharedCreateIntentsUseTheRequestedShape(t *testing.T) {
	proptest.Run(t, 100, func(t *testing.T, r *rand.Rand) {
		create := proptest.Pick(r, Shape{}, StarterShape, ProShape, LegacyShape, Shape{
			VCPUs: uint32(1 + r.Intn(8)), MaxVCPUs: uint32(8 + r.Intn(9)), MemoryMiB: uint64(1024 * (1 + r.Intn(16))),
			MaxMemoryMiB: uint64(1024 * (16 + r.Intn(16))), DiskGiB: uint32(20 + r.Intn(200)),
		})
		want := create
		if want == (Shape{}) {
			want = LegacyShape
		}
		var mu sync.Mutex
		var sent []RuntimeResources
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
			switch {
			case request.URL.Path == "/v2/me":
				fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
			case request.Method == http.MethodGet:
				fmt.Fprint(w, `{"data":[]}`)
			default:
				var body struct {
					Resources RuntimeResources `json:"resources"`
				}
				json.NewDecoder(request.Body).Decode(&body)
				mu.Lock()
				sent = append(sent, body.Resources)
				mu.Unlock()
				w.WriteHeader(http.StatusUnprocessableEntity)
				fmt.Fprint(w, `{"error":{"code":"invalid_argument","message":"unknown field"}}`)
			}
		}))
		defer server.Close()
		(&Client{Endpoint: server.URL, CreateShape: create}).EnsureShared(context.Background())
		mu.Lock()
		defer mu.Unlock()
		if len(sent) == 0 {
			t.Fatalf("shape %+v: no creation request", create)
		}
		first := sent[0]
		if got := (Shape{first.Requests.VCPUs, first.Limits.VCPUs, first.Requests.Memory, first.Limits.Memory, first.Requests.DiskGiB}); got != want {
			t.Fatalf("shape %+v: first request asks for %+v", create, got)
		}
		for i, body := range sent {
			if body.Requests.Memory != want.MemoryMiB || body.Limits.Memory != want.MaxMemoryMiB || body.Requests.DiskGiB != 0 && body.Requests.DiskGiB != want.DiskGiB {
				t.Fatalf("shape %+v: request %d asks for %+v", create, i, body)
			}
		}
	})
}

// A runtime already at a plan's size is never resized back to the legacy
// memory shape: Runta receives no resize and the runtime keeps its size.
func TestPropertyPlanSizedRuntimeIsNotReconciled(t *testing.T) {
	proptest.Run(t, 100, func(t *testing.T, r *rand.Rand) {
		shape := proptest.Pick(r, StarterShape, ProShape)
		runtime := Runtime{
			ID: "rt-" + proptest.Word(r, 8), Revision: uint64(r.Intn(4)), Owner: "mine",
			Status:      proptest.Pick(r, "running", "stopped", "starting"),
			Environment: map[string]string{"FENNEC_PURPOSE": "shared-v1"}, Resources: &RuntimeResources{},
		}
		runtime.Resources.Requests.VCPUs, runtime.Resources.Limits.VCPUs = shape.VCPUs, shape.MaxVCPUs
		runtime.Resources.Requests.Memory, runtime.Resources.Limits.Memory = shape.MemoryMiB, shape.MaxMemoryMiB
		runtime.Resources.Requests.DiskGiB = shape.DiskGiB
		var resizes atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
			switch {
			case request.URL.Path == "/v2/me":
				fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
			case request.URL.Path == "/v2/runtimes":
				json.NewEncoder(w).Encode(map[string]any{"data": []Runtime{runtime}})
			case request.Method == http.MethodGet:
				json.NewEncoder(w).Encode(map[string]any{"data": runtime})
			default:
				resizes.Add(1)
				w.WriteHeader(http.StatusConflict)
			}
		}))
		defer server.Close()
		got, err := (&Client{Endpoint: server.URL}).EnsureShared(context.Background())
		if err != nil || resizes.Load() != 0 || !HasShape(got, shape) {
			t.Fatalf("%+v: runtime %+v, error %v, %d resize requests", shape, got.Resources, err, resizes.Load())
		}
	})
}
