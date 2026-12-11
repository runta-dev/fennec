package runta

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fennec/internal/telemetry"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestSharedRuntimeOwnershipAndPagination(t *testing.T) {
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("missing authorization")
		}
		switch r.URL.Path {
		case "/v2/me":
			fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
		case "/v2/runtimes":
			if r.Method == "POST" {
				posts++
				t.Error("must reuse owned runtime")
			}
			if r.URL.Query().Get("after") == "" {
				fmt.Fprint(w, `{"data":[{"id":"other","owner_user_id":"other","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}}],"pagination":{"has_more":true,"next_cursor":"next"}}`)
			} else {
				fmt.Fprint(w, `{"data":[{"id":"ours","owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}}],"pagination":{"has_more":false}}`)
			}
		}
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL, Token: "secret"}
	r, err := c.EnsureShared(context.Background())
	if err != nil || r.ID != "ours" || posts != 0 {
		t.Fatalf("%+v %v", r, err)
	}
}
func TestCreateStableIdempotency(t *testing.T) {
	var keys []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/me" {
			fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
			return
		}
		if r.Method == "GET" {
			fmt.Fprint(w, `{"data":[],"pagination":{"has_more":false}}`)
			return
		}
		var body struct {
			Resources struct {
				Requests struct {
					VCPUs   int `json:"vcpus"`
					Memory  int `json:"memory_mib"`
					DiskGiB int `json:"disk_gib"`
				} `json:"requests"`
				Limits struct {
					VCPUs  int `json:"vcpus"`
					Memory int `json:"memory_mib"`
				} `json:"limits"`
			} `json:"resources"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body.Resources.Requests.VCPUs != 2 || body.Resources.Limits.VCPUs != 8 || body.Resources.Requests.Memory != 4096 || body.Resources.Limits.Memory != 16384 || body.Resources.Requests.DiskGiB != SharedRuntimeDiskGiB {
			t.Errorf("wrong default resources: %+v", body.Resources)
		}
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		fmt.Fprint(w, `{"data":{"id":"shared","owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"},"resources":{"current":{"memory_mib":4096,"observed_disk_gib":16},"requests":{"vcpus":2,"memory_mib":4096,"disk_gib":16},"limits":{"memory_mib":16384}}}}`)
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL}
	for i := 0; i < 2; i++ {
		got, err := c.EnsureShared(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got.Resources == nil || got.Resources.Current.Memory != 4096 || got.Resources.Requests.Memory != 4096 || got.Resources.Limits.Memory != 16384 {
			t.Fatalf("unexpected decoded runtime resources: %+v", got.Resources)
		}
	}
	legacy := sha256.Sum256([]byte("fennec/shared-v1/mine"))
	if len(keys) > 0 && keys[0] == "fennec-"+hex.EncodeToString(legacy[:]) {
		t.Fatal("new shape reused old creation key")
	}
	fixed4gIntent, _ := json.Marshal(map[string]any{
		"name":                  "Fennec",
		"environment_variables": map[string]string{"FENNEC_PURPOSE": "shared-v1"},
		"resources": map[string]any{
			"requests": map[string]any{"vcpus": 2, "memory_mib": 4096},
			"limits":   map[string]any{"memory_mib": 4096},
		},
	})
	fixed4gDigest := sha256.Sum256(append([]byte("fennec/shared-v1/mine\x00"), fixed4gIntent...))
	if len(keys) > 0 && keys[0] == "fennec-"+hex.EncodeToString(fixed4gDigest[:]) {
		t.Fatal("autoscaling 4g-16g shape collided with fixed 4g idempotency key")
	}
	if len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] {
		t.Fatal(keys)
	}
}

// An API that predates dynamic vCPU rejects limits.vcpus; creation must fall
// back to a fixed 4 vCPU runtime instead of failing.
func TestCreateFallsBackWithoutDynamicVCPU(t *testing.T) {
	var keys []string
	var vcpuLimits []bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/me" {
			fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
			return
		}
		if r.Method == "GET" {
			fmt.Fprint(w, `{"data":[],"pagination":{"has_more":false}}`)
			return
		}
		var body struct {
			Resources struct {
				Requests map[string]any `json:"requests"`
				Limits   map[string]any `json:"limits"`
			} `json:"resources"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		_, hasLimit := body.Resources.Limits["vcpus"]
		vcpuLimits = append(vcpuLimits, hasLimit)
		if hasLimit {
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"error":{"code":"invalid_request","message":"unknown field vcpus"}}`)
			return
		}
		if body.Resources.Requests["vcpus"] != float64(4) || body.Resources.Requests["disk_gib"] != float64(50) || body.Resources.Limits["memory_mib"] != float64(16384) {
			t.Errorf("unexpected fallback resources: %+v", body.Resources)
		}
		fmt.Fprint(w, `{"data":{"id":"shared","owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"},"resources":{"current":{"vcpus":4,"memory_mib":4096,"observed_disk_gib":1},"requests":{"vcpus":4,"memory_mib":4096,"disk_gib":50},"limits":{"memory_mib":16384}}}}`)
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL}
	got, err := c.EnsureShared(context.Background())
	if err != nil || got.ID != "shared" || got.Resources.Requests.VCPUs != 4 {
		t.Fatalf("%+v %v", got, err)
	}
	if len(keys) != 2 || !vcpuLimits[0] || vcpuLimits[1] || keys[0] == keys[1] {
		t.Fatalf("expected dynamic attempt then fixed fallback with distinct keys: %v %v", vcpuLimits, keys)
	}
}

// Non-validation failures must not trigger a fallback POST.
func TestCreateDoesNotFallBackOnServerError(t *testing.T) {
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v2/me":
			fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
		case r.Method == "GET":
			fmt.Fprint(w, `{"data":[],"pagination":{"has_more":false}}`)
		default:
			posts++
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL}
	var apiError *APIError
	if _, err := c.EnsureShared(context.Background()); !errors.As(err, &apiError) || apiError.Status != http.StatusServiceUnavailable || posts != 1 {
		t.Fatalf("err=%v posts=%d", err, posts)
	}
}

func TestEnsureSharedReconciles2c16gOrFixed2c4gToDynamic4g16g(t *testing.T) {
	patches := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/v2/me":
			fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
		case r.Method == "GET" && r.URL.Path == "/v2/runtimes":
			fmt.Fprint(w, `{"data":[{"id":"rt-1","owner_user_id":"mine","revision":5,"status":"running","environment_variables":{"FENNEC_PURPOSE":"shared-v1"},"resources":{"current":{"memory_mib":16384,"observed_disk_gib":16},"requests":{"vcpus":2,"memory_mib":16384,"disk_gib":16},"limits":{"memory_mib":16384}}}],"pagination":{"has_more":false}}`)
		case r.Method == "PATCH" && r.URL.Path == "/v2/runtimes/rt-1":
			patches++
			if r.URL.Query().Get("expected_revision") != "5" {
				t.Fatalf("expected revision 5, got %s", r.URL.RawQuery)
			}
			var body struct {
				Resources struct {
					Requests struct {
						Memory uint64 `json:"memory_mib"`
					} `json:"requests"`
					Limits struct {
						Memory uint64 `json:"memory_mib"`
					} `json:"limits"`
				} `json:"resources"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.Resources.Requests.Memory != 4096 || body.Resources.Limits.Memory != 16384 {
				t.Fatalf("unexpected patch resources: %+v", body.Resources)
			}
			fmt.Fprint(w, `{"data":{"id":"rt-1","owner_user_id":"mine","revision":6,"status":"running","environment_variables":{"FENNEC_PURPOSE":"shared-v1"},"resources":{"current":{"memory_mib":4096,"observed_disk_gib":16},"requests":{"vcpus":2,"memory_mib":4096,"disk_gib":16},"limits":{"memory_mib":16384}}}}`)
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL}
	got, err := c.EnsureShared(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if patches != 1 || got.Resources == nil || got.Resources.Requests.Memory != 4096 || got.Resources.Limits.Memory != 16384 {
		t.Fatalf("expected 2c16g patched down to 2c(4g-16g), patches=%d got=%+v", patches, got.Resources)
	}
}
func TestReadyRequiresSSHAndHealthyRuntime(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		fmt.Fprintf(w, `{"data":{"id":"r","status":"running","ssh_enabled":%t,"degraded":false}}`, calls > 1)
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL, PollInterval: time.Millisecond}
	if err := c.WaitReady(context.Background(), "r", nil); err != nil || calls != 2 {
		t.Fatalf("%d %v", calls, err)
	}
}

