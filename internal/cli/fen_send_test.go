package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/account"
	"fennec/internal/cloudops"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	cloudruntime "fennec/internal/runtime"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFenSendLoneEnterAndFlagPressEnterOnly(t *testing.T) {
	home := shortTempDir(t, "fen-send-")
	t.Setenv("HOME", home)
	t.Setenv("FENNEC_NO_AUTOSTART", "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	id := strings.Repeat("a", 32)
	var sendCalls [][]string
	var keyCalls []map[string]any
	rt := &cloudruntime.LocalRuntime{
		Run: func(_ context.Context, args ...string) ([]byte, error) {
			if reflect.DeepEqual(args, []string{"get", "t1"}) {
				return []byte(`{"state":"live","labels":{"fennec.session":"` + id + `"}}`), nil
			}
			sendCalls = append(sendCalls, append([]string{}, args...))
			return []byte(`{"started":true}`), nil
		},
		Query: func(_ context.Context, method string, params any) (json.RawMessage, error) {
			if method != "terminal.keys" {
				t.Fatalf("unexpected query method %s", method)
			}
			keyCalls = append(keyCalls, params.(map[string]any))
			return json.RawMessage(`{"turn":1}`), nil
		},
	}

	manager := account.New(ctx, serviceCredentials{}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	prepared := make(chan struct{})
	controller := &controlplane.Controller{
		Account: manager,
		Prepare: func(_ context.Context, _ account.Principal, w io.Writer) error {
			_, _ = io.WriteString(w, `{"type":"runtime_progress","runtime_id":"owned","stage":"agents_installed","status":"ready"}`+"\n")
			close(prepared)
			return nil
		},
		Session: func(ctx context.Context, _ account.Principal, _, op string, p controlplane.SessionParams) (any, error) {
			return cloudops.Operate(ctx, rt, cloudops.Operation{Kind: op, Address: "t1", SessionID: p.SessionID, Text: p.Text})
		},
	}
	handlers := controller.Handlers()
	if _, err := handlers["runtime.ensure"](ctx, nil); err != nil {
		t.Fatal(err)
	}
	<-prepared
	for deadline := time.Now().Add(3 * time.Second); controller.RuntimeStatus().RuntimeID != "owned"; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("runtime not ready: %+v", controller.RuntimeStatus())
		}
	}

	ready, done := make(chan struct{}), make(chan error, 1)
	go func() {
		done <- control.Serve(ctx, filepath.Join(home, ".config/fennec/ipc/control.sock"), handlers, func() { close(ready) })
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(3 * time.Second):
		t.Fatal("control socket start timeout")
	}

	wantKey := []map[string]any{{"terminal": "t1", "keys": []string{"enter"}}}
	for _, args := range [][]string{{"send", id, "\r"}, {"send", id, "\n"}, {"send", id, "\r\n"}, {"send", "--enter", id}, {"send", "--enter", id, "--json"}} {
		sendCalls, keyCalls = nil, nil
		var out bytes.Buffer
		if handled, err := fenControlCommand(args, &out); !handled || err != nil || len(sendCalls) != 0 || !reflect.DeepEqual(keyCalls, wantKey) {
			t.Fatalf("%q: handled=%v err=%v send=%v keys=%#v", args, handled, err, sendCalls, keyCalls)
		}
	}
	for _, text := range []string{"hello", "--enter"} {
		sendCalls, keyCalls = nil, nil
		var out bytes.Buffer
		if handled, err := fenControlCommand([]string{"send", id, text}, &out); !handled || err != nil || len(keyCalls) != 0 || !reflect.DeepEqual(sendCalls, [][]string{{"send", "--json", "--", "t1", text}}) {
			t.Fatalf("send %q: handled=%v err=%v send=%v keys=%#v", text, handled, err, sendCalls, keyCalls)
		}
	}
	for _, args := range [][]string{{"send"}, {"send", id}, {"send", "--enter"}, {"send", "--enter", id, "extra"}, {"send", id, ""}, {"send", id, "   "}, {"send", id, "\n\n"}, {"send", "--enter", "bad"}} {
		var out bytes.Buffer
		if handled, err := fenControlCommand(args, &out); !handled || err == nil || strings.Contains(err.Error(), "control operation failed") {
			t.Fatalf("%q: handled=%v err=%v", args, handled, err)
		}
	}
	var help bytes.Buffer
	if err := fenCommand([]string{"--help"}, &help); err != nil || !strings.Contains(help.String(), "send --enter <session-id>") {
		t.Fatalf("help missing send --enter: %v", err)
	}
}
