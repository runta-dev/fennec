package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxResponseBytes = 8 << 20
	defaultLimit     = 50
	maxLimit         = 1000
	allEnvNote       = "Aggregated across prod (fennec_telemetry) and integration (fennec_telemetry_integration); distinct counts are summed per environment."
)

var (
	datasetNamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	eventNamePattern   = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	formatClauseRegexp = regexp.MustCompile(`(?i)\bFORMAT\s+[A-Za-z0-9_]+\s*$`)
	validPlatforms     = map[string]bool{"darwin": true, "linux": true, "ios": true}
	validClients       = map[string]bool{"menubar": true, "desktop": true, "ios": true, "cli": true, "cloud": true}
	validChannels      = map[string]bool{"stable": true, "nightly": true, "dev": true}
)

// Client queries Cloudflare Workers Analytics Engine via its read-only SQL API.
type Client struct {
	cfg  Config
	http *http.Client
	now  func() time.Time
}

// NewClient constructs a Client from a validated Config.
func NewClient(cfg Config) (*Client, error) {
	mode := cfg.EffectiveAuthMode()
	if strings.TrimSpace(cfg.AccountID) == "" || mode == "" {
		return nil, ErrNotConfigured
	}
	if mode == AuthModeAPIToken && strings.TrimSpace(cfg.APIToken) == "" {
		return nil, ErrNotConfigured
	}
	if mode == AuthModeWrangler && strings.TrimSpace(cfg.WranglerConfig) == "" {
		return nil, ErrNotConfigured
	}
	if cfg.Dataset == "" {
		cfg.Dataset = DefaultDataset
	}
	if cfg.IntegrationDataset == "" {
		cfg.IntegrationDataset = DefaultIntegrationDataset
	}
	if cfg.TestDataset == "" {
		cfg.TestDataset = DefaultTestDataset
	}
	if cfg.APIBase == "" {
		cfg.APIBase = DefaultAPIBase
	}
	if !datasetNamePattern.MatchString(cfg.Dataset) || !datasetNamePattern.MatchString(cfg.IntegrationDataset) || !datasetNamePattern.MatchString(cfg.TestDataset) {
		return nil, errors.New("analytics: invalid dataset name")
	}
	return &Client{
		cfg: cfg,
		http: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		now: time.Now,
	}, nil
}

// Load reads Config from path and constructs a Client.
func Load(path string) (*Client, error) {
	cfg, err := LoadConfig(path)
	if err != nil {
		return nil, err
	}
	return NewClient(cfg)
}

// QueryOptions filters event and user queries.
type QueryOptions struct {
	Env      string
	Days     int
	From     string
	To       string
	Platform string
	Client   string
	Channel  string
	Event    string
	Limit    int
}

// StatusResult summarizes Analytics Engine API connectivity.
type StatusResult struct {
	Connected          bool   `json:"connected"`
	AccountID          string `json:"account_id"`
	Dataset            string `json:"dataset"`
	IntegrationDataset string `json:"integration_dataset"`
	TestDataset        string `json:"test_dataset"`
	CheckedAt          string `json:"checked_at"`
}

// SQLResult mirrors the Cloudflare Analytics Engine JSON response.
type SQLResult struct {
	Meta                   []SQLColumn      `json:"meta"`
	Data                   []map[string]any `json:"data"`
	Rows                   int              `json:"rows"`
	RowsBeforeLimitAtLeast int              `json:"rows_before_limit_at_least,omitempty"`
}

type SQLColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// EventBreakdown is one grouped count row from Events.
type EventBreakdown struct {
	Env     string `json:"env,omitempty"`
	Event   string `json:"event"`
	Client  string `json:"client"`
	OS      string `json:"os"`
	Channel string `json:"channel"`
	Rows    int64  `json:"rows"`
	Events  int64  `json:"events"`
}

// EventsResult summarizes weighted event counts matching QueryOptions.
type EventsResult struct {
	Env         string           `json:"env"`
	Dataset     string           `json:"dataset"`
	Note        string           `json:"note,omitempty"`
	QueriedAt   string           `json:"queried_at"`
	TotalRows   int64            `json:"total_rows"`
	TotalEvents int64            `json:"total_events"`
	FirstEvent  string           `json:"first_event,omitempty"`
	LastEvent   string           `json:"last_event,omitempty"`
	Breakdown   []EventBreakdown `json:"breakdown"`
}

