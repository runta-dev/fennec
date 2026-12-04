package threadscheduler

import (
	"context"
	"fmt"
	"strings"

	"fennec/internal/board"
	"fennec/internal/setup"
)

// FEN-145: the composer's agent popover. Claude Code and Codex take a model
// and effort at launch, Kimi Code and Cursor a model (FEN-743, see
// LaunchArguments), so the other agents offer just their default.
func init() {
	board.AgentModels = composerAgents
	board.ModelCheck = checkModel
}

// modelAgents are the agents a thread can name a model for.
var modelAgents = map[string]bool{"claude": true, "codex": true, "kimi": true, "cursor": true}

// checkModel refuses a model the agent can't run here (FEN-743): an agent
// that takes no model, or a model missing from the agent's own list. The
// answer names the models it does have.
func checkModel(home, agent, model string) error {
	if !modelAgents[agent] {
		return fmt.Errorf("%s doesn't take a model; leave the model empty to use its default", agent)
	}
	item, ok := agentModels(context.Background(), home, agent)
	if !ok {
		return fmt.Errorf("can't read %s's models on this computer, so %q can't be checked; leave the model empty to use its default", agent, model)
	}
	ids := []string{}
	for _, m := range item.Models {
		if m.ID == "" {
			continue
		}
		if m.ID == model {
			return nil
		}
		ids = append(ids, m.ID)
	}
	// Claude Code also takes full model names its alias list doesn't show.
	if agent == "claude" && strings.HasPrefix(model, "claude-") && setup.NativeModelFamily(agent, model) {
		return nil
	}
	if len(ids) == 0 {
		return fmt.Errorf("%s has no models to choose from here; leave the model empty to use its default", agent)
	}
	return fmt.Errorf("%s has no model %q; choose one of: %s", agent, model, strings.Join(ids, ", "))
}

type composerAgent struct {
	Agent  string                    `json:"agent"`
	Model  string                    `json:"model,omitempty"`
	Effort string                    `json:"effort,omitempty"`
	Models []setup.NativeModelChoice `json:"models"`
}

var (
	claudeEfforts = []string{"low", "medium", "high", "xhigh", "max"}
	// Before Codex has written its models cache, offer its usual levels.
	codexEfforts = []string{"low", "medium", "high", "xhigh"}
)

func composerAgents(ctx context.Context, home string) any {
	ready := setup.CloudAgents(home)
	out := []composerAgent{}
	for _, agent := range setup.CloudAgentIDs {
		if !ready[agent].Ready {
			continue
		}
		item, _ := agentModels(ctx, home, agent)
		out = append(out, item)
	}
	return out
}

// agentModels is one agent's entry in the list; ok is false when the agent
// has models to choose from but they could not be read.
func agentModels(ctx context.Context, home, agent string) (composerAgent, bool) {
	item := composerAgent{Agent: agent, Models: []setup.NativeModelChoice{{ID: "", Name: "Default"}}}
	if !modelAgents[agent] {
		return item, true
	}
	ok := true
	// Kimi Code only knows the models of the configuration its launch reads
	// (Magpie's or its own account's); Claude Code and Codex keep their list.
	models := setup.NativeModels
	if agent == "kimi" {
		models = func(ctx context.Context, home, agent string, _ bool) (setup.NativeModelState, error) {
			return setup.LaunchModels(ctx, home, agent)
		}
	}
	if state, err := models(ctx, home, agent, false); err == nil {
		item.Model, item.Effort, item.Models = state.Model, state.Effort, state.Models
	} else {
		ok = false
	}
	if agent == "codex" && item.Model != "" {
		known := false
		for _, m := range item.Models {
			known = known || m.ID == item.Model
		}
		if !known {
			item.Models = append(item.Models, setup.NativeModelChoice{ID: item.Model, Name: item.Model, Efforts: codexEfforts})
		}
	}
	for i := range item.Models {
		m := &item.Models[i]
		if agent == "claude" && len(m.Efforts) == 0 && m.ID != "haiku" {
			m.Efforts = claudeEfforts
		}
	}
	if agent == "codex" && len(item.Models) > 0 && len(item.Models[0].Efforts) == 0 && len(item.Models) == 1 {
		item.Models[0].Efforts = codexEfforts
	}
	// Default runs the configured model: offer its efforts.
	if len(item.Models) > 0 && item.Models[0].ID == "" && len(item.Models[0].Efforts) == 0 {
		for _, m := range item.Models[1:] {
			if m.ID == item.Model || item.Model == "" && len(m.Efforts) > 0 {
				item.Models[0].Efforts = m.Efforts
				break
			}
		}
	}
	return item, ok
}