// readyServer answers each runtime read with the next status, repeating the
// last one, and counts reads and writes.
func readyServer(t *testing.T, states ...string) (c Client, reads, writes *int) {
	t.Helper()
	reads, writes = new(int), new(int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			*writes++
			fmt.Fprint(w, `{"data":{}}`)
			return
		}
		state := states[min(*reads, len(states)-1)]
		*reads++
		fmt.Fprintf(w, `{"data":{"id":"r","revision":3,"ssh_enabled":true,%s}}`, state)
	}))
	t.Cleanup(server.Close)
	return Client{Endpoint: server.URL, PollInterval: time.Millisecond}, reads, writes
}

// FEN-1313: Runta accepts a start before the status moves, so the reads right
// after it can still say stopped. The wait goes on to ready without a second
// start.
func TestWaitReadyAfterStartToleratesStaleStopped(t *testing.T) {
	for _, stale := range []string{"stopped", "shutdown", "paused", "suspended"} {
		// Read 1 is Start's own; reads 2 and 3 are the stale status.
		c, reads, writes := readyServer(t, `"status":"`+stale+`"`, `"status":"`+stale+`"`, `"status":"`+stale+`"`, `"status":"starting"`, `"status":"running"`)
		if err := c.Start(context.Background(), "r"); err != nil {
			t.Fatal(stale, err)
		}
		var seen []string
		if err := c.WaitReadyAfterStart(context.Background(), "r", func(r Runtime) { seen = append(seen, r.Status) }); err != nil {
			t.Fatal(stale, err)
		}
		if want := []string{stale, stale, "starting", "running"}; fmt.Sprint(seen) != fmt.Sprint(want) {
			t.Fatalf("%s: saw %v", stale, seen)
		}
		if *reads != 5 || *writes != 1 {
			t.Fatalf("%s: %d reads, %d writes; the start must be sent once", stale, *reads, *writes)
		}
	}
}

