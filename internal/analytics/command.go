package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fennec/internal/board"
	"fennec/internal/integrationcatalog"
	"fennec/internal/monitorutil"
)

const defaultAnalyticsIcon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"><line x1="18" y1="20" x2="18" y2="10"/><line x1="12" y1="20" x2="12" y2="4"/><line x1="6" y1="20" x2="6" y2="14"/></svg>`

// DefaultBinaryPath returns the standalone CLI install location on the cloud computer.
func DefaultBinaryPath(home string) string {
	return filepath.Join(home, ".local", "bin", "fennec-analytics")
}

// LocalIntegrationSpec returns the project-local integration manifest entry for Fennec Analytics.
func LocalIntegrationSpec(binPath string) integrationcatalog.LocalIntegration {
	return integrationcatalog.LocalIntegration{
		Service: "fennec-analytics",
		Title:   "Fennec Analytics",
		Command: binPath,
		Args:    []string{"call"},
		Tools:   []string{"analytics status", "analytics events", "analytics users", "analytics sql"},
		Description: "Fennec Analytics (service=fennec-analytics): action=events queries weighted event counts; " +
			"action=users queries active installs and signed-in accounts (accepts env=prod|integration|test|all to select fennec_telemetry vs fennec_telemetry_integration vs fennec_telemetry_test, plus days, from, to, platform, client, channel, event, limit); " +
			"action=sql runs one read-only SELECT/WITH query via sql or query (optional env substitutes {{dataset}}).",
		Actions: []string{"status", "events", "users", "sql"},
		Properties: map[string]map[string]any{
			"sql":      {"type": "string", "description": "Read-only SELECT or WITH SQL query for fennec-analytics"},
			"env":      {"type": "string", "enum": []string{"prod", "integration", "test", "all"}},
			"days":     {"type": "integer", "minimum": 0, "maximum": 365},
			"from":     {"type": "string", "description": "Start date (YYYY-MM-DD or RFC3339)"},
			"to":       {"type": "string", "description": "End date (YYYY-MM-DD or RFC3339)"},
			"platform": {"type": "string", "enum": []string{"darwin", "linux", "ios"}},
			"client":   {"type": "string", "enum": []string{"menubar", "desktop", "ios", "cli", "cloud"}},
			"channel":  {"type": "string", "enum": []string{"stable", "nightly", "dev"}},
			"event":    {"type": "string"},
		},
	}
}

