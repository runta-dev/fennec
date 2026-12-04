// Package integration routes the owner agent's scoped Integration reads.
package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"fennec/internal/analytics"
	"fennec/internal/discord"
	"fennec/internal/github"
	"fennec/internal/linear"
	"fennec/internal/notion"
)

func Call(ctx context.Context, home, service, action string, params map[string]any) (any, error) {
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
	case "fennec-analytics", "analytics":
		client, err := analytics.Load(analytics.DefaultConfigPath(home))
		if err != nil {
			return nil, err
		}
		opts := analytics.QueryOptions{
			Env:      text(params, "env"),
			Days:     number(params, "days"),
			From:     text(params, "from"),
			To:       text(params, "to"),
			Platform: text(params, "platform"),
			Client:   text(params, "client"),
			Channel:  text(params, "channel"),
			Event:    text(params, "event"),
			Limit:    number(params, "limit"),
		}
		switch action {
		case "status":
			return client.Status(ctx)
		case "events", "list":
			return client.Events(ctx, opts)
		case "users":
			return client.Users(ctx, opts)
		case "sql", "read":
			q := text(params, "sql")
			if q == "" {
				q = text(params, "query")
			}
			return client.SQLForEnv(ctx, opts.Env, q)
		}
	default:
		return nil, fmt.Errorf("integration %q is not supported", service)
	}
	return nil, fmt.Errorf("%s does not support action %q", service, action)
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
