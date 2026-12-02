package account

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAppleExchangeDiagnosticsPreserveStageAndRedactProviderData(t *testing.T) {
	for _, scenario := range []struct{ name, response, reason string }{
		{"audience", `{"error":"invalid request","error_description":"Unacceptable audience in id_token: [private-client]"}`, "audience_mismatch"},
		{"nonce", `{"error":"invalid nonce","error_description":"Nonces mismatch"}`, "nonce_mismatch"},
		{"missing-nonce", `{"error":"invalid request","error_description":"Passed nonce and nonce in id_token should either both exist or not."}`, "nonce_missing"},
		{"flat", `{"error_code":"validation_failed","msg":"private-token"}`, "validation_failed"},
		{"unknown", `{"error_code":"private-token","msg":"private-email"}`, "request_rejected"},
		{"invalid-token", `{"error":"invalid request","error_description":"Bad ID token"}`, "invalid_id_token"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				if request.URL.Path == "/v1/auth/oauth/start" {
					ioJSON(response, `{"data":{"attempt_id":"attempt"}}`)
					return
				}
				if request.URL.Path != "/auth/v1/token" {
					t.Errorf("unverified session sent to %s", request.URL.Path)
				}
				response.WriteHeader(http.StatusBadRequest)
				ioJSON(response, scenario.response)
			}))
			defer server.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			manager := New(ctx, &memoryCredentials{}, server.URL)
			manager.http = server.Client()
			state, err := manager.LoginNative("apple", NativeOAuthConfig{AuthURL: server.URL, BackendURL: server.URL, PublishableKey: "sb_publishable_test"})
			if err != nil {
				t.Fatal(err)
			}
			if !manager.CompleteApple("private-identity-token", state.Epoch) {
				t.Fatal("callback rejected")
			}
			state = waitNative(t, manager, func(snapshot Snapshot) bool { return snapshot.Error != "" })
			if !strings.Contains(state.Detail, "stage=id_token http=400 code="+scenario.reason+" time=") || strings.Contains(state.Detail, "private-") {
				t.Fatalf("unsafe or missing diagnostic: %s", state.Detail)
			}
		})
	}
}
