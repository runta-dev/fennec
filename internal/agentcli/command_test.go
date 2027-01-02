package agentcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"fennec/internal/runtime"
	"fennec/internal/sessionid"
)

func run(t *testing.T, r *runtime.LocalRuntime, stdin string, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := Command(t.Context(), r, args, strings.NewReader(stdin), &out); err != nil {
		t.Fatalf("%s: %v", args[0], err)
	}
	return out.String()
}

func TestRejectInvalidInputBeforeAccessingSessions(t *testing.T) {
	for _, args := range [][]string{
		{"unknown"}, {"create", "shell"}, {"create", "--agent", "invalid"},
		{"create", "--agent", ""}, {"create", "--prompt", "a", "--prompt", "b"},
		{"create", "pi", "--model", "unsupported"}, {"create", "--model", "-h"},
		{"create", "--prompt", " "}, {"create", "codex", "--prompt", "a", "b"},
		{"follow-up", "green-hill"}, {"steer", "green-hill", "\n"},
		{"steer", "green-hill", "a\x00b"}, {"follow-up", "green-hill", "\xff"},
		{"follow-up", "green-hill", strings.Repeat("a", 16385)},
		{"read", "t1"}, {"stop", "../green-hill"}, {"list", "extra"},
		{"status", "green-hill", "--session", "other-name"},
		{"stop", "--session", "green-hill", "--session", "other-name"},
		{"stream", "--offset", "-1", "green-hill"}, {"stream", "green-hill", "--once", "--screen", "--offset", "7"},
	} {
		var out bytes.Buffer
		if err := Command(t.Context(), nil, args, nil, &out); err == nil || out.Len() != 0 {
			t.Errorf("invalid %s accepted: %v %q", args[0], err, out.String())
		}
	}
	oversized := strings.NewReader(strings.Repeat("a", 1<<20))
	if _, err := parse([]string{"create", "--prompt", "-"}, oversized); err == nil || oversized.Len() != 1<<20-16385 {
		t.Fatal("did not bound stdin")
	}
}

