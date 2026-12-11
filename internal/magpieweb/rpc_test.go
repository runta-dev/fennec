package magpieweb

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
)

func TestRPCPanelRevokesAndPreservesProviderResponse(t *testing.T) {
	var valid atomic.Bool
	valid.Store(true)
	var calls atomic.Int32
	panel := &Local{}
	defer panel.Close()
	_, err := panel.RPCURL(context.Background(), func(_ context.Context, method, path string, body json.RawMessage) (json.RawMessage, error) {
		calls.Add(1)
		if method != "GET" || path != "/api/providers" {
			t.Errorf("unexpected provider request %s %s", method, path)
		}
		return json.RawMessage(`{"providers":[{"id":"fixture","models":["model"]}]}`), nil
	}, valid.Load)
	if err != nil {
		t.Fatal(err)
	}
	response, err := panel.Call(context.Background(), "GET", "/api/providers", nil)
	if err != nil || !json.Valid(response) {
		t.Fatalf("provider response: %s %v", response, err)
	}
	valid.Store(false)
	if _, err := panel.Call(context.Background(), "GET", "/api/providers", nil); err == nil {
		t.Fatal("revoked panel accepted")
	}
	if calls.Load() != 1 {
		t.Fatal("revoked request reached server")
	}
}
