package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/commandstream"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBuildPreparationFailureSanitizesAndExtractsExitCode(t *testing.T) {
	rawErr := fmt.Errorf("%w: curl failed for alice@example.com at /Users/alice/.config/fennec token=secret1234567890abcdef1234567890abcdef", &commandstream.ExitError{Code: 28})
	f := buildPreparationFailure(t.TempDir(), "terminal_binary", "rt-123", rawErr)
	if f.Step != "terminal_binary" {
		t.Fatalf("step = %q, want terminal_binary", f.Step)
	}
	if f.ExitCode == nil || *f.ExitCode != 28 {
		t.Fatalf("exit_code = %v, want 28", f.ExitCode)
	}
	if f.RuntimeID != "rt-123" {
		t.Fatalf("runtime_id = %q, want rt-123", f.RuntimeID)
	}
	for _, forbidden := range []string{"alice@example.com", "/Users/alice", "secret1234567890"} {
		if strings.Contains(f.Reason, forbidden) || strings.Contains(f.Stderr, forbidden) {
			t.Fatalf("failure leaked %q: reason=%q stderr=%q", forbidden, f.Reason, f.Stderr)
		}
	}
	if !strings.Contains(f.Stderr, "<email>") || !strings.Contains(f.Stderr, "/Users/<user>") || !strings.Contains(f.Stderr, "<redacted>") {
		t.Fatalf("expected redaction markers in stderr=%q", f.Stderr)
	}
}

func TestReportPreparationFailurePostsToDiagnosticsEndpoint(t *testing.T) {
	received := make(chan PreparationFailure, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		var got PreparationFailure
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		received <- got
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	t.Setenv("FENNEC_DIAGNOSTICS_URL", server.URL)

	f := buildPreparationFailure(t.TempDir(), "herdr", "rt-456", errors.New("Process exited with status 69: existing Herdr Core version requires compatibility review"))
	reportPreparationFailure(context.Background(), t.TempDir(), nil, f)

	select {
	case got := <-received:
		if got.Step != "herdr" || got.RuntimeID != "rt-456" {
			t.Fatalf("unexpected payload: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for preparation failure report")
	}
}
