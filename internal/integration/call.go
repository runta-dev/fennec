// Package integration routes the owner agent's scoped Integration reads.
package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"fennec/internal/discord"
	"fennec/internal/github"
	"fennec/internal/integrationcatalog"
	"fennec/internal/linear"
	"fennec/internal/notion"
)

func Call(ctx context.Context, home, service, action string, params map[string]any) (any, error) {
	return CallForProject(ctx, home, "", service, action, params)
}

// CallForProject routes built-in Integrations and optional project-local external CLI Integrations.
func CallForProject(ctx context.Context, home, project, service, action string, params map[string]any) (any, error) {
	service = strings.ToLower(strings.TrimSpace(service))
	action = strings.ToLower(strings.TrimSpace(action))
	switch service {
	case "discord":
		switch action {
		case "status", "list":
			return discord.WebRead(ctx, discord.WebReadOptions{Home: home})
		case "read":
			return discord.WebRead(ctx, discord.WebReadOptions{
				Home: home, ChannelID: text(params, "channel_id"), Conversation: text(params, "conversation"), Limit: number(params, "limit"),
			})
		}
	case "linear":
		client, err := linear.Load(linear.ConfigPath(home))
		if err != nil {
			return nil, err
		}
		switch action {
		case "status":
			return client.Viewer(ctx)
		case "list", "search":
			return client.Issues(ctx, text(params, "query"), number(params, "limit"))
		case "read":
			return client.Issue(ctx, text(params, "issue"))
		}
	case "notion":
		configPath := notion.DefaultConfigPath(home)
		cfg, err := notion.LoadConfig(configPath)
		if err != nil {
			return nil, err
		}
		backend, err := notion.NewBackend(cfg, configPath)
		if err != nil {
			return nil, err
		}
		switch action {
		case "status":
			return backend.Verify(ctx)
		case "read":
			pageID := text(params, "page_id")
			if pageID == "" {
				return nil, errors.New("notion read needs page_id")
			}
			page, err := backend.GetPage(ctx, pageID)
			if err != nil {
				return nil, err
			}
			comments, err := backend.ListComments(ctx, page.ID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"page": page, "comments": comments}, nil
		case "list", "search":
			pages, databases, err := backend.Discover(ctx, 100, 100)
			if err != nil {
				return nil, err
			}
			needle := strings.ToLower(text(params, "query"))
			if needle != "" {
				var matchedPages []notion.PageSummary
				for _, page := range pages {
					if strings.Contains(strings.ToLower(page.Title+" "+page.Snippet), needle) {
						matchedPages = append(matchedPages, page)
					}
				}
				var matchedDatabases []notion.DatabaseSummary
				for _, database := range databases {
					if strings.Contains(strings.ToLower(database.Title), needle) {
						matchedDatabases = append(matchedDatabases, database)
					}
				}
				pages, databases = matchedPages, matchedDatabases
			}
			return map[string]any{"pages": pages, "databases": databases}, nil
		}
	case "github":
		client := github.Client{}
		switch action {
		case "status":
			return client.Status(ctx)
		case "read":
			return client.Read(ctx, text(params, "repo"), number(params, "number"), boolean(params, "pull"))
		case "list", "search":
			return client.List(ctx, text(params, "repo"), text(params, "query"), number(params, "limit"), boolean(params, "pull"))
		}
	default:
		if local, ok := integrationcatalog.FindLocal(home, project, service); ok {
			return callLocalCLI(ctx, local, action, params)
		}
		return nil, fmt.Errorf("integration %q is not supported", service)
	}
	return nil, fmt.Errorf("%s does not support action %q", service, action)
}

func callLocalCLI(ctx context.Context, local integrationcatalog.LocalIntegration, action string, params map[string]any) (any, error) {
	if len(local.Actions) > 0 && !slices.Contains(local.Actions, action) {
		return nil, fmt.Errorf("%s does not support action %q", local.Service, action)
	}
	args := make([]string, 0, len(local.Args)+2)
	args = append(args, local.Args...)
	args = append(args, "--action", action)
	if params == nil {
		params = map[string]any{}
	}
	payload, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, local.Command, args...)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s %s: %s", local.Service, action, msg)
	}
	raw := bytes.TrimSpace(stdout.Bytes())
	if len(raw) == 0 {
		return map[string]any{}, nil
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%s %s returned invalid JSON: %w", local.Service, action, err)
	}
	return out, nil
}

func text(params map[string]any, key string) string {
	value, _ := params[key].(string)
	return strings.TrimSpace(value)
}

func number(params map[string]any, key string) int {
	switch value := params[key].(type) {
	case float64:
		return int(value)
	case int:
		return value
	case string:
		var result int
		_, _ = fmt.Sscanf(value, "%d", &result)
		return result
	default:
		return 0
	}
}

func boolean(params map[string]any, key string) bool {
	value, _ := params[key].(bool)
	return value
}