// UserBreakdown is one grouped active-install/user row from Users.
type UserBreakdown struct {
	Env              string `json:"env,omitempty"`
	Client           string `json:"client"`
	OS               string `json:"os"`
	Channel          string `json:"channel"`
	DistinctInstalls int64  `json:"distinct_installs"`
	DistinctUsers    int64  `json:"distinct_users"`
	Events           int64  `json:"events"`
}

// UsersResult summarizes distinct installs and signed-in accounts matching QueryOptions.
type UsersResult struct {
	Env              string          `json:"env"`
	Dataset          string          `json:"dataset"`
	Note             string          `json:"note,omitempty"`
	QueriedAt        string          `json:"queried_at"`
	DistinctInstalls int64           `json:"distinct_installs"`
	DistinctUsers    int64           `json:"distinct_users"`
	TotalEvents      int64           `json:"total_events"`
	FirstEvent       string          `json:"first_event,omitempty"`
	LastEvent        string          `json:"last_event,omitempty"`
	Breakdown        []UserBreakdown `json:"breakdown"`
}

func (c *Client) endpoint() string {
	return fmt.Sprintf("%s/accounts/%s/analytics_engine/sql", c.cfg.APIBase, c.cfg.AccountID)
}

// ValidateReadOnlySQL ensures query is a single read-only SELECT or WITH statement.
func ValidateReadOnlySQL(query string) (string, error) {
	cleaned := strings.TrimSpace(query)
	cleaned = strings.TrimRight(cleaned, "; \t\r\n")
	if cleaned == "" {
		return "", errors.New("analytics: sql query is required")
	}
	if strings.Contains(cleaned, ";") {
		return "", errors.New("analytics: multiple SQL statements are not allowed")
	}
	upper := strings.ToUpper(cleaned)
	if !strings.HasPrefix(upper, "SELECT ") && !strings.HasPrefix(upper, "SELECT\n") && !strings.HasPrefix(upper, "SELECT\t") &&
		!strings.HasPrefix(upper, "WITH ") && !strings.HasPrefix(upper, "WITH\n") && !strings.HasPrefix(upper, "WITH\t") {
		return "", errors.New("analytics: only read-only SELECT or WITH queries are allowed")
	}
	if !formatClauseRegexp.MatchString(cleaned) {
		cleaned += " FORMAT JSON"
	}
	return cleaned, nil
}

func (c *Client) bearerToken(ctx context.Context) (string, error) {
	if c.cfg.EffectiveAuthMode() != AuthModeWrangler {
		return c.cfg.APIToken, nil
	}
	data, err := os.ReadFile(c.cfg.WranglerConfig)
	if err != nil {
		return "", ErrAuth
	}
	var oauthToken, refreshToken, expRaw string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if key, val, ok := parseTOMLString(line); ok {
			switch key {
			case "oauth_token":
				oauthToken = val
			case "refresh_token":
				refreshToken = val
			case "expiration_time":
				expRaw = val
			}
		}
	}
	if oauthToken == "" && refreshToken == "" {
		return "", ErrAuth
	}
	if exp, err := time.Parse(time.RFC3339, expRaw); err == nil && c.now().Before(exp.Add(-2*time.Minute)) && oauthToken != "" {
		return oauthToken, nil
	}
	if refreshToken == "" {
		if oauthToken != "" {
			return oauthToken, nil
		}
		return "", ErrAuth
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {wranglerClientID},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, wranglerOAuthURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", ErrAuth
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", errors.New("analytics: failed refreshing Cloudflare OAuth token")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", ErrAuth
	}
	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok); err != nil || tok.AccessToken == "" {
		return "", ErrAuth
	}
	newRefresh := tok.RefreshToken
	if newRefresh == "" {
		newRefresh = refreshToken
	}
	expTime := c.now().UTC().Add(time.Duration(tok.ExpiresIn) * time.Second).Format(time.RFC3339Nano)
	updated := updateWranglerTOML(string(data), tok.AccessToken, newRefresh, expTime)
	_ = os.WriteFile(c.cfg.WranglerConfig, []byte(updated), 0600)
	return tok.AccessToken, nil
}

func parseTOMLString(line string) (string, string, bool) {
	idx := strings.Index(line, "=")
	if idx <= 0 {
		return "", "", false
	}
	key := strings.TrimSpace(line[:idx])
	val := strings.TrimSpace(line[idx+1:])
	if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
		return key, val[1 : len(val)-1], true
	}
	return "", "", false
}

