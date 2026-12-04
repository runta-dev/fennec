package threadscheduler

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/board"
)

// kimiHome is a home whose cloud Kimi Code knows two models.
func kimiHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, ".local/fennec/native/kimi")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(home, ".local"), filepath.Join(home, ".local/fennec"), filepath.Join(home, ".local/fennec/native")} {
		os.Chmod(d, 0o700)
	}
	config := "[models.'kimi-code/k3']\ndisplay_name = 'K3'\nmodel = 'k3'\nprovider = 'managed:kimi-code'\n\n" +
		"[models.'kimi-code/kimi-for-coding']\ndisplay_name = 'K2.8'\nmodel = 'kimi-for-coding'\nprovider = 'managed:kimi-code'\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

// FEN-743: a model is checked against the agent's own list, and a refusal
// says which models there are instead of starting on another one.
func TestModelCheckUsesTheAgentsOwnModels(t *testing.T) {
	home := kimiHome(t)
	if err := checkModel(home, "kimi", "kimi-code/k3"); err != nil {
		t.Fatalf("listed Kimi model refused: %v", err)
	}
	err := checkModel(home, "kimi", "kimi-code/k9")
	if err == nil || !strings.Contains(err.Error(), "kimi-code/k3") || !strings.Contains(err.Error(), "kimi-code/kimi-for-coding") {
		t.Fatalf("unknown Kimi model: %v", err)
	}
	if err := checkModel(home, "grok", "anything"); err == nil || !strings.Contains(err.Error(), "doesn't take a model") {
		t.Fatalf("agent without models: %v", err)
	}
	// The cloud's list for /v1/agents offers Kimi's models too.
	item, ok := agentModels(t.Context(), home, "kimi")
	if !ok || len(item.Models) != 3 || item.Models[1].ID != "kimi-code/k3" {
		t.Fatalf("kimi models %+v ok=%v", item.Models, ok)
	}
}

// FEN-743: the board refuses a thread whose model its agent can't run, with
// the reason, and files one it can with that model.
func TestBoardRefusesAModelItsAgentLacks(t *testing.T) {
	store := board.Store{Home: kimiHome(t), Role: "cloud"}
	project, err := store.CreateProject(board.Project{Name: "Models", Agents: []string{"kimi"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateRequestWith(project.ID, "me", "Work", "Do it", nil, board.Choice{Agent: "kimi", Model: "kimi-code/k9"})
	var refused *board.ChoiceError
	if !errors.As(err, &refused) || !errors.Is(err, board.ErrInvalid) || !strings.Contains(refused.Reason, "no model \"kimi-code/k9\"") {
		t.Fatalf("unknown model: %v", err)
	}
	if _, err = store.CreateRequestWith(project.ID, "me", "Work", "Do it", nil, board.Choice{Model: "kimi-code/k3"}); !errors.As(err, &refused) || !strings.Contains(refused.Reason, "needs an agent") {
		t.Fatalf("model without agent: %v", err)
	}
	r, err := store.CreateRequestWith(project.ID, "me", "Work", "Do it", nil, board.Choice{Agent: "kimi", Model: "kimi-code/k3"})
	if err != nil || r.Agent != "kimi" || r.Model != "kimi-code/k3" {
		t.Fatalf("listed model: %+v %v", r, err)
	}
}

// magpieKimiHome is a home where Kimi Code starts through Magpie: its models
// are those of ~/.kimi-code/config.toml, not of its own account.
func magpieKimiHome(t *testing.T) string {
	t.Helper()
	t.Setenv("KIMI_CODE_HOME", "")
	home := kimiHome(t)
	if err := os.WriteFile(filepath.Join(home, ".local/fennec/agent-mode.json"), []byte(`{"native":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".kimi-code")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := "default_model = 'magpie/group/never-stuck'\n\n[providers.magpie]\nbase_url = 'http://127.0.0.1:3425/v1'\ntype = 'kimi'\n\n" +
		"[models.'magpie/group/never-stuck']\ndisplay_name = 'Never stuck'\nmodel = 'group/never-stuck'\nprovider = 'magpie'\n\n" +
		"[models.'magpie/kimi-code/k3.1-pro']\ndisplay_name = 'K3.1 Pro'\nmodel = 'kimi-code/k3.1-pro'\nprovider = 'magpie'\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

// FEN-743 (MOD-4): a Kimi Code launched through Magpie reads its own
// config.toml, so a model from Kimi's account list ("kimi-code/k3") made it
// fail with "not configured in config.toml". The check and the run's default
// follow the configuration the launch reads.
func TestKimiThroughMagpieUsesTheGatewayModels(t *testing.T) {
	home := magpieKimiHome(t)
	err := checkModel(home, "kimi", "kimi-code/k3")
	if err == nil || !strings.Contains(err.Error(), "magpie/kimi-code/k3.1-pro") {
		t.Fatalf("account model through Magpie: %v", err)
	}
	if err := checkModel(home, "kimi", "magpie/kimi-code/k3.1-pro"); err != nil {
		t.Fatalf("gateway model refused: %v", err)
	}
	item, ok := agentModels(t.Context(), home, "kimi")
	if !ok || item.Model != "magpie/group/never-stuck" || len(item.Models) != 3 {
		t.Fatalf("kimi list %+v ok=%v", item, ok)
	}
}

// Cursor takes a model too: it is checked against `cursor-agent --list-models`.
func TestModelCheckCursor(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	dir := filepath.Join(home, ".local/fennec/native")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(home, ".local"), filepath.Join(home, ".local/fennec"), dir} {
		os.Chmod(d, 0o700)
	}
	if err := os.WriteFile(filepath.Join(dir, "env.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf '\\033[1mAvailable models\\033[0m\\nauto - Auto\\ngemini-4-neon-high - Gemini 4 Neon High (default)\\nclaude-opus-5-5-medium - Claude Opus 5.5 1M\\n'\n"
	if err := os.WriteFile(filepath.Join(bin, "cursor-agent"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if err := checkModel(home, "cursor", "gemini-4-neon-high"); err != nil {
		t.Fatalf("listed Cursor model refused: %v", err)
	}
	err := checkModel(home, "cursor", "gemini-9")
	if err == nil || !strings.Contains(err.Error(), "gemini-4-neon-high") || !strings.Contains(err.Error(), "claude-opus-5-5-medium") {
		t.Fatalf("unknown Cursor model: %v", err)
	}
}