// Real ends still fail at once, with or without a pending start: failed and
// deleted states, a billing hold, and a stop after the start took effect.
func TestWaitReadyFailsFastOnTerminalState(t *testing.T) {
	for _, tc := range []struct {
		name         string
		afterStart   bool
		states       []string
		reads        int
		status, kind string
		reason       string
		billing      bool
	}{
		{"stopped without start", false, []string{`"status":"stopped"`}, 1, "stopped", "unavailable", RuntimeReasonStopped, false},
		{"paused without resume", false, []string{`"status":"suspended"`}, 1, "suspended", "unavailable", RuntimeReasonPaused, false},
		{"failed", true, []string{`"status":"failed"`}, 1, "failed", "unavailable", RuntimeReasonFailed, false},
		{"crashed with code", true, []string{`"status":"crashed","error_code":"vmm_exit"`}, 1, "crashed", "unavailable", RuntimeReasonFailed, false},
		{"unavailable", false, []string{`"status":"unavailable"`}, 1, "unavailable", "unavailable", RuntimeReasonFailed, false},
		{"deleting", true, []string{`"status":"deleting"`}, 1, "deleting", "unavailable", RuntimeReasonDeleted, false},
		{"billing failed", true, []string{`"status":"failed","error_code":"balance_exhausted"`}, 1, "failed", "billing", RuntimeReasonBilling, true},
		{"billing stopped after start", true, []string{`"status":"stopped","error_code":"billing_restricted"`}, 1, "stopped", "billing", RuntimeReasonBilling, true},
		{"stale stopped then failed", true, []string{`"status":"stopped"`, `"status":"error"`}, 2, "error", "unavailable", RuntimeReasonFailed, false},
		{"stopped again after starting", true, []string{`"status":"stopped"`, `"status":"starting"`, `"status":"stopped"`}, 3, "stopped", "unavailable", RuntimeReasonStopped, false},
	} {
		c, reads, writes := readyServer(t, tc.states...)
		wait := c.WaitReady
		if tc.afterStart {
			wait = c.WaitReadyAfterStart
		}
		err := wait(context.Background(), "r", nil)
		var stateErr *RuntimeStateError
		var waitErr *ReadyWaitError
		if !errors.As(err, &stateErr) || !errors.As(err, &waitErr) {
			t.Fatalf("%s: error %v is not a runtime state error", tc.name, err)
		}
		if stateErr.Status != tc.status || stateErr.Reason != tc.reason || waitErr.Last == nil || waitErr.Last.Status != tc.status {
			t.Fatalf("%s: %+v, last %+v", tc.name, stateErr, waitErr.Last)
		}
		if got := telemetry.ErrorKind(&ResolveError{Phase: ResolveWaitReady, Err: err}); got != tc.kind {
			t.Fatalf("%s: telemetry kind %q, want %q", tc.name, got, tc.kind)
		}
		if BillingRestricted(err) != tc.billing {
			t.Fatalf("%s: billing restricted = %v", tc.name, !tc.billing)
		}
		if *reads != tc.reads || *writes != 0 {
			t.Fatalf("%s: %d reads, %d writes", tc.name, *reads, *writes)
		}
	}
}

