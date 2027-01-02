package agentcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"fennec/internal/chatlog"
)

type readStep struct {
	path   string
	offset int64
	reply  string
}

type logScript struct {
	t     *testing.T
	steps []readStep
}

func (l *logScript) Read(addr, id string, offset int64) (string, error) {
	return l.ReadPath(addr, id, "", offset)
}

func (l *logScript) ReadPath(addr, id, path string, offset int64) (string, error) {
	l.t.Helper()
	if len(l.steps) == 0 || addr != "t3" || id != "green-hill" || l.steps[0].path != path || l.steps[0].offset != offset {
		l.t.Fatalf("unexpected log read %s %s %q %v", addr, id, path, offset)
	}
	step := l.steps[0]
	l.steps = l.steps[1:]
	return step.reply, nil
}

var watching = session{ID: "green-hill", Address: "t3", Agent: "pi", State: "live", Status: "idle"}

func TestStreamResumesAndDrainsBeforeExit(t *testing.T) {
	reader := &logScript{t, []readStep{
		{"", 20, `{"path":"/private","items":[{"kind":"agent","text":"hello"}],"offset":56}`},
		{"", 56, `{"path":"/private","items":[],"offset":56}`},
		{"/private", 56, `{"path":"/private","items":[{"kind":"end"}],"offset":71}`},
		{"/private", 71, `{"path":"/private","items":[],"offset":71}`},
	}}
	r := listed(t, strings.Replace(live, "live", "finished", 1))
	var out bytes.Buffer
	if err := stream(t.Context(), r, watching, options{offset: 20}, reader, json.NewEncoder(&out)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(reader.steps) != 0 || len(lines) != 4 || strings.Contains(out.String(), "private") {
		t.Fatal(out.String())
	}
	for i, want := range []string{`"state":"live"`, `"offset":56`, `"kind":"end"`, `"state":"finished"`} {
		if !json.Valid([]byte(lines[i])) || !strings.Contains(lines[i], want) || !strings.Contains(lines[i], `"session_id":"green-hill"`) {
			t.Errorf("line %d = %s", i, lines[i])
		}
	}
}

func TestTranscriptCursorHandlesMissingReplacedAndTruncatedLogs(t *testing.T) {
	reader := &logScript{t, []readStep{
		{"", 10, `{"items":[],"offset":10}`},
		{"", 10, `{"path":"/new","items":[{"text":"discard"}],"offset":50}`},
		{"/new", 0, `{"path":"/new","items":[{"text":"whole"}],"offset":50}`},
		{"", 50, `{"path":"/new","items":[],"offset":50}`},
		{"", 50, `{"path":"/new","items":[{"text":"short"}],"offset":9,"reset":true}`},
		{"", 9, `{"path":"/new","items":[],"offset":9}`},
	}}
	c := chatlog.Cursor{Path: "/original", Offset: 10}
	var out bytes.Buffer
	for _, want := range []int64{10, 50, 9} {
		if err := drain(t.Context(), reader, watching, &c, json.NewEncoder(&out)); err != nil || c.Offset != want {
			t.Fatalf("cursor %+v, err %v", c, err)
		}
	}
	got := out.String()
	if c.Path != "/new" || strings.Contains(got, "discard") || strings.Count(got, `"reset":true`) != 2 || !strings.Contains(got, "whole") || !strings.Contains(got, "short") {
		t.Fatal(got)
	}
}

func TestReadAndStreamScreenOnce(t *testing.T) {
	r := listed(t, live)
	query := r.Query
	r.Query = func(ctx context.Context, method string, params any) (json.RawMessage, error) {
		if method == "terminal.read" {
			p := params.(map[string]any)
			if p["lines"] != 0 || p["terminal"] != "t3" {
				t.Fatal(p)
			}
			return json.RawMessage(`{"text":"first\nsecond","other":"private"}`), nil
		}
		return query(ctx, method, params)
	}
	screen := run(t, r, "", "read", "green-hill")
	events := run(t, r, "", "stream", "green-hill", "--screen", "--once")
	if strings.Count(events, "\n") != 2 || !strings.HasSuffix(events, screen) || !strings.Contains(screen, `"text":"first\nsecond"`) || strings.Contains(events, "private") {
		t.Fatal(events)
	}
}

func TestStreamCancellationAndClosedOutput(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader := &logScript{t, []readStep{{"", 0, `{"offset":0,"items":[]}`}}}
	cancel()
	if err := stream(ctx, nil, watching, options{}, reader, json.NewEncoder(io.Discard)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	rd, wr := io.Pipe()
	rd.Close()
	defer wr.Close()
	if err := stream(t.Context(), nil, watching, options{}, reader, json.NewEncoder(wr)); !errors.Is(err, io.ErrClosedPipe) || len(reader.steps) != 1 {
		t.Fatalf("kept reading after cancellation or closed pipe: %v", err)
	}
}
