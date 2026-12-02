package owner

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"fennec/internal/board"
)

// FEN-555: Integrations list the external services connected to the user's
// account. The owner agent registers and updates them (including their
// self-drawn line SVG icon and linked Routine names).

var integrationTool = map[string]any{
	"name": "integration",
	"description": "Manage external services connected to this account (shown in the Integrations tab). " +
		"Integrations are backed by Routines (watcher tool), not a separate listener service. " +
		"action=list shows all registered integrations, their status, and linked routines. " +
		"action=upsert creates or updates an integration by id (e.g. discord, linear, github); omitted fields keep their existing values on update. " +
		"action=remove deletes an integration by id.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action":      map[string]any{"type": "string", "enum": []string{"list", "upsert", "remove"}},
			"id":          map[string]any{"type": "string", "description": "upsert, remove: lowercase slug with dashes, e.g. discord or github."},
			"title":       map[string]any{"type": "string", "description": "upsert: short display name, e.g. Discord."},
			"description": map[string]any{"type": "string", "description": "upsert: one-line description shown under the title."},
			"icon":        map[string]any{"type": "string", "description": "upsert: agent-drawn monochrome line SVG icon for this service. " + iconRules},
			"status":      map[string]any{"type": "string", "enum": []string{board.IntegrationConnected, board.IntegrationReauth, board.IntegrationDisconnected, board.IntegrationError}, "description": "upsert: connection state (connected, reauth, disconnected, error)."},
			"status_text": map[string]any{"type": "string", "description": "upsert: optional short note about the current connection state (e.g. session expired, last checked)."},
			"routines": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "upsert: linked Routine names (e.g. [\"discord-watch\"] in this project, or \"project-id/routine-name\" for another project).",
			},
		},
		"required":             []string{"action"},
		"additionalProperties": false,
	},
}

type integrationInput struct {
	Action      string    `json:"action"`
	ID          string    `json:"id"`
	Title       *string   `json:"title"`
	Description *string   `json:"description"`
	Icon        *string   `json:"icon"`
	Status      *string   `json:"status"`
	StatusText  *string   `json:"status_text"`
	Routines    *[]string `json:"routines"`
}

func (t Tools) integration(raw json.RawMessage) (string, error) {
	var in integrationInput
	if json.Unmarshal(raw, &in) != nil {
		return "", errors.New("invalid arguments")
	}
	id := strings.TrimSpace(strings.ToLower(in.ID))
	switch in.Action {
	case "list":
		f, err := t.Store.Integrations()
		if err != nil {
			return "", err
		}
		if len(f.Integrations) == 0 {
			return "No integrations registered.", nil
		}
		var b strings.Builder
		for _, item := range f.Integrations {
			fmt.Fprintf(&b, "- %s (%s): %s", item.Title, item.ID, item.Status)
			if item.StatusText != "" {
				fmt.Fprintf(&b, " — %s", item.StatusText)
			}
			if item.Description != "" {
				fmt.Fprintf(&b, " | %s", item.Description)
			}
			if len(item.Routines) > 0 {
				names := make([]string, 0, len(item.Routines))
				for _, r := range item.Routines {
					if r.Project == t.Project {
						names = append(names, r.Name)
					} else {
						names = append(names, r.Project+"/"+r.Name)
					}
				}
				fmt.Fprintf(&b, " [routines: %s]", strings.Join(names, ", "))
			}
			b.WriteString("\n")
		}
		return strings.TrimRight(b.String(), "\n"), nil
	case "upsert":
		if id == "" {
			return "", errors.New("upsert needs id")
		}
		var item board.Integration
		if f, err := t.Store.Integrations(); err == nil {
			for _, cur := range f.Integrations {
				if cur.ID == id {
					item = cur
					break
				}
			}
		}
		item.ID = id
		if in.Title != nil {
			item.Title = *in.Title
		}
		if in.Description != nil {
			item.Description = *in.Description
		}
		if in.Icon != nil {
			item.Icon = *in.Icon
		}
		if in.Status != nil {
			item.Status = *in.Status
		}
		if in.StatusText != nil {
			item.StatusText = *in.StatusText
		}
		if in.Routines != nil {
			refs := make([]board.IntegrationRoutineRef, 0, len(*in.Routines))
			for _, spec := range *in.Routines {
				spec = strings.TrimSpace(spec)
				if spec == "" {
					continue
				}
				project, name, ok := strings.Cut(spec, "/")
				if !ok {
					project, name = t.Project, spec
				}
				refs = append(refs, board.IntegrationRoutineRef{Project: strings.TrimSpace(project), Name: strings.TrimSpace(name)})
			}
			item.Routines = refs
		}
		saved, err := t.Store.UpsertIntegration(item)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Saved integration %s (%s): %s.", saved.Title, saved.ID, saved.Status), nil
	case "remove":
		if id == "" {
			return "", errors.New("remove needs id")
		}
		if err := t.Store.RemoveIntegration(id); err != nil {
			return "", err
		}
		return fmt.Sprintf("Removed integration %s.", id), nil
	default:
		return "", fmt.Errorf("unknown integration action %q", in.Action)
	}
}

func init() {
	toolList = append(toolList, integrationTool)
	ownerTools = append(ownerTools, map[string]any{"type": "function", "function": map[string]any{
		"name": integrationTool["name"], "description": integrationTool["description"], "parameters": integrationTool["inputSchema"],
	}})
}
