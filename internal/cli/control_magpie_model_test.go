package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fennec/internal/cloudops"
	"fennec/internal/setup"
	"reflect"
	"testing"
)

type modelSwitchTransport struct {
	capabilities map[string]bool
	operations   []cloudops.Operation
	syncResponse json.RawMessage
	syncError    error
}

func (transport *modelSwitchTransport) Supports(capability string) bool {
	return transport.capabilities[capability]
}

func (transport *modelSwitchTransport) Operate(_ context.Context, operation cloudops.Operation) (json.RawMessage, error) {
	transport.operations = append(transport.operations, operation)
	if operation.Kind == "magpie_credentials_sync" {
		return transport.syncResponse, transport.syncError
	}
	return json.RawMessage(`[{"agent":"kimi","model":"kimi-code/k3.1-pro","status":"configured"}]`), nil
}

func TestCloudModelSwitchNegotiatesSynchronizedRoutes(t *testing.T) {
	routes := []setup.AgentRoute{{Agent: "kimi", Model: "kimi-code/k3.1-pro"}}
	files := map[string]string{"providers.json": base64.StdEncoding.EncodeToString([]byte(`{"providers":[]}`))}
	for _, combined := range []bool{false, true} {
		transport := &modelSwitchTransport{
			capabilities: map[string]bool{"reconcile_routes_sync": combined, "magpie_credentials_sync": true},
			syncResponse: json.RawMessage(`{"received":1}`),
		}
		raw, err := reconcileCloudMagpieModel(context.Background(), transport, routes, files)
		if err != nil || !json.Valid(raw) {
			t.Fatal(string(raw), err)
		}
		if combined {
			if len(transport.operations) != 1 || !reflect.DeepEqual(transport.operations[0].MagpieCredentials, files) {
				t.Fatal("new server did not receive one synchronized switch")
			}
		} else {
			if len(transport.operations) != 2 || transport.operations[0].Kind != "magpie_credentials_sync" || !reflect.DeepEqual(transport.operations[0].MagpieCredentials, files) {
				t.Fatal("old server did not receive the catalog before the model")
			}
			if len(transport.operations[1].MagpieCredentials) != 0 {
				t.Fatal("old route operation received unsupported synchronization fields")
			}
		}
		last := transport.operations[len(transport.operations)-1]
		if last.Kind != "reconcile_routes" || !reflect.DeepEqual(last.Routes, routes) {
			t.Fatal("selected route was lost")
		}
	}
}

func TestCloudModelSwitchWaitsForConfirmedSync(t *testing.T) {
	for _, response := range []json.RawMessage{nil, json.RawMessage(`{}`), json.RawMessage(`{"received":0}`), json.RawMessage(`{"received":2}`)} {
		transport := &modelSwitchTransport{capabilities: map[string]bool{"magpie_credentials_sync": true}, syncResponse: response}
		_, err := reconcileCloudMagpieModel(context.Background(), transport, []setup.AgentRoute{{Agent: "kimi", Model: "kimi-code/k3.1-pro"}}, map[string]string{"providers.json": "e30="})
		if err == nil || len(transport.operations) != 1 {
			t.Fatal("unconfirmed synchronization advanced to model selection")
		}
	}
	transport := &modelSwitchTransport{capabilities: map[string]bool{"magpie_credentials_sync": true}, syncError: errors.New("connection closed")}
	if _, err := reconcileCloudMagpieModel(context.Background(), transport, nil, map[string]string{"providers.json": "e30="}); !errors.Is(err, transport.syncError) || len(transport.operations) != 1 {
		t.Fatal("failed synchronization advanced to model selection", err)
	}
}
