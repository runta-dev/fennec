package cloudops

import (
	"context"
	"encoding/json"
	"fennec/internal/runtime"
	"reflect"
	"strings"
	"testing"
)

func TestSendPreservesLiteralInput(t *testing.T) {
	id := strings.Repeat("a", 32)
	text := "--force $(touch should-not-exist)\n'quoted'"
	rt := &runtime.LocalRuntime{Run: func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "get" {
			return []byte(`{"state":"live","labels":{"fennec.session":"` + id + `"}}`), nil
		}
		if !reflect.DeepEqual(args, []string{"send", "--json", "--", "t1", text}) {
			t.Fatal(args)
		}
		return []byte(`{"started":true,"status":"working"}`), nil
	}}
	if _, err := Operate(context.Background(), rt, Operation{Kind: "send", Address: "t1", SessionID: id, Text: text}); err != nil {
		t.Fatal(err)
	}
}

func TestSendLoneEnterPressesKeyWithoutBracketedPaste(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, input := range []string{"\r", "\n", "\r\n"} {
		keyCalls := 0
		rt := &runtime.LocalRuntime{
			Run: func(_ context.Context, args ...string) ([]byte, error) {
				if reflect.DeepEqual(args, []string{"get", "t1"}) {
					return []byte(`{"state":"live","labels":{"fennec.session":"` + id + `"}}`), nil
				}
				t.Fatalf("input %q invoked herdr-core %v instead of terminal.keys", input, args)
				return nil, nil
			},
			Query: func(_ context.Context, method string, params any) (json.RawMessage, error) {
				keyCalls++
				if method != "terminal.keys" || !reflect.DeepEqual(params, map[string]any{"terminal": "t1", "keys": []string{"enter"}}) {
					t.Fatalf("input %q called %s(%#v)", input, method, params)
				}
				return json.RawMessage(`{"turn":2}`), nil
			},
		}
		raw, err := Operate(context.Background(), rt, Operation{Kind: "send", Address: "t1", SessionID: id, Text: input})
		if err != nil || keyCalls != 1 || !strings.Contains(string(raw), `"turn":2`) {
			t.Fatalf("input %q: err=%v keyCalls=%d raw=%s", input, err, keyCalls, raw)
		}
	}
	finished := &runtime.LocalRuntime{
		Run: func(context.Context, ...string) ([]byte, error) {
			return []byte(`{"state":"finished","labels":{"fennec.session":"` + id + `"}}`), nil
		},
		Query: func(context.Context, string, any) (json.RawMessage, error) {
			t.Fatal("keys on finished terminal")
			return nil, nil
		},
	}
	if _, err := Operate(context.Background(), finished, Operation{Kind: "send", Address: "t1", SessionID: id, Text: "\r"}); err == nil || err.Error() != "terminal is not live" {
		t.Fatalf("expected terminal is not live, got %v", err)
	}
}

func TestSendRejectsInvalidInput(t *testing.T) {
	for _, text := range []string{"", " ", "\t", "\r\r", "\n\n", " \n", "x\x00y", strings.Repeat("x", 16385)} {
		if _, err := SendScript("t1", strings.Repeat("a", 32), text); err == nil {
			t.Fatalf("invalid input %q accepted", text)
		}
	}
}