func updateWranglerTOML(raw, accessToken, refreshToken, expTime string) string {
	lines := strings.Split(raw, "\n")
	var out []string
	var seenTok, seenRef, seenExp bool
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if key, _, ok := parseTOMLString(trimmed); ok {
			switch key {
			case "oauth_token":
				out = append(out, fmt.Sprintf(`oauth_token = %q`, accessToken))
				seenTok = true
				continue
			case "refresh_token":
				out = append(out, fmt.Sprintf(`refresh_token = %q`, refreshToken))
				seenRef = true
				continue
			case "expiration_time":
				out = append(out, fmt.Sprintf(`expiration_time = %q`, expTime))
				seenExp = true
				continue
			}
		}
		out = append(out, line)
	}
	if !seenTok {
		out = append(out, fmt.Sprintf(`oauth_token = %q`, accessToken))
	}
	if !seenRef && refreshToken != "" {
		out = append(out, fmt.Sprintf(`refresh_token = %q`, refreshToken))
	}
	if !seenExp {
		out = append(out, fmt.Sprintf(`expiration_time = %q`, expTime))
	}
	return strings.Join(out, "\n")
}

// SQL executes a read-only SQL query against Cloudflare Workers Analytics Engine.
func (c *Client) SQL(ctx context.Context, query string) (SQLResult, error) {
	prepared, err := ValidateReadOnlySQL(query)
	if err != nil {
		return SQLResult{}, err
	}
	token, err := c.bearerToken(ctx)
	if err != nil {
		return SQLResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(), strings.NewReader(prepared))
	if err != nil {
		return SQLResult{}, errors.New("analytics: invalid API endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")

	resp, err := c.http.Do(req)
	if err != nil {
		return SQLResult{}, errors.New("analytics: API request failed; retry next check")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return SQLResult{}, errors.New("analytics: failed reading API response")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return SQLResult{}, ErrAuth
	}
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		if msg == "" {
			return SQLResult{}, fmt.Errorf("analytics: API returned HTTP %d", resp.StatusCode)
		}
		return SQLResult{}, fmt.Errorf("analytics: API returned HTTP %d: %s", resp.StatusCode, msg)
	}
	var out SQLResult
	if err := json.Unmarshal(body, &out); err != nil {
		return SQLResult{}, errors.New("analytics: invalid JSON response from SQL API")
	}
	return out, nil
}

// Status verifies the read-only token against the Analytics Engine SQL API.
func (c *Client) Status(ctx context.Context) (StatusResult, error) {
	query := fmt.Sprintf("SELECT COUNT() AS rows FROM %s WHERE timestamp >= NOW() - INTERVAL '1' MINUTE", c.cfg.Dataset)
	if _, err := c.SQL(ctx, query); err != nil {
		return StatusResult{}, err
	}
	return StatusResult{
		Connected:          true,
		AccountID:          c.cfg.AccountID,
		Dataset:            c.cfg.Dataset,
		IntegrationDataset: c.cfg.IntegrationDataset,
		TestDataset:        c.cfg.TestDataset,
		CheckedAt:          c.now().UTC().Format(time.RFC3339),
	}, nil
}

// DatasetForEnv returns the configured dataset name for env (prod, integration, or test).
func (c *Client) DatasetForEnv(env string) (string, error) {
	_, dataset, _, err := c.resolveEnv(env)
	if err != nil {
		return "", err
	}
	if strings.Contains(dataset, ",") {
		return "", errors.New("analytics: env=all spans multiple datasets; specify prod, integration, or test")
	}
	return dataset, nil
}

// SQLForEnv executes a read-only SQL query, optionally substituting {{dataset}}
// with the dataset selected by env (prod, integration, or test).
func (c *Client) SQLForEnv(ctx context.Context, env, query string) (SQLResult, error) {
	if strings.TrimSpace(env) != "" {
		dataset, err := c.DatasetForEnv(env)
		if err != nil {
			return SQLResult{}, err
		}
		query = strings.ReplaceAll(query, "{{dataset}}", dataset)
	}
	return c.SQL(ctx, query)
}

func (c *Client) resolveEnv(env string) (resolvedEnv, dataset, note string, err error) {
	switch strings.ToLower(strings.TrimSpace(env)) {
	case "", "prod", "production":
		return "prod", c.cfg.Dataset, "", nil
	case "integration", "int":
		return "integration", c.cfg.IntegrationDataset, "", nil
	case "test":
		return "test", c.cfg.TestDataset, "", nil
	case "all":
		return "all", c.cfg.Dataset + "," + c.cfg.IntegrationDataset, allEnvNote, nil
	default:
		return "", "", "", fmt.Errorf("analytics: unsupported env %q (use prod, integration, test, or all)", env)
	}
}

