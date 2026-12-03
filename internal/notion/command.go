package notion

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Command handles `fennec-terminal notion <poll|reply|read|search|status|auth-start|login-token|tools>`.
func Command(ctx context.Context, home string, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: fennec-terminal notion <poll|reply|read|search|status|auth-start|login-token|tools> [flags]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "poll":
		return pollCommand(ctx, home, rest, stdout)
	case "reply":
		return replyCommand(ctx, home, rest, stdin, stdout)
	case "read":
		return readCommand(ctx, home, rest, stdout)
	case "search":
		return searchCommand(ctx, home, rest, stdout)
	case "status":
		return statusCommand(ctx, home, rest, stdout)
	case "auth-start":
		return authStartCommand(ctx, home, rest, stdout)
	case "login-token":
		return loginTokenCommand(ctx, home, rest, stdin, stdout)
	case "tools":
		return toolsCommand(ctx, home, rest, stdout)
	default:
		return fmt.Errorf("notion: unknown subcommand %q (expected poll, reply, read, search, status, auth-start, login-token, or tools)", sub)
	}
}

func pollCommand(ctx context.Context, home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("notion poll", flag.ContinueOnError)
	configPath := fs.String("config", DefaultConfigPath(home), "path to notion config json")
	defaultState := DefaultStatePath(home)
	if stateDir := strings.TrimSpace(os.Getenv("FENNEC_TRIGGER_STATE")); stateDir != "" {
		defaultState = filepath.Join(stateDir, "notion-state.json")
	}
	statePath := fs.String("state", defaultState, "path to notion poll state json")
	project := fs.String("project", strings.TrimSpace(os.Getenv("FENNEC_PROJECT")), "project id for watcher status updates")
	watcher := fs.String("watcher", strings.TrimSpace(os.Getenv("FENNEC_TRIGGER")), "watcher name for status updates")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return Poll(ctx, PollOptions{
		Home:       home,
		ConfigPath: *configPath,
		StatePath:  *statePath,
		Project:    *project,
		Watcher:    *watcher,
	}, stdout)
}

func replyCommand(ctx context.Context, home string, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("notion reply", flag.ContinueOnError)
	configPath := fs.String("config", DefaultConfigPath(home), "path to notion config json")
	statePath := fs.String("state", DefaultStatePath(home), "path to notion state json")
	pageID := fs.String("page", "", "Notion page ID or URL")
	discussionID := fs.String("discussion", "", "optional Notion discussion ID to reply within")
	textFlag := fs.String("text", "", "comment text (reads stdin when empty)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	text := strings.TrimSpace(*textFlag)
	if text == "" {
		raw, err := io.ReadAll(io.LimitReader(stdin, 64<<10))
		if err != nil {
			return err
		}
		text = strings.TrimSpace(string(raw))
	}
	if text == "" {
		return errors.New("notion reply: empty text (pass --text or pipe on stdin)")
	}
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	backend, err := NewBackend(cfg, *configPath)
	if err != nil {
		return err
	}
	res, err := backend.CreateComment(ctx, strings.TrimSpace(*pageID), strings.TrimSpace(*discussionID), text)
	if err != nil {
		return err
	}
	recordOwnComment(*statePath, res.CommentID)
	return json.NewEncoder(stdout).Encode(res)
}

func readCommand(ctx context.Context, home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("notion read", flag.ContinueOnError)
	configPath := fs.String("config", DefaultConfigPath(home), "path to notion config json")
	pageID := fs.String("page", "", "Notion page ID or URL")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*pageID) == "" {
		return errors.New("notion read: --page is required")
	}
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	backend, err := NewBackend(cfg, *configPath)
	if err != nil {
		return err
	}
	page, err := backend.GetPage(ctx, *pageID)
	if err != nil {
		return err
	}
	comments, err := backend.ListComments(ctx, page.ID)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(map[string]any{"page": page, "comments": comments})
}