// A start that never takes effect ends with the wait's own deadline, as a
// timeout that still names the stopped state.
func TestWaitReadyAfterStartKeepsDeadline(t *testing.T) {
	c, _, writes := readyServer(t, `"status":"stopped"`)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := c.WaitReadyAfterStart(ctx, "r", nil)
	var waitErr *ReadyWaitError
	if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &waitErr) || waitErr.Last == nil || waitErr.Last.Status != "stopped" {
		t.Fatalf("got %v", err)
	}
	if got := telemetry.ErrorKind(err); got != "timeout" || *writes != 0 {
		t.Fatalf("kind %q, %d writes", got, *writes)
	}
}

func TestSharedRuntimeRejectsAmbiguousOrMalformedCandidates(t *testing.T) {
	for _, body := range []string{
		`{"data":[{"id":"a","owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}},{"id":"b","owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}}]}`,
		`{"data":[{"owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}}]}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "POST" {
				t.Error("unexpected create")
			}
			if r.URL.Path == "/v2/me" {
				fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
			} else {
				fmt.Fprint(w, body)
			}
		}))
		c := Client{Endpoint: server.URL}
		if _, err := c.EnsureShared(context.Background()); err == nil {
			t.Error("invalid candidates accepted")
		}
		server.Close()
	}
}
func TestSharedRuntimeRejectsCreateWithoutPurpose(t *testing.T) {
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/me" {
			fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
			return
		}
		if r.Method == "GET" {
			fmt.Fprint(w, `{"data":[{"id":"unrelated","name":"Fennec","owner_user_id":"mine"}]}`)
			return
		}
		posts++
		fmt.Fprint(w, `{"data":{"id":"created","owner_user_id":"mine"}}`)
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL}
	if _, err := c.EnsureShared(context.Background()); err == nil || posts != 1 {
		t.Fatal("name-only reuse or unmarked create accepted", err, posts)
	}
}

func TestCreateVerifiesOmittedEnvironmentByReadback(t *testing.T) {
	reads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/me" {
			fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
			return
		}
		if r.URL.Path == "/v2/runtimes/created" {
			reads++
			fmt.Fprint(w, `{"data":{"id":"created","owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}}}`)
			return
		}
		if r.Method == "GET" {
			fmt.Fprint(w, `{"data":[]}`)
			return
		}
		fmt.Fprint(w, `{"data":{"id":"created","owner_user_id":"mine"}}`)
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL}
	runtime, err := c.EnsureShared(context.Background())
	if err != nil || runtime.ID != "created" || reads != 1 {
		t.Fatal(runtime, reads, err)
	}
}

func TestWrongRuntimeReadbackCannotStartOrReportReady(t *testing.T) {
	writes := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			writes++
		}
		fmt.Fprint(w, `{"data":{"id":"other","status":"running","ssh_enabled":true,"degraded":false,"revision":7}}`)
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL}
	if err := c.Start(context.Background(), "expected"); err == nil {
		t.Fatal("started mismatched runtime")
	}
	if err := c.Resume(context.Background(), "expected"); err == nil {
		t.Fatal("resumed mismatched runtime")
	}
	emitted := false
	if err := c.WaitReady(context.Background(), "expected", func(Runtime) { emitted = true }); err == nil || emitted {
		t.Fatal("reported mismatched runtime ready")
	}
	if writes != 0 {
		t.Fatal("mutated runtime despite invalid readback")
	}
}

