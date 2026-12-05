package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"syscall"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/control"
	"fennec/internal/telemetry/telemetrytest"
)

func TestBoardOperationNamesAreSchemaValues(t *testing.T) {
	raw, err := os.ReadFile("../../website/deploy/telemetry-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Enums map[string][]string `json:"enums"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path, want string }{
		{"POST", "/v1/projects", "project_create"},
		{"GET", "/v1/projects", "projects_load"},
		{"GET", "/v1/projects/p1/requests", "threads_load"},
		{"GET", "/v1/projects/p1/requests/index", "threads_load"},
		{"GET", "/v1/projects/p1/main/last/50", "messages_load"},
		{"GET", "/v1/projects/p1/main/bare", "messages_load"},
		{"GET", "/v1/projects/p1/requests/12", "messages_load"},
		{"POST", "/v1/projects/p1/main/messages", "message_send"},
		{"POST", "/v1/projects/p1/requests", "message_send"},
		{"POST", "/v1/projects/p1/requests/12/messages", "message_send"},
		{"GET", "/v1/projects/p1/main/wait/5", ""},
		{"GET", "/v1/projects/p1/requests/index/0/3", "threads_load"},
		{"GET", "/v1/projects/p1/requests/changes/123", "threads_load"},
		{"POST", "/v1/projects/order", ""},
		{"GET", "/v1/projects?archived=1", "projects_load"},
	} {
		got := boardOperation(c.method, c.path)
		if got != c.want {
			t.Errorf("boardOperation(%s %s) = %q, want %q", c.method, c.path, got, c.want)
		}
		if got != "" && !slices.Contains(schema.Enums["op"], got) {
			t.Errorf("%q is not a schema op", got)
		}
	}
}

func TestBoardErrorKind(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&control.Fault{Code: "not_ready", Cause: context.DeadlineExceeded}, "timeout"},
		{&control.Fault{Code: "not_ready", Cause: context.Canceled}, "canceled"},
		{&control.Fault{Code: "not_ready", Message: "context deadline exceeded"}, "timeout"},
		{&control.Fault{Code: "not_ready", Message: "Connecting", Cause: errors.New("remote: context deadline exceeded")}, "timeout"},
		{&control.Fault{Code: "not_ready", Cause: &json.SyntaxError{}}, "decode"},
		{&control.Fault{Code: "timeout"}, "timeout"},
		{&control.Fault{Code: "canceled"}, "canceled"},
		{&control.Fault{Code: "login_required"}, "auth"},
		{&control.Fault{Code: "unavailable"}, "unavailable"},
		{&control.Fault{Code: "not_ready", Cause: &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}}, "network"},
		{&control.Fault{Code: "not_ready", Cause: errors.New("no cloud channel")}, "unavailable"},
		{&control.Fault{Code: "not_found", Message: "Not found"}, "not_found"},
		{&control.Fault{Code: "conflict"}, "conflict"},
		{&control.Fault{Code: "board_changed"}, "conflict"},
		{&control.Fault{Code: "board_failed"}, "http_5xx"},
		{&control.Fault{Code: "invalid_params", Message: "Check the values and try again"}, "http_4xx"},
		{&control.Fault{Code: "invalid_params", Message: "Invalid board request"}, "invalid"},
		{fmt.Errorf("read: %w", &json.SyntaxError{}), "decode"},
		{errBoardDecode, "decode"},
		{board.ErrNotFound, "not_found"},
		{io.ErrUnexpectedEOF, "network"},
	} {
		if got := boardErrorKind(c.err); got != c.want {
			t.Errorf("boardErrorKind(%v) = %q, want %q", c.err, got, c.want)
		}
	}
	raw, err := os.ReadFile("../../website/deploy/telemetry-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Enums map[string][]string `json:"enums"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"decode", "unavailable", "invalid"} {
		if !slices.Contains(schema.Enums["error"], kind) {
			t.Errorf("%q is not a schema error", kind)
		}
	}
}

func TestBoardOperationRecordsDecodeFailure(t *testing.T) {
	r := telemetrytest.Start(t)
	recordBoardOperationResult(t.TempDir(), "projects_load", "/v1/projects", json.RawMessage("<html>"), time.Now(), nil)
	recordBoardOperationResult(t.TempDir(), "projects_load", "/v1/projects", nil, time.Now(), &control.Fault{Code: "not_ready", Cause: context.DeadlineExceeded})
	events := r.Take()
	if len(events) != 2 || events[0]["error"] != "decode" || events[0]["outcome"] != "failed" || events[1]["error"] != "timeout" || events[1]["outcome"] != "timeout" {
		t.Fatalf("events: %v", events)
	}
}
