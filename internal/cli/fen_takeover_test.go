package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestFenTakeoverOnCallsTakeoverSet(t *testing.T) {
	oldCall := takeoverCallControl
	t.Cleanup(func() { takeoverCallControl = oldCall })

	var calledMethod string
	var calledParams map[string]any
	takeoverCallControl = func(method string, params map[string]any, output io.Writer) error {
		calledMethod = method
		calledParams = params
		_, err := io.WriteString(output, `{"ok":true}`+"\n")
		return err
	}

	var out, notice bytes.Buffer
	if err := fenTakeoverCommand([]string{"codex", "on"}, false, &out, &notice); err != nil {
		t.Fatalf("fenTakeoverCommand failed: %v", err)
	}
	if calledMethod != "takeover.set" || calledParams["agent"] != "codex" || calledParams["enabled"] != true {
		t.Fatalf("unexpected control call: %s %+v", calledMethod, calledParams)
	}
	if notice.Len() != 0 {
		t.Fatalf("expected no entry plan notice, got %q", notice.String())
	}
	if strings.TrimSpace(out.String()) != `{"ok":true}` {
		t.Fatalf("stdout = %q, want JSON response", out.String())
	}

	if err := fenTakeoverCommand([]string{"codex", "on", "--dry-run"}, false, &out, &notice); err == nil {
		t.Fatal("expected --dry-run to be rejected")
	}
}
