package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// 17 of 18 agent runs in the text ablation edited files through inline
// Python despite the Go-only rule; the hook stops that at the tool call.
func TestNoInlinePythonHook(t *testing.T) {
	settings, err := os.ReadFile("../../.claude/settings.json")
	if err != nil || !bytes.Contains(settings, []byte("scripts/agent-hooks/no-inline-python.sh")) {
		t.Fatalf(".claude/settings.json does not run the hook: %v", err)
	}
	for command, blocked := range map[string]bool{
		"cd /home/a/code/fennec/internal/board && python3 - <<'E'\ns=open('store.go').read()\nE": true,
		`python3 -c "import json;json.load(open('native/macos/UI/translations.json'))"`:          true,
		"python3 --version >/dev/null 2>&1; cat > /tmp/edit.go":                                  true,
		"/usr/bin/python3 /tmp/edit.py":                                                          true,
		"FENNEC_TEST_BINARY=bin/fennec python3 scripts/tests/sftp.py":                            false,
		"python3 scripts/ci-guard.py --label check -- go vet ./...":                              false,
		"go run ./cmd/check-english && gofmt -l internal/board":                                  false,
		"rg -n 'python3 b.py' internal/board/trigger_test.go":                                    true,
	} {
		input, _ := json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": map[string]string{"command": command}})
		hook := exec.Command("sh", "../../scripts/agent-hooks/no-inline-python.sh")
		hook.Stdin = bytes.NewReader(input)
		var stderr bytes.Buffer
		hook.Stderr = &stderr
		err := hook.Run()
		var exit *exec.ExitError
		gotBlocked := errors.As(err, &exit) && exit.ExitCode() == 2
		if gotBlocked != blocked {
			t.Errorf("%q: blocked = %v, want %v (%v %s)", command, gotBlocked, blocked, err, stderr.String())
		}
		if blocked && !strings.Contains(stderr.String(), "go run path/to/probe.go") {
			t.Errorf("%q: message does not name the replacement: %s", command, stderr.String())
		}
	}
}