func TestCreateConflictReconcilesWithoutSecondCreate(t *testing.T) {
	for _, tc := range []struct {
		name, items string
		want        bool
	}{
		{"same-owner", `[{"id":"existing","owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}}]`, true},
		{"other-owner", `[{"id":"existing","owner_user_id":"other","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}}]`, false},
		{"deleted", `[]`, false},
		{"ambiguous", `[{"id":"a","owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}},{"id":"b","owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			posts, lists := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v2/me" {
					fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
					return
				}
				if r.Method == "POST" {
					posts++
					w.WriteHeader(http.StatusConflict)
					return
				}
				lists++
				items := `[]`
				if lists > 1 {
					items = tc.items
				}
				fmt.Fprintf(w, `{"data":%s}`, items)
			}))
			defer server.Close()
			client := Client{Endpoint: server.URL}
			got, err := client.EnsureShared(context.Background())
			if (err == nil) != tc.want {
				t.Fatalf("runtime=%+v err=%v", got, err)
			}
			if tc.want && got.ID != "existing" {
				t.Fatal(got)
			}
			if posts != 1 || lists != 2 {
				t.Fatalf("posts=%d lists=%d", posts, lists)
			}
		})
	}
}

func TestSharedDeletionPolicyRunsBeforeCreation(t *testing.T) {
	var mutations atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			mutations.Add(1)
			t.Error("blocked cloud was mutated")
		}
		if r.URL.Path == "/v2/me" {
			fmt.Fprint(w, `{"data":{"user_id":"owner"}}`)
			return
		}
		fmt.Fprint(w, `{"data":[],"pagination":{"has_more":false}}`)
	}))
	defer server.Close()
	denied := fmt.Errorf("intentional cloud deletion")
	c := Client{Endpoint: server.URL, Token: "fixture", SharedAllowed: func(owner string) error {
		if owner != "owner" {
			t.Error("unverified owner")
		}
		return denied
	}}
	if _, err := c.EnsureShared(context.Background()); !errors.Is(err, denied) {
		t.Fatal(err)
	}
	if mutations.Load() != 0 {
		t.Fatal("cloud recreated after deletion")
	}
}

func TestRuntimeGoneOnlyOnAuthoritativeAnswers(t *testing.T) {
	// listed simulates the owner's runtime listing; "zombie" is a 404 on GET
	// that the listing still shows (API inconsistency during a deploy).
	me := "owner"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/me":
			fmt.Fprintf(w, `{"data":{"user_id":%q}}`, me)
		case "/v2/runtimes":
			fmt.Fprint(w, `{"data":[{"id":"zombie","status":"paused","owner_user_id":"owner"},{"id":"deleted","status":"deleted","owner_user_id":"owner"}],"pagination":{"has_more":false}}`)
		case "/v2/runtimes/missing", "/v2/runtimes/zombie":
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":{"code":"not_found","message":"runtime not found"},"request_id":"r"}`)
		case "/v2/runtimes/proxy404":
			// A CDN/proxy page or a route missing mid-deploy: not the API's answer.
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `<html>404 Not Found</html>`)
		case "/v2/runtimes/forbidden":
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"error":{"code":"forbidden"}}`)
		case "/v2/runtimes/deleted", "/v2/runtimes/deleting", "/v2/runtimes/running", "/v2/runtimes/failed",
			"/v2/runtimes/paused", "/v2/runtimes/stopped", "/v2/runtimes/suspended", "/v2/runtimes/provisioning":
			id := r.URL.Path[len("/v2/runtimes/"):]
			fmt.Fprintf(w, `{"data":{"id":%q,"status":%q}}`, id, id)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL}
	ctx := context.Background()
	for id, want := range map[string]bool{
		"missing": true, "deleted": true, "deleting": true,
		"running": false, "failed": false, "paused": false, "stopped": false, "suspended": false, "provisioning": false,
	} {
		if gone, err := c.RuntimeGone(ctx, "owner", id); err != nil || gone != want {
			t.Errorf("%s: gone=%v err=%v", id, gone, err)
		}
	}
	for _, id := range []string{"outage", "proxy404", "forbidden", "zombie"} {
		if gone, err := c.RuntimeGone(ctx, "owner", id); err == nil || gone {
			t.Errorf("%s must be unknown, not a deletion: gone=%v err=%v", id, gone, err)
		}
	}
	// A 404 seen through a token that now belongs to someone else says nothing
	// about the owner's machine.
	me = "someone-else"
	if gone, err := c.RuntimeGone(ctx, "owner", "missing"); err == nil || gone {
		t.Errorf("identity change must be unknown: gone=%v err=%v", gone, err)
	}
}

// A creation key replayed for a runtime deleted since must not hand the
// deleted runtime back as the shared computer.
func TestCreateReplayOfDeletedRuntimeUsesFreshKey(t *testing.T) {
	var keys []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v2/me":
			fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
		case r.Method == "GET":
			fmt.Fprint(w, `{"data":[],"pagination":{"has_more":false}}`)
		default:
			keys = append(keys, r.Header.Get("Idempotency-Key"))
			if len(keys) == 1 {
				fmt.Fprint(w, `{"data":{"id":"gone","status":"deleted","owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}}}`)
				return
			}
			fmt.Fprint(w, `{"data":{"id":"fresh","status":"provisioning","owner_user_id":"mine","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}}}`)
		}
	}))
	defer server.Close()
	c := Client{Endpoint: server.URL}
	got, err := c.EnsureShared(context.Background())
	if err != nil || got.ID != "fresh" {
		t.Fatalf("%+v %v", got, err)
	}
	if len(keys) != 2 || keys[0] == keys[1] {
		t.Fatalf("expected a second creation under a fresh key: %v", keys)
	}
}

func TestBillingRestricted(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{&APIError{Status: http.StatusPaymentRequired}, true},
		{fmt.Errorf("create: %w", &APIError{Status: http.StatusForbidden, Code: "balance_exhausted"}), true},
		{&APIError{Status: http.StatusServiceUnavailable}, false},
		{fmt.Errorf("billing_restricted: balance_exhausted"), true},
		{fmt.Errorf("runtime failed"), false},
	} {
		if got := BillingRestricted(tc.err); got != tc.want {
			t.Errorf("BillingRestricted(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