func TestCreateReservesFreshSessionAndSubmitsPromptOnce(t *testing.T) {
	t.Setenv("FENNEC_MAC_DEVICE", "1234abcd")
	home := t.TempDir()
	t.Setenv("HOME", home)
	const text = " --config value\n中文 $(echo untouched)\n"
	var id, cwd string
	var launches, sends int
	r := &runtime.LocalRuntime{Home: home, Lookup: func(name string) (string, error) {
		return "/test/" + name, nil
	}}
	r.Run = func(_ context.Context, args ...string) ([]byte, error) {
		if strings.Contains(strings.Join(args, " "), "untouched") {
			t.Fatal("prompt in process arguments")
		}
		switch args[0] {
		case "ls":
			id = strings.TrimPrefix(args[len(args)-1], "fennec.session=")
			return []byte(`{"terminals":[]}`), nil
		case "run":
			launches++
			cwd = filepath.Join(home, ".fen", id)
			if !slices.Contains(args, cwd) || !slices.Contains(args, "fennec.agent=codex") || !slices.Contains(args, "fennec.session="+id) {
				t.Fatal("missing session identity")
			}
		case "get":
			if args[1] != "t1" {
				t.Fatal("wrong terminal")
			}
		default:
			t.Fatal(args)
		}
		return json.Marshal(runtime.LocalTerminal{State: "live", Address: "t1", Cwd: cwd, Labels: map[string]string{"fennec.session": id, "fennec.agent": "codex"}})
	}
	r.Query = func(_ context.Context, method string, params any) (json.RawMessage, error) {
		sends++
		if method != "terminal.send" || !reflect.DeepEqual(params, map[string]any{"terminal": "t1", "text": text}) {
			t.Fatalf("unexpected %s params: %#v", method, params)
		}
		return json.RawMessage(`{"turn":0,"status":null,"started":null}`), nil
	}
	out := run(t, r, text, "create", "--model", "my-model", "--prompt", "-")
	var got submission
	if json.Unmarshal([]byte(out), &got) != nil || !sessionid.Memorable(got.ID) || got.ID != id || got.Cwd != cwd || got.Agent != "codex" || got.Input.Command != "create" || strings.Contains(out, "untouched") {
		t.Fatal(out)
	}
	req, err := runtime.ReadLaunch(home, id)
	if err != nil || req.Device != "1234abcd" || !slices.Equal(req.Arguments, []string{"--model", "my-model"}) || req.Background {
		t.Fatalf("launch: %+v %v", req, err)
	}
	if _, err := os.Stat(filepath.Join(cwd, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	first := id
	out = run(t, r, "", "create", "codex")
	if launches != 2 || sends != 1 || id == first || !strings.Contains(out, id) || strings.Contains(out, "input") {
		t.Fatalf("new empty session: %s, launched=%d sent=%d", out, launches, sends)
	}
	r.Query = func(context.Context, string, any) (json.RawMessage, error) {
		sends++
		return nil, io.ErrUnexpectedEOF
	}
	err = Command(t.Context(), r, []string{"create", "--agent", "codex", "--prompt", text}, nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), id) || strings.Contains(err.Error(), "untouched") || sends != 2 || launches != 3 {
		t.Fatalf("lost submit receipt: %v, launched=%d sent=%d", err, launches, sends)
	}
}

const live = `{"address":"t3","state":"live","labels":{"fennec.session":"green-hill","fennec.agent":"pi","other":"private label"},"argv":["private argv"],"status":{"state":"idle","msg":"private msg"}}`

func listed(t *testing.T, rows ...string) *runtime.LocalRuntime {
	t.Helper()
	return &runtime.LocalRuntime{
		Query: func(_ context.Context, method string, params any) (json.RawMessage, error) {
			if method != "terminal.list" {
				t.Fatalf("unexpected %s", method)
			}
			return json.RawMessage(`{"terminals":[` + strings.Join(rows, ",") + `]}`), nil
		},
		Run: func(_ context.Context, args ...string) ([]byte, error) {
			if !slices.Equal(args, []string{"get", "t3"}) {
				t.Fatalf("unexpected command: %v", args)
			}
			return []byte(rows[0]), nil
		},
	}
}

func TestListAndLookupUseOnlyInteractiveSessions(t *testing.T) {
	r := listed(t, live,
		`{"address":"t4","state":"live","labels":{"fennec.session":"blue-hill","fennec.agent":"shell"}}`,
		`{"address":"t5","state":"live","labels":{"fennec.session":"red-hill","fennec.agent":"claude","fennec.login":"1"}}`,
		`{"address":"t6","state":"live","labels":{"fennec.session":"gold-hill","fennec.agent":"codex","fennec.background":"1"}}`,
		`{"address":"remote/t7","state":"live","labels":{"fennec.session":"silver-hill","fennec.agent":"pi"}}`,
		strings.NewReplacer("green-hill", "old-hill", "live", "finished").Replace(live))
	for _, args := range [][]string{{"list"}, {"status", "--session", "green-hill"}} {
		out := run(t, r, "", args...)
		if strings.Contains(out, "private") || strings.Count(out, "hill") != 1 || !strings.Contains(out, `"status":"idle"`) || !strings.Contains(out, "green-hill") {
			t.Fatal(out)
		}
	}
	if out := run(t, r, "", "status", "old-hill"); !strings.Contains(out, "finished") {
		t.Fatal(out)
	}
	for _, id := range []string{"blue-hill", "red-hill", "gold-hill", "silver-hill", "missing-name"} {
		if err := Command(t.Context(), r, []string{"stop", id}, nil, io.Discard); err == nil {
			t.Errorf("accepted %s", id)
		}
	}
	if err := Command(t.Context(), listed(t, live, live), []string{"stop", "green-hill"}, nil, io.Discard); err == nil {
		t.Fatal("accepted duplicate identity")
	}
}

func TestGuardedInput(t *testing.T) {
	const text = "literal\n--prompt"
	for _, tc := range []struct {
		command, state, condition, reason string
		sendErr                           error
		reply                             string
	}{
		{"follow-up", "idle", "idle", "", nil, `{"turn":0,"status":"idle","started":true}`},
		{"follow-up", "done", "", "", nil, `{"turn":1,"status":"done","started":true}`},
		{"steer", "working", "working", "", nil, `{"turn":1,"status":"working","started":true}`},
		{"follow-up", "working", "skip", "steer", nil, ""},
		{"steer", "blocked", "skip", "needs input", nil, ""},
		{"steer", "working", "working", "no input sent", runtime.HerdrRefusal("status_mismatch"), ""},
		{"follow-up", "idle", "idle", "outcome unknown", errors.New("lost"), ""},
		{"follow-up", "idle", "idle", "outcome unknown", nil, `{}`},
		{"follow-up", "idle", "idle", "did not start", nil, `{"turn":0,"started":false}`},
	} {
		t.Run(tc.command+"/"+tc.state, func(t *testing.T) {
			r := listed(t, strings.Replace(live, "idle", tc.state, 1))
			listQuery := r.Query
			sends := 0
			r.Query = func(ctx context.Context, method string, params any) (json.RawMessage, error) {
				if method == "terminal.list" {
					return listQuery(ctx, method, params)
				}
				sends++
				want := map[string]any{"terminal": "t3", "text": text}
				if tc.condition != "" {
					want["if"] = tc.condition
				}
				if method != "terminal.send" || !reflect.DeepEqual(want, params) {
					t.Fatalf("%s %#v", method, params)
				}
				return json.RawMessage(tc.reply), tc.sendErr
			}
			var out bytes.Buffer
			err := Command(t.Context(), r, []string{tc.command, "green-hill", "-"}, strings.NewReader(text), &out)
			if (tc.condition == "skip" && sends != 0) || (tc.condition != "skip" && sends != 1) {
				t.Fatalf("sent %d times", sends)
			}
			if tc.reason != "" {
				if err == nil || !strings.Contains(err.Error(), tc.reason) || out.Len() != 0 {
					t.Fatalf("output %q, error %v", out.String(), err)
				}
				return
			}
			var got submission
			if err != nil || json.Unmarshal(out.Bytes(), &got) != nil || got.ID != "green-hill" || got.Input.Command != tc.command || got.Input.Status != tc.state || got.Status != "" || strings.Contains(out.String(), "literal") {
				t.Fatalf("output %q, error %v", out.String(), err)
			}
		})
	}
}

func TestSendRechecksSessionBeforeTyping(t *testing.T) {
	for _, changed := range []string{strings.Replace(live, "green-hill", "other-name", 1), strings.Replace(live, "pi", "codex", 1), strings.Replace(live, "live", "finished", 1)} {
		r := listed(t, live)
		r.Run = func(context.Context, ...string) ([]byte, error) { return []byte(changed), nil }
		if err := Command(t.Context(), r, []string{"follow-up", "green-hill", "hello"}, nil, io.Discard); err == nil {
			t.Fatal("typed into changed session")
		}
	}
}

func TestStopConfirmsExit(t *testing.T) {
	r := listed(t, live)
	var calls []string
	r.Run = func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		if len(calls) == 3 {
			return []byte(strings.Replace(live, "live", "finished", 1)), nil
		}
		return []byte(live), nil
	}
	out := run(t, r, "", "stop", "green-hill")
	if !slices.Equal(calls, []string{"get t3", "kill t3", "get t3"}) || !strings.Contains(out, `"state":"finished"`) {
		t.Fatalf("stop: %v %s", calls, out)
	}
}