func isMissingDatasetError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "does not exist") || strings.Contains(msg, "unknown table") || strings.Contains(msg, "not found")
}

func buildWhereClauses(opts QueryOptions) ([]string, error) {
	var clauses []string
	if opts.Days < 0 || opts.Days > 365 {
		return nil, errors.New("analytics: days must be between 0 and 365")
	}
	if opts.Days > 0 {
		clauses = append(clauses, fmt.Sprintf("timestamp >= NOW() - INTERVAL '%d' DAY", opts.Days))
	}
	if from := strings.TrimSpace(opts.From); from != "" {
		ts, err := parseFilterTime(from, false)
		if err != nil {
			return nil, fmt.Errorf("analytics: invalid from date %q (use YYYY-MM-DD or RFC3339)", from)
		}
		clauses = append(clauses, fmt.Sprintf("timestamp >= toDateTime('%s')", ts))
	}
	if to := strings.TrimSpace(opts.To); to != "" {
		ts, err := parseFilterTime(to, true)
		if err != nil {
			return nil, fmt.Errorf("analytics: invalid to date %q (use YYYY-MM-DD or RFC3339)", to)
		}
		clauses = append(clauses, fmt.Sprintf("timestamp <= toDateTime('%s')", ts))
	}
	if platform := strings.ToLower(strings.TrimSpace(opts.Platform)); platform != "" {
		if !validPlatforms[platform] {
			return nil, fmt.Errorf("analytics: unsupported platform %q (use darwin, linux, or ios)", platform)
		}
		clauses = append(clauses, fmt.Sprintf("blob5 = '%s'", platform))
	}
	if client := strings.ToLower(strings.TrimSpace(opts.Client)); client != "" {
		if !validClients[client] {
			return nil, fmt.Errorf("analytics: unsupported client %q (use menubar, desktop, ios, cli, or cloud)", client)
		}
		clauses = append(clauses, fmt.Sprintf("blob2 = '%s'", client))
	}
	if channel := strings.ToLower(strings.TrimSpace(opts.Channel)); channel != "" {
		if !validChannels[channel] {
			return nil, fmt.Errorf("analytics: unsupported channel %q (use stable, nightly, or dev)", channel)
		}
		clauses = append(clauses, fmt.Sprintf("blob4 = '%s'", channel))
	}
	if event := strings.TrimSpace(opts.Event); event != "" {
		if !eventNamePattern.MatchString(event) {
			return nil, fmt.Errorf("analytics: invalid event name %q", event)
		}
		clauses = append(clauses, fmt.Sprintf("blob1 = '%s'", event))
	}
	return clauses, nil
}

func parseFilterTime(raw string, endOfDay bool) (string, error) {
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		if endOfDay {
			t = t.Add(23*time.Hour + 59*time.Minute + 59*time.Second)
		}
		return t.UTC().Format("2006-01-02 15:04:05"), nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC().Format("2006-01-02 15:04:05"), nil
	}
	return "", errors.New("invalid timestamp")
}

func whereSQL(clauses []string) string {
	if len(clauses) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(clauses, " AND ")
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return defaultLimit
	}
	if limit > maxLimit {
		return maxLimit
	}
	return limit
}

