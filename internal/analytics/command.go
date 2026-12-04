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
	"fennec/internal/monitorutil"
)

const defaultAnalyticsIcon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"><line x1="18" y1="20" x2="18" y2="10"/><line x1="12" y1="20" x2="12" y2="4"/><line x1="6" y1="20" x2="6" y2="14"/></svg>`

// Command dispatches `fennec-terminal analytics <subcommand>`.
func Command(ctx context.Context, home string, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: fennec-terminal analytics <status|events|users|sql|check|configure|setup> [flags]")
	}
	sub := args[0]
	fs := flag.NewFlagSet("analytics "+sub, flag.ContinueOnError)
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

	case "setup":
		project := fs.String("project", strings.TrimSpace(os.Getenv("FENNEC_PROJECT")), "project ID to register the integration on")
		watcherName := fs.String("watcher", "fennec-analytics", "watcher name")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if strings.TrimSpace(*project) == "" {
			return errors.New("analytics setup: --project is required")
		}
		client, err := Load(*configPath)
		if err != nil {
			return err
		}
		status, err := client.Status(ctx)
		if err != nil {
			return err
		}
		binPath := filepath.Join(home, ".local", "fennec", "bin", "fennec-terminal")
		cmd := fmt.Sprintf("%q analytics check --project %q --watcher %q", binPath, strings.TrimSpace(*project), strings.TrimSpace(*watcherName))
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
		store := board.Store{Home: home, Role: "cloud"}
		file, err := store.Watchers(strings.TrimSpace(*project))
		if err != nil {
			return err
		}
		if file.Find(watcher.Name) != nil {
			return errors.New("analytics setup: monitor already exists")
		}
		message, err := store.ProposeWatcher(strings.TrimSpace(*project), board.ProposeCreate, watcher, watcher.Why, 0)
		if err != nil {
			return err
		}
		return json.NewEncoder(stdout).Encode(map[string]any{
			"monitor":    watcher.Name,
			"message":    message.ID,
			"connection": "connected",
			"events":     "not_applicable",
		})

	default:
		return fmt.Errorf("analytics: unknown subcommand %q (expected status, events, users, sql, check, configure, or setup)", sub)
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