func searchCommand(ctx context.Context, home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("notion search", flag.ContinueOnError)
	configPath := fs.String("config", DefaultConfigPath(home), "path to notion config json")
	query := fs.String("query", "", "case-insensitive title filter")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	backend, err := NewBackend(cfg, *configPath)
	if err != nil {
		return err
	}
	pages, databases, err := backend.Discover(ctx, 100, 100)
	if err != nil {
		return err
	}
	needle := strings.ToLower(strings.TrimSpace(*query))
	if needle != "" {
		pages = slices.DeleteFunc(pages, func(page PageSummary) bool {
			return !strings.Contains(strings.ToLower(page.Title+" "+page.Snippet), needle)
		})
		databases = slices.DeleteFunc(databases, func(database DatabaseSummary) bool {
			return !strings.Contains(strings.ToLower(database.Title), needle)
		})
	}
	return json.NewEncoder(stdout).Encode(map[string]any{"pages": pages, "databases": databases})
}

func statusCommand(ctx context.Context, home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("notion status", flag.ContinueOnError)
	configPath := fs.String("config", DefaultConfigPath(home), "path to notion config json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	backend, err := NewBackend(cfg, *configPath)
	if err != nil {
		return err
	}
	id, err := backend.Verify(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(map[string]any{
		"connected":      true,
		"auth_mode":      id.AuthMode,
		"user_id":        id.UserID,
		"user_name":      id.UserName,
		"workspace_name": id.WorkspaceName,
		"databases":      len(cfg.Databases),
		"pages":          len(cfg.Pages),
		"auto_discover":  cfg.AutoDiscoverEnabled(),
	})
}

func authStartCommand(ctx context.Context, home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("notion auth-start", flag.ContinueOnError)
	configPath := fs.String("config", DefaultConfigPath(home), "path to notion config json")
	port := fs.Int("port", 0, "local 127.0.0.1 callback port (0 picks a free port)")
	timeout := fs.Duration("timeout", 15*time.Minute, "time to wait for OAuth callback")
	urlFile := fs.String("url-file", "", "optional file path where the authorization JSON is written immediately")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := StartOAuthFlow(ctx, OAuthFlowOptions{
		ConfigPath: *configPath,
		Port:       *port,
		Timeout:    *timeout,
		OnAuthURL: func(authURL, callbackURL string, expiresAt time.Time) {
			info := map[string]string{
				"status":       "awaiting_authorization",
				"auth_url":     authURL,
				"callback_url": callbackURL,
				"expires_at":   expiresAt.UTC().Format(time.RFC3339),
			}
			b, _ := json.Marshal(info)
			if strings.TrimSpace(*urlFile) != "" {
				_ = os.WriteFile(*urlFile, append(b, '\n'), 0600)
			}
			_, _ = stdout.Write(append(b, '\n'))
		},
	})
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(map[string]any{
		"status":    "authorized",
		"auth_mode": cfg.EffectiveAuthMode(),
	})
}

func loginTokenCommand(ctx context.Context, home string, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("notion login-token", flag.ContinueOnError)
	configPath := fs.String("config", DefaultConfigPath(home), "path to notion config json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, 4096))
	if err != nil {
		return err
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return errors.New("notion login-token: pipe the Notion integration token on stdin")
	}
	existing, _ := LoadConfig(*configPath)
	existing.AuthMode = AuthModeAPIToken
	existing.APIToken = token
	client, err := NewRESTClient(existing)
	if err != nil {
		return err
	}
	id, err := client.Verify(ctx)
	if err != nil {
		return err
	}
	existing.UserID = id.UserID
	existing.UserName = id.UserName
	existing.WorkspaceName = id.WorkspaceName
	if err := SaveConfig(*configPath, existing); err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(map[string]any{
		"status":         "connected",
		"auth_mode":      AuthModeAPIToken,
		"user_name":      id.UserName,
		"workspace_name": id.WorkspaceName,
	})
}

func toolsCommand(ctx context.Context, home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("notion tools", flag.ContinueOnError)
	configPath := fs.String("config", DefaultConfigPath(home), "path to notion config json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	client, err := NewMCPClient(cfg, *configPath)
	if err != nil {
		return err
	}
	if _, err := client.Verify(ctx); err != nil {
		return err
	}
	tools, err := client.ListTools(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(map[string]any{"tools": tools})
}
