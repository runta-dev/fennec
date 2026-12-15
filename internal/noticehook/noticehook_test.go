package noticehook

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testDispatcher = "/Applications/Fennec.app/Contents/MacOS/fen"

var existingSamples = map[string][2]string{
	"claude": {"{\"theme\":\"dark\",\"hooks\":{\"SessionStart\":[{\"matcher\":\"\",\"hooks\":[{\"type\":\"command\",\"command\":\"echo u-claude\"}]}]}}\n", "echo u-claude"},
	"codex":  {"{\"hooks\":{\"SessionStart\":[{\"matcher\":\"\",\"hooks\":[{\"type\":\"command\",\"command\":\"echo u-codex\"}]}]}}\n", "echo u-codex"},
	"agy":    {"{\"user-lint\":{\"SessionStart\":[{\"type\":\"command\",\"command\":\"echo u-agy\"}]}}\n", "echo u-agy"},
	"pi":     {"// user existing pi extension\n", "user existing pi extension"},
}

func mustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestEnableDisablePerAgent(t *testing.T) {
	for _, agent := range SupportedAgents() {
		t.Run(agent+"/new", func(t *testing.T) {
			home := t.TempDir()
			path := TargetPath(home, agent)
			mustOK(t, Enable(home, agent, testDispatcher))
			if data, err := os.ReadFile(path); err != nil || !containsMarker(agent, data) {
				t.Fatalf("missing Fennec entry: err=%v data=%q", err, data)
			}
			mustOK(t, Disable(home, agent))
			if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
				t.Fatalf("expected clean HOME after off, err=%v entries=%v", err, entries)
			}
		})
		t.Run(agent+"/existing", func(t *testing.T) {
			home := t.TempDir()
			path, sample := TargetPath(home, agent), existingSamples[agent]
			mustOK(t, os.MkdirAll(filepath.Dir(path), 0700))
			mustOK(t, os.WriteFile(path, []byte(sample[0]), 0644))
			mustOK(t, Enable(home, agent, testDispatcher))
			if data, err := os.ReadFile(path); err != nil || !containsMarker(agent, data) || !strings.Contains(string(data), sample[1]) {
				t.Fatalf("%s: err=%v data=%q", agent, err, data)
			}
			mustOK(t, Disable(home, agent))
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, []byte(sample[0])) {
				t.Fatalf("%s: restored=%q (err=%v), want %q", agent, got, err, sample[0])
			}
		})
	}
}

func TestDisableAfterUserEdit(t *testing.T) {
	for _, agent := range SupportedAgents() {
		t.Run(agent, func(t *testing.T) {
			home := t.TempDir()
			path := TargetPath(home, agent)
			mustOK(t, Enable(home, agent, testDispatcher))
			data, err := os.ReadFile(path)
			mustOK(t, err)
			if agent == "pi" {
				data = append(data, []byte("\n// keep-me\n")...)
			} else {
				var doc map[string]any
				mustOK(t, json.Unmarshal(data, &doc))
				doc["userAdded"] = "keep-me"
				data, err = marshalJSON(doc)
				mustOK(t, err)
			}
			mustOK(t, os.WriteFile(path, data, 0644))
			mustOK(t, Disable(home, agent))
			if after, err := os.ReadFile(path); err != nil || containsMarker(agent, after) || !strings.Contains(string(after), "keep-me") {
				t.Fatalf("%s: after=%q (err=%v)", agent, after, err)
			}
		})
	}
}

func TestEnableDisableIdempotent(t *testing.T) {
	for _, agent := range SupportedAgents() {
		t.Run(agent, func(t *testing.T) {
			home := t.TempDir()
			path, orig := TargetPath(home, agent), existingSamples[agent][0]
			mustOK(t, os.MkdirAll(filepath.Dir(path), 0700))
			mustOK(t, os.WriteFile(path, []byte(orig), 0644))
			mustOK(t, Enable(home, agent, testDispatcher))
			first, _ := os.ReadFile(path)
			mustOK(t, Enable(home, agent, testDispatcher))
			if second, _ := os.ReadFile(path); !bytes.Equal(first, second) {
				t.Fatalf("%s: second Enable differed", agent)
			}
			mustOK(t, Disable(home, agent))
			mustOK(t, Disable(home, agent))
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, []byte(orig)) {
				t.Fatalf("%s: restored=%q (err=%v), want %q", agent, got, err, orig)
			}
		})
	}
}

func TestDisableKeepsNonEmptyCreatedDir(t *testing.T) {
	home := t.TempDir()
	mustOK(t, Enable(home, "pi", testDispatcher))
	extra := filepath.Join(filepath.Dir(TargetPath(home, "pi")), "user.ts")
	mustOK(t, os.WriteFile(extra, []byte("// user\n"), 0644))
	mustOK(t, Disable(home, "pi"))
	if _, err := os.Stat(TargetPath(home, "pi")); !os.IsNotExist(err) {
		t.Fatalf("expected hook file removed, err=%v", err)
	}
	if _, err := os.Stat(extra); err != nil {
		t.Fatalf("expected user file and created folder kept: %v", err)
	}
}
