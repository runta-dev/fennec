package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/control"
	"fennec/internal/setup"
	"io"
	"strings"
	"testing"
)

func TestFenAgentLogoutUsage(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"logout"}, "usage: fen agent login"},
		{[]string{"logout", "codex", "local", "extra"}, "usage: fen agent logout"},
		{[]string{"logout", "codex", "somewhere"}, "usage: fen agent logout"},
	}
	for _, tc := range cases {
		err := fenAgentLogin(tc.args, io.Discard)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("args=%v err=%v want %q", tc.args, err, tc.want)
		}
	}
}

func TestFenAgentLogoutOutput(t *testing.T) {
	originalCall := agentControlCall
	originalEnsure := agentEnsureControl
	originalSocket := agentControlSocket
	t.Cleanup(func() {
		agentControlCall = originalCall
		agentEnsureControl = originalEnsure
		agentControlSocket = originalSocket
	})
	agentEnsureControl = func(context.Context) error { return nil }
	agentControlSocket = func() (string, error) { return "test.sock", nil }

	cases := []struct {
		name     string
		args     []string
		view     setup.NativeAccountView
		callErr  error
		wantText string
		wantJSON bool
		wantErr  string
	}{
		{
			name:     "human local",
			args:     []string{"logout", "codex"},
			view:     setup.NativeAccountView{Agent: "codex", Location: "local", Status: "signed_out"},
			wantText: "Signed out of codex on This Mac.\n",
		},
		{
			name:     "human cloud",
			args:     []string{"logout", "claude", "cloud"},
			view:     setup.NativeAccountView{Agent: "claude", Location: "cloud", Status: "signed_out"},
			wantText: "Signed out of claude on the cloud computer.\n",
		},
		{
			name:     "json",
			args:     []string{"logout", "pi", "local", "--json"},
			view:     setup.NativeAccountView{Agent: "pi", Location: "local", Status: "signed_out", Accounts: []setup.NativeAccountIdentity{}},
			wantJSON: true,
		},
		{
			name:    "not signed in",
			args:    []string{"logout", "codex", "local"},
			callErr: &control.Fault{Code: "not_signed_in", Message: "Agent is not signed in"},
			wantErr: "Agent is not signed in",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotMethod string
			var gotParams map[string]any
			agentControlCall = func(_ context.Context, _ string, method string, params any, into any) error {
				gotMethod = method
				gotParams, _ = params.(map[string]any)
				if tc.callErr != nil {
					return tc.callErr
				}
				raw, _ := json.Marshal(tc.view)
				return json.Unmarshal(raw, into)
			}
			var out bytes.Buffer
			err := fenAgentLogin(tc.args, &out)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err=%v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if gotMethod != "agent.account.logout" {
				t.Fatalf("method=%s", gotMethod)
			}
			if gotParams["agent"] == nil || gotParams["location"] == nil {
				t.Fatalf("params=%v", gotParams)
			}
			if tc.wantJSON {
				var view setup.NativeAccountView
				if json.Unmarshal(out.Bytes(), &view) != nil || view.Status != "signed_out" {
					t.Fatalf("json=%s", out.String())
				}
				return
			}
			if out.String() != tc.wantText {
				t.Fatalf("out=%q", out.String())
			}
		})
	}
}