// Events returns total and grouped weighted event counts.
func (c *Client) Events(ctx context.Context, opts QueryOptions) (EventsResult, error) {
	env, dataset, note, err := c.resolveEnv(opts.Env)
	if err != nil {
		return EventsResult{}, err
	}
	if env == "all" {
		return c.eventsAll(ctx, opts, dataset, note)
	}
	clauses, err := buildWhereClauses(opts)
	if err != nil {
		return EventsResult{}, err
	}
	where := whereSQL(clauses)
	limit := clampLimit(opts.Limit)

	out := EventsResult{
		Env:       env,
		Dataset:   dataset,
		Note:      note,
		QueriedAt: c.now().UTC().Format(time.RFC3339),
		Breakdown: []EventBreakdown{},
	}
	totalQuery := fmt.Sprintf(
		"SELECT COUNT() AS rows, SUM(_sample_interval) AS events, MIN(timestamp) AS first_ts, MAX(timestamp) AS last_ts FROM %s%s",
		dataset, where,
	)
	totalRes, err := c.SQL(ctx, totalQuery)
	if err != nil {
		if env == "integration" && isMissingDatasetError(err) {
			return out, nil
		}
		return EventsResult{}, err
	}
	if len(totalRes.Data) > 0 {
		row := totalRes.Data[0]
		out.TotalRows = asInt64(row["rows"])
		out.TotalEvents = asInt64(row["events"])
		if out.TotalRows > 0 || out.TotalEvents > 0 {
			out.FirstEvent = asString(row["first_ts"])
			out.LastEvent = asString(row["last_ts"])
		}
	}

	breakdownQuery := fmt.Sprintf(
		"SELECT blob1 AS event, blob2 AS client, blob5 AS os, blob4 AS channel, COUNT() AS rows, SUM(_sample_interval) AS events FROM %s%s GROUP BY event, client, os, channel ORDER BY events DESC LIMIT %d",
		dataset, where, limit,
	)
	breakdownRes, err := c.SQL(ctx, breakdownQuery)
	if err != nil {
		return EventsResult{}, err
	}
	out.Breakdown = make([]EventBreakdown, 0, len(breakdownRes.Data))
	for _, row := range breakdownRes.Data {
		out.Breakdown = append(out.Breakdown, EventBreakdown{
			Event:   asString(row["event"]),
			Client:  asString(row["client"]),
			OS:      asString(row["os"]),
			Channel: asString(row["channel"]),
			Rows:    asInt64(row["rows"]),
			Events:  asInt64(row["events"]),
		})
	}
	return out, nil
}

func (c *Client) eventsAll(ctx context.Context, opts QueryOptions, dataset, note string) (EventsResult, error) {
	prodOpts := opts
	prodOpts.Env = "prod"
	prodRes, err := c.Events(ctx, prodOpts)
	if err != nil {
		return EventsResult{}, err
	}
	intOpts := opts
	intOpts.Env = "integration"
	intRes, err := c.Events(ctx, intOpts)
	if err != nil {
		return EventsResult{}, err
	}
	out := EventsResult{
		Env:         "all",
		Dataset:     dataset,
		Note:        note,
		QueriedAt:   c.now().UTC().Format(time.RFC3339),
		TotalRows:   prodRes.TotalRows + intRes.TotalRows,
		TotalEvents: prodRes.TotalEvents + intRes.TotalEvents,
		FirstEvent:  minTimestamp(prodRes.FirstEvent, intRes.FirstEvent),
		LastEvent:   maxTimestamp(prodRes.LastEvent, intRes.LastEvent),
		Breakdown:   make([]EventBreakdown, 0, len(prodRes.Breakdown)+len(intRes.Breakdown)),
	}
	for _, row := range prodRes.Breakdown {
		row.Env = "prod"
		out.Breakdown = append(out.Breakdown, row)
	}
	for _, row := range intRes.Breakdown {
		row.Env = "integration"
		out.Breakdown = append(out.Breakdown, row)
	}
	return out, nil
}