// Command dispatches `fennec-analytics <subcommand>`.
func Command(ctx context.Context, home string, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		return errors.New("usage: fennec-analytics <status|events|users|sql|check|configure|setup|call> [flags]")
	}
	sub := args[0]
	fs := flag.NewFlagSet("fennec-analytics "+sub, flag.ContinueOnError)
	configPath := fs.String("config", DefaultConfigPath(home), "path to private analytics config json")

	switch sub {
	case "status":
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		client, err := Load(*configPath)
		if err != nil {
			return err
		}
		res, err := client.Status(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(res)

	case "events", "users":
		env := fs.String("env", "prod", "environment: prod, integration, test, or all")
		days := fs.Int("days", 0, "lookback window in days (0 = all available)")
		from := fs.String("from", "", "start date/time (YYYY-MM-DD or RFC3339)")
		to := fs.String("to", "", "end date/time (YYYY-MM-DD or RFC3339)")
		platform := fs.String("platform", "", "OS filter: darwin, linux, or ios")
		clientFilter := fs.String("client", "", "client filter: menubar, desktop, ios, cli, or cloud")
		channel := fs.String("channel", "", "channel filter: stable, nightly, or dev")
		event := fs.String("event", "", "event name filter (events only)")
		limit := fs.Int("limit", defaultLimit, "maximum breakdown rows")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		client, err := Load(*configPath)
		if err != nil {
			return err
		}
		opts := QueryOptions{
			Env:      *env,
			Days:     *days,
			From:     *from,
			To:       *to,
			Platform: *platform,
			Client:   *clientFilter,
			Channel:  *channel,
			Event:    *event,
			Limit:    *limit,
		}
		var result any
		if sub == "events" {
			result, err = client.Events(ctx, opts)
		} else {
			result, err = client.Users(ctx, opts)
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(result)

	case "sql":
		env := fs.String("env", "", "optional environment (prod, integration, test) for {{dataset}} substitution")
		query := fs.String("query", "", "read-only SELECT or WITH SQL query")
		sqlFlag := fs.String("sql", "", "alias for --query")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		q := strings.TrimSpace(*query)
		if q == "" {
			q = strings.TrimSpace(*sqlFlag)
		}
		if q == "" && fs.NArg() > 0 {
			q = strings.TrimSpace(strings.Join(fs.Args(), " "))
		}
		if q == "" {
			return errors.New("analytics sql: --query is required")
		}
		client, err := Load(*configPath)
		if err != nil {
			return err
		}
		res, err := client.SQLForEnv(ctx, *env, q)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(res)

	case "check":
		project := fs.String("project", strings.TrimSpace(os.Getenv("FENNEC_PROJECT")), "project ID for connection status")
		watcher := fs.String("watcher", strings.TrimSpace(os.Getenv("FENNEC_TRIGGER")), "watcher name for connection status")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return runCheck(ctx, home, *configPath, *project, *watcher, stdout)

	case "configure":
		accountID := fs.String("account-id", "", "Cloudflare account ID")
		authMode := fs.String("auth-mode", AuthModeAPIToken, "authentication mode: api_token or wrangler_oauth")
		wranglerConfig := fs.String("wrangler-config", DefaultWranglerConfigPath(home), "path to Wrangler default.toml when auth-mode=wrangler_oauth")
		dataset := fs.String("dataset", DefaultDataset, "production Analytics Engine dataset")
		integrationDataset := fs.String("integration-dataset", DefaultIntegrationDataset, "integration Analytics Engine dataset")
		testDataset := fs.String("test-dataset", DefaultTestDataset, "test Analytics Engine dataset")
		apiBase := fs.String("api-base", DefaultAPIBase, "Cloudflare API base URL")
		verify := fs.Bool("verify", true, "verify token against Analytics Engine SQL API before saving")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if strings.TrimSpace(*accountID) == "" {
			return errors.New("analytics configure: --account-id is required")
		}
		mode := strings.ToLower(strings.TrimSpace(*authMode))
		cfg := Config{
			AuthMode:           mode,
			AccountID:          strings.TrimSpace(*accountID),
			Dataset:            strings.TrimSpace(*dataset),
			IntegrationDataset: strings.TrimSpace(*integrationDataset),
			TestDataset:        strings.TrimSpace(*testDataset),
			APIBase:            strings.TrimRight(strings.TrimSpace(*apiBase), "/"),
		}
		switch mode {
		case AuthModeAPIToken:
			rawToken, err := io.ReadAll(io.LimitReader(stdin, 16<<10))
			if err != nil {
				return errors.New("analytics configure: failed reading token from stdin")
			}
			token := strings.TrimSpace(string(rawToken))
			if token == "" {
				return errors.New("analytics configure: provide read-only Cloudflare API token on stdin")
			}
			cfg.APIToken = token
		case AuthModeWrangler:
			cfg.WranglerConfig = strings.TrimSpace(*wranglerConfig)
		default:
			return fmt.Errorf("analytics configure: unsupported auth-mode %q", mode)
		}
		client, err := NewClient(cfg)
		if err != nil {
			return err
		}
		var status StatusResult
		if *verify {
			status, err = client.Status(ctx)
			if err != nil {
				return err
			}
		}
		if err := SaveConfig(*configPath, cfg); err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(map[string]any{
			"saved":               true,
			"auth_mode":           cfg.AuthMode,
			"account_id":          cfg.AccountID,
			"dataset":             cfg.Dataset,
			"integration_dataset": cfg.IntegrationDataset,
			"verified":            *verify,
			"status":              status,
		})

	case "call":
		action := fs.String("action", "", "integration action: status, events, users, or sql")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		return runCall(ctx, *configPath, *action, stdin, stdout)

	case "setup":
		project := fs.String("project", strings.TrimSpace(os.Getenv("FENNEC_PROJECT")), "project ID to register the integration on")
		watcherName := fs.String("watcher", "fennec-analytics", "watcher name")
		binaryPath := fs.String("binary", DefaultBinaryPath(home), "path to standalone fennec-analytics binary")
		updateExisting := fs.Bool("update", false, "update existing monitor command and local integration manifest")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		proj := strings.TrimSpace(*project)
		if proj == "" {
			return errors.New("fennec-analytics setup: --project is required")
		}
		client, err := Load(*configPath)
		if err != nil {
			return err
		}
		status, err := client.Status(ctx)
		if err != nil {
			return err
		}
		binPath := strings.TrimSpace(*binaryPath)
		if binPath == "" {
			binPath = DefaultBinaryPath(home)
		}
		if err := integrationcatalog.UpsertLocal(home, proj, LocalIntegrationSpec(binPath)); err != nil {
			return err
		}
		cmd := fmt.Sprintf("%q check --project %q --watcher %q", binPath, proj, strings.TrimSpace(*watcherName))
		store := board.Store{Home: home, Role: "cloud"}
		file, err := store.Watchers(proj)
		if err != nil {
			return err
		}
		if existing := file.Find(strings.TrimSpace(*watcherName)); existing != nil {
			if !*updateExisting {
				return errors.New("fennec-analytics setup: monitor already exists (pass --update to update command)")
			}
			_, err := store.UpdateWatcher(proj, existing.Name, func(w *board.Watcher) {
				w.Service = "fennec-analytics"
				w.ServiceTitle = "Fennec Analytics"
				w.Events = "not_applicable"
				w.Watch.Kind = board.WatchScript
				w.Watch.Run = cmd
				w.Connection = "connected"
				w.ConnectionNote = fmt.Sprintf("Read-only Analytics Engine SQL API verified (%s)", status.Dataset)
			})
			if err != nil {
				return err
			}
			return json.NewEncoder(stdout).Encode(map[string]any{
				"monitor":    existing.Name,
				"updated":    true,
				"binary":     binPath,
				"connection": "connected",
				"events":     "not_applicable",
			})
		}
		watcher := board.Watcher{
			Name:           strings.TrimSpace(*watcherName),
			Title:          "Fennec Analytics",
			Service:        "fennec-analytics",
			ServiceTitle:   "Fennec Analytics",
			Icon:           defaultAnalyticsIcon,
			What:           "Verify read-only Cloudflare Analytics Engine SQL API credentials",
			Connection:     "connected",
			ConnectionNote: fmt.Sprintf("Read-only Analytics Engine SQL API verified (%s)", status.Dataset),
			Events:         "not_applicable",
			Watch:          board.WatchSource{Kind: board.WatchScript, Run: cmd},
			Every:          board.Span(30 * time.Minute),
			First:          board.Span(5 * time.Second),
			Wake:           board.WakeRule{On: board.WakeFire},
			Why:            "Keep Fennec Analytics read-only credentials verified for direct owner CLI queries.",
		}
		message, err := store.ProposeWatcher(proj, board.ProposeCreate, watcher, watcher.Why, 0)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(map[string]any{
			"monitor":    watcher.Name,
			"message":    message.ID,
			"binary":     binPath,
			"connection": "connected",
			"events":     "not_applicable",
		})

	default:
		return fmt.Errorf("fennec-analytics: unknown subcommand %q (expected status, events, users, sql, check, configure, setup, or call)", sub)
	}
}

func runCall(ctx context.Context, configPath, action string, stdin io.Reader, stdout io.Writer) error {
	action = strings.ToLower(strings.TrimSpace(action))
	var params map[string]any
	if stdin != nil {
		raw, err := io.ReadAll(io.LimitReader(stdin, 64<<10))
		if err != nil {
			return err
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := json.Unmarshal(raw, &params); err != nil {
				return fmt.Errorf("fennec-analytics call: invalid JSON params: %w", err)
			}
		}
	}
	client, err := Load(configPath)
	if err != nil {
		return err
	}
	opts := QueryOptions{
		Env:      paramText(params, "env"),
		Days:     paramInt(params, "days"),
		From:     paramText(params, "from"),
		To:       paramText(params, "to"),
		Platform: paramText(params, "platform"),
		Client:   paramText(params, "client"),
		Channel:  paramText(params, "channel"),
		Event:    paramText(params, "event"),
		Limit:    paramInt(params, "limit"),
	}
	var result any
	switch action {
	case "status":
		result, err = client.Status(ctx)
	case "events", "list":
		result, err = client.Events(ctx, opts)
	case "users":
		result, err = client.Users(ctx, opts)
	case "sql", "read":
		q := paramText(params, "sql")
		if q == "" {
			q = paramText(params, "query")
		}
		result, err = client.SQLForEnv(ctx, opts.Env, q)
	default:
		return fmt.Errorf("fennec-analytics does not support action %q", action)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(result)
}

func paramText(params map[string]any, key string) string {
	v, _ := params[key].(string)
	return strings.TrimSpace(v)
}

func paramInt(params map[string]any, key string) int {
	switch v := params[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		var out int
		_, _ = fmt.Sscanf(v, "%d", &out)
		return out
	default:
		return 0
	}
}

func runCheck(ctx context.Context, home, configPath, project, watcher string, stdout io.Writer) error {
	update := func(state, note string) {
		if project != "" && watcher != "" {
			monitorutil.UpdateWatchersConnection(home, project, []string{watcher}, state, note)
		}
	}
	client, err := Load(configPath)
	if err != nil {
		if errors.Is(err, ErrNotConfigured) {
			update("disconnected", "Cloudflare Analytics Engine read-only token is not configured")
		} else {
			update("error", err.Error())
		}
		return err
	}
	status, err := client.Status(ctx)
	if err != nil {
		if errors.Is(err, ErrAuth) {
			update("reauth", "Cloudflare Analytics Engine read-only token expired or lacks Account Analytics:Read")
		} else {
			update("error", "Cloudflare Analytics Engine SQL API unreachable")
		}
		return err
	}
	update("connected", fmt.Sprintf("Read-only Analytics Engine SQL API verified (%s)", status.Dataset))
	return json.NewEncoder(stdout).Encode(status)
}
