package cli

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"fennec/internal/account"
	"fennec/internal/cloudops"
	"fennec/internal/controlplane"
	"fennec/internal/terminalstream"
)

func TestSubagentsOnCurrentAndOlderCloudServices(t *testing.T) {
	for _, current := range []bool{false, true} {
		name := "older"
		if current {
			name = "current"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			client, server := net.Pipe()
			var operate terminalstream.Operator
			if current {
				operate = func(_ context.Context, op cloudops.Operation) (json.RawMessage, error) {
					if op.Kind != "subagents" || op.SessionID != "quiet-river" || op.Address != "t3" || op.SubagentID != "child" {
						t.Errorf("unexpected request: %+v", op)
					}
					return json.RawMessage(`{"supported":true,"agents":[{"id":"a","name":"Review"}]}`), nil
				}
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer server.Close()
				_ = terminalstream.ServeWithOperations(ctx, server, server, nil, nil, nil, operate)
			}()
			transport := terminalstream.StartPipes(client, client)
			defer func() { transport.Close(); <-done }()
			if err := transport.Ready(ctx); err != nil {
				t.Fatal(err)
			}
			s := &daemonServices{
				brokerReady: true,
				config:      brokerConfiguration{RuntimeID: "owned"},
				channel:     &terminalChannel{ctx: ctx, transport: transport},
			}
			got, err := s.session(ctx, account.Principal{}, "owned", "subagents", controlplane.SessionParams{SessionID: "quiet-river", Address: "t3", SubagentID: "child"})
			if err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(got)
			var list struct {
				Supported *bool
				Agents    []struct{ Name string }
			}
			if err != nil || json.Unmarshal(body, &list) != nil || list.Supported == nil || *list.Supported != current {
				t.Fatalf("unexpected response: %s (%v)", body, err)
			}
			if current && (len(list.Agents) != 1 || list.Agents[0].Name != "Review") {
				t.Fatalf("lost rows: %s", body)
			}
			if err := transport.Probe(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
