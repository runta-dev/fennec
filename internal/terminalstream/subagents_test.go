package terminalstream

import (
	"context"
	"encoding/json"
	"fennec/internal/cloudops"
	cloudruntime "fennec/internal/runtime"
	"net"
	"testing"
	"time"
)

func TestSubagentsResidentOperationChecksLiveIdentity(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client, server := net.Pipe()
	rt := &cloudruntime.LocalRuntime{Home: t.TempDir(), Query: func(_ context.Context, method string, params any) (json.RawMessage, error) {
		if method != "terminal.get" || params.(map[string]any)["terminal"] != "t3" {
			t.Errorf("unexpected query %s %+v", method, params)
		}
		return json.RawMessage(`{"address":"t3","state":"live","labels":{"fennec.session":"quiet-river","fennec.agent":"shell"},"argv":["private"]}`), nil
	}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		_ = ServeWithOperations(ctx, server, server, nil, nil, nil, cloudops.Operator(rt))
	}()
	transport := StartPipes(client, client)
	defer func() { transport.Close(); <-done }()
	if err := transport.Ready(ctx); err != nil || !transport.Supports(CapabilitySubagents) || !transport.Supports(CapabilitySubagentRead) {
		t.Fatalf("missing subagents capability: %v", err)
	}
	op := cloudops.Operation{Kind: "subagents", Address: "t3", SessionID: "wrong-session"}
	if _, err := transport.Operate(ctx, op); err == nil {
		t.Fatal("accepted stale session")
	}
	op.SessionID = "quiet-river"
	op.SubagentID = "../outside"
	if _, err := transport.Operate(ctx, op); err == nil {
		t.Fatal("accepted invalid child id")
	}
	op.SubagentID = "child"
	raw, err := transport.Operate(ctx, op)
	if err != nil || string(raw) != `{"supported":false}` {
		t.Fatalf("unsupported agent: %s, %v", raw, err)
	}
	if err := transport.Probe(ctx); err != nil {
		t.Fatal("subagent reads broke the channel", err)
	}
}
