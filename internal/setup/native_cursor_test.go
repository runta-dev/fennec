package setup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What `cursor-agent --list-models` prints: a header, escape sequences, a
// (default) and a (current) marker, and a zero-width space after one name.
const cursorListing = "\x1b[2K\x1b[1G\x1b[1mAvailable models\x1b[0m\r\n\r\n" +
	"auto - Auto\r\n" +
	"composer-2.5 - Composer 2.5  (default)\n" +
	"\x1b[32mgemini-4-neon-high\x1b[0m - Gemini 4 Neon High\u200b\n" +
	"claude-opus-5-5-medium - Claude Opus 5.5 1M (current)\n" +
	"gemini-4-neon-high - duplicate\n" +
	"Tip: use --model to pick - one\n" +
	"Bad_ID - Not a model id\n" +
	"\n\x1b[0m"

func cursorHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	nativeFixture(t, home, ".local/fennec/native/env.json", `{}`)
	previous := cursorListRunner
	cursorListRunner = func(context.Context, string) (string, error) { return cursorListing, nil }
	t.Cleanup(func() { cursorListRunner = previous })
	return home
}

func TestParseCursorModels(t *testing.T) {
	models := parseCursorModels(cursorListing)
	want := []NativeModelChoice{
		{ID: "auto", Name: "Auto", Provider: "cursor"},
		{ID: "composer-2.5", Name: "Composer 2.5", Provider: "cursor"},
		{ID: "gemini-4-neon-high", Name: "Gemini 4 Neon High", Provider: "cursor"},
		{ID: "claude-opus-5-5-medium", Name: "Claude Opus 5.5 1M", Provider: "cursor"},
	}
	if len(models) != len(want) {
		t.Fatalf("%+v", models)
	}
	for i := range want {
		if models[i].ID != want[i].ID || models[i].Name != want[i].Name || len(models[i].Efforts) != 0 {
			t.Fatalf("model %d: %+v, want %+v", i, models[i], want[i])
		}
	}
}

func TestCursorNativeModelsAndSet(t *testing.T) {
	ctx, home := context.Background(), cursorHome(t)
	state, err := NativeModels(ctx, home, "cursor", false)
	if err != nil || state.Model != "" || len(state.Models) != 5 || state.Models[0].ID != "" {
		t.Fatalf("%+v %v", state, err)
	}
	state, err = SetNativeModel(ctx, home, NativeModelSelection{Agent: "cursor", Model: "gemini-4-neon-high"})
	if err != nil || state.Model != "gemini-4-neon-high" || CursorLaunchModel(home) != "gemini-4-neon-high" {
		t.Fatalf("%+v %v", state, err)
	}
	if _, err = os.Stat(filepath.Join(home, ".local/fennec/native", cursorModelFile)); err != nil {
		t.Fatal(err)
	}
	if _, err = SetNativeModel(ctx, home, NativeModelSelection{Agent: "cursor", Model: "no-such-model"}); err == nil || !strings.Contains(err.Error(), "not in this agent's native model list") {
		t.Fatalf("unknown model: %v", err)
	}
	if _, err = SetNativeModel(ctx, home, NativeModelSelection{Agent: "cursor", Model: "claude-opus-5-5-medium", Effort: "high"}); err == nil || !strings.Contains(err.Error(), "effort") {
		t.Fatalf("effort: %v", err)
	}
	if CursorLaunchModel(home) != "gemini-4-neon-high" {
		t.Fatal("a refused choice changed the model")
	}
	state, err = SetNativeModel(ctx, home, NativeModelSelection{Agent: "cursor"})
	if err != nil || state.Model != "" || CursorLaunchModel(home) != "" {
		t.Fatalf("default: %+v %v", state, err)
	}
}

// The listing runs the CLI found on PATH, with a bounded, defensive parse.
func TestCursorListRunsTheCLI(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	nativeFixture(t, home, ".local/fennec/native/env.json", `{}`)
	script := "#!/bin/sh\n[ \"$1\" = --list-models ] || exit 2\nprintf 'Available models\\n\\033[1mauto\\033[0m - Auto\\ngpt-5.6-sol-high - GPT 5.6\\n'\n"
	if err := os.WriteFile(filepath.Join(bin, "cursor-agent"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	models, err := cursorListedModels(context.Background(), home, true)
	if err != nil || len(models) != 2 || models[1].ID != "gpt-5.6-sol-high" {
		t.Fatalf("%+v %v", models, err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err = cursorListedModels(context.Background(), t.TempDir(), true); err == nil {
		t.Fatal("missing CLI listed models")
	}
}