// Users returns distinct install counts and distinct signed-in account counts.
func (c *Client) Users(ctx context.Context, opts QueryOptions) (UsersResult, error) {
	env, dataset, note, err := c.resolveEnv(opts.Env)
	if err != nil {
		return UsersResult{}, err
	}
	if env == "all" {
		return c.usersAll(ctx, opts, dataset, note)
	}
	clauses, err := buildWhereClauses(opts)
	if err != nil {
		return UsersResult{}, err
	}
	where := whereSQL(clauses)
	limit := clampLimit(opts.Limit)

	out := UsersResult{
		Env:       env,
		Dataset:   dataset,
		Note:      note,
		QueriedAt: c.now().UTC().Format(time.RFC3339),
		Breakdown: []UserBreakdown{},
	}
	totalQuery := fmt.Sprintf(
		"SELECT SUM(_sample_interval) AS events, COUNT(DISTINCT blob7) AS distinct_installs, MIN(timestamp) AS first_ts, MAX(timestamp) AS last_ts FROM %s%s",
		dataset, where,
	)
	totalRes, err := c.SQL(ctx, totalQuery)
	if err != nil {
		if env == "integration" && isMissingDatasetError(err) {
			return out, nil
		}
		return UsersResult{}, err
	}

	signedInClauses := append(append([]string(nil), clauses...), "blob16 != ''")
	usersQuery := fmt.Sprintf(
		"SELECT COUNT(DISTINCT blob16) AS distinct_users FROM %s%s",
		dataset, whereSQL(signedInClauses),
	)
	usersRes, err := c.SQL(ctx, usersQuery)
	if err != nil {
		return UsersResult{}, err
	}

	if len(totalRes.Data) > 0 {
		row := totalRes.Data[0]
		out.TotalEvents = asInt64(row["events"])
		out.DistinctInstalls = asInt64(row["distinct_installs"])
		if out.TotalEvents > 0 {
			out.FirstEvent = asString(row["first_ts"])
			out.LastEvent = asString(row["last_ts"])
		}
	}
	if len(usersRes.Data) > 0 {
		out.DistinctUsers = asInt64(usersRes.Data[0]["distinct_users"])
	}

	breakdownQuery := fmt.Sprintf(
		"SELECT blob2 AS client, blob5 AS os, blob4 AS channel, COUNT(DISTINCT blob7) AS distinct_installs, SUM(_sample_interval) AS events FROM %s%s GROUP BY client, os, channel ORDER BY events DESC LIMIT %d",
		dataset, where, limit,
	)
	breakdownRes, err := c.SQL(ctx, breakdownQuery)
	if err != nil {
		return UsersResult{}, err
	}

	signedInBreakdownQuery := fmt.Sprintf(
		"SELECT blob2 AS client, blob5 AS os, blob4 AS channel, COUNT(DISTINCT blob16) AS distinct_users FROM %s%s GROUP BY client, os, channel",
		dataset, whereSQL(signedInClauses),
	)
	signedInBreakdownRes, err := c.SQL(ctx, signedInBreakdownQuery)
	if err != nil {
		return UsersResult{}, err
	}
	usersByKey := make(map[string]int64, len(signedInBreakdownRes.Data))
	for _, row := range signedInBreakdownRes.Data {
		key := asString(row["client"]) + "\x00" + asString(row["os"]) + "\x00" + asString(row["channel"])
		usersByKey[key] = asInt64(row["distinct_users"])
	}

	out.Breakdown = make([]UserBreakdown, 0, len(breakdownRes.Data))
	for _, row := range breakdownRes.Data {
		client := asString(row["client"])
		osName := asString(row["os"])
		channel := asString(row["channel"])
		key := client + "\x00" + osName + "\x00" + channel
		out.Breakdown = append(out.Breakdown, UserBreakdown{
			Client:           client,
			OS:               osName,
			Channel:          channel,
			DistinctInstalls: asInt64(row["distinct_installs"]),
			DistinctUsers:    usersByKey[key],
			Events:           asInt64(row["events"]),
		})
	}
	return out, nil
}

func (c *Client) usersAll(ctx context.Context, opts QueryOptions, dataset, note string) (UsersResult, error) {
	prodOpts := opts
	prodOpts.Env = "prod"
	prodRes, err := c.Users(ctx, prodOpts)
	if err != nil {
		return UsersResult{}, err
	}
	intOpts := opts
	intOpts.Env = "integration"
	intRes, err := c.Users(ctx, intOpts)
	if err != nil {
		return UsersResult{}, err
	}
	out := UsersResult{
		Env:              "all",
		Dataset:          dataset,
		Note:             note,
		QueriedAt:        c.now().UTC().Format(time.RFC3339),
		DistinctInstalls: prodRes.DistinctInstalls + intRes.DistinctInstalls,
		DistinctUsers:    prodRes.DistinctUsers + intRes.DistinctUsers,
		TotalEvents:      prodRes.TotalEvents + intRes.TotalEvents,
		FirstEvent:       minTimestamp(prodRes.FirstEvent, intRes.FirstEvent),
		LastEvent:        maxTimestamp(prodRes.LastEvent, intRes.LastEvent),
		Breakdown:        make([]UserBreakdown, 0, len(prodRes.Breakdown)+len(intRes.Breakdown)),
	}
	for _, row := range prodRes.Breakdown {
		row.Env = "prod"
		out.Breakdown = append(out.Breakdown, row)
	}
	for _, row := range intRes.Breakdown {
		row.Env = "integration"
		out.Breakdown = append(out.Breakdown, row)
	}
	return out, nil
}

func minTimestamp(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	if a < b {
		return a
	}
	return b
}

func maxTimestamp(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	if a > b {
		return a
	}
	return b
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func asInt64(v any) int64 {
	switch val := v.(type) {
	case float64:
		return int64(val)
	case int64:
		return val
	case int:
		return int64(val)
	case json.Number:
		n, _ := val.Int64()
		return n
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64); err == nil {
			return n
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(val), 64); err == nil {
			return int64(f)
		}
	}
	return 0
}
