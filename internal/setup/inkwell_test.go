package setup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPickInkwellModel(t *testing.T) {
	for _, c := range []struct {
		models []string
		want   string
	}{
		{[]string{"claude-opus", "jarvis/Inkling-2-Mini-oQ4e-mtp", "jarvis/Inkling-2-Max"}, "jarvis/Inkling-2-Mini-oQ4e-mtp"},
		{[]string{"claude-opus", "box/inkling-3"}, "box/inkling-3"},
		{[]string{"gpt-x", "claude-opus"}, "gpt-x"},
	} {
		if got := pickInkwellModel(c.models); got != c.want {
			t.Errorf("pickInkwellModel(%v) = %q, want %q", c.models, got, c.want)
		}
	}
}

func TestPrepareInkwellKeepsExistingConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("INKWELL_HOME", "")
	path := filepath.Join(home, ".inkwell", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	mine := []byte(`{"baseUrl":"http://10.0.0.2:8000/v1"}`)
	if err := os.WriteFile(path, mine, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := PrepareInkwell(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(mine) {
		t.Fatalf("config changed: %s", got)
	}
	if !inkwellReady(home) {
		t.Fatal("a configured inkwell is ready")
	}
}

func TestInkwellReadyFollowsAgentMode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("INKWELL_HOME", "")
	if inkwellReady(home) {
		t.Fatal("no config and native mode: not ready")
	}
	if err := os.MkdirAll(filepath.Join(home, ".local/fennec"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".local/fennec/agent-mode.json"), []byte(`{"native":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !inkwellReady(home) {
		t.Fatal("Magpie mode: the launch configures inkwell, so it is ready")
	}
	if NativeAgent(home, "inkwell") {
		t.Fatal("inkwell always runs through the gateway")
	}
}
