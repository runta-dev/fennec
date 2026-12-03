package notion

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	AuthModeAPIToken     = "api_token"
	AuthModeMCPOAuth     = "mcp_oauth"
	DefaultAPIBase       = "https://api.notion.com/v1"
	DefaultMCPURL        = "https://mcp.notion.com/mcp"
	DefaultOAuthIssuer   = "https://mcp.notion.com"
	DefaultNotionVersion = "2022-06-28"
	DefaultMaxPages      = 20
	DefaultMaxDatabases  = 10
)

// Config holds Notion authentication credentials and watch targets.
// Stored at ~/.fen/notion/config.json (0600) on the cloud computer,
// never inside routine scripts or logs.
type Config struct {
	AuthMode      string   `json:"auth_mode,omitempty"`
	APIToken      string   `json:"api_token,omitempty"`
	APIBase       string   `json:"api_base,omitempty"`
	NotionVersion string   `json:"notion_version,omitempty"`
	MCPURL        string   `json:"mcp_url,omitempty"`
	OAuthIssuer   string   `json:"oauth_issuer,omitempty"`
	ClientID      string   `json:"client_id,omitempty"`
	ClientSecret  string   `json:"client_secret,omitempty"`
	AccessToken   string   `json:"access_token,omitempty"`
	RefreshToken  string   `json:"refresh_token,omitempty"`
	ExpiresAt     string   `json:"expires_at,omitempty"`
	WorkspaceName string   `json:"workspace_name,omitempty"`
	UserID        string   `json:"user_id,omitempty"`
	UserName      string   `json:"user_name,omitempty"`
	Databases     []string `json:"databases,omitempty"`
	Pages         []string `json:"pages,omitempty"`
	AutoDiscover  *bool    `json:"auto_discover,omitempty"`
	MaxPages      int      `json:"max_pages,omitempty"`
	MaxDatabases  int      `json:"max_databases,omitempty"`
}

// DefaultConfigPath returns ~/.fen/notion/config.json.
func DefaultConfigPath(home string) string {
	return filepath.Join(home, ".fen", "notion", "config.json")
}

// DefaultStatePath returns ~/.fen/notion/state.json.
func DefaultStatePath(home string) string {
	return filepath.Join(home, ".fen", "notion", "state.json")
}

// EffectiveAuthMode returns the resolved auth mode.
func (c Config) EffectiveAuthMode() string {
	mode := strings.ToLower(strings.TrimSpace(c.AuthMode))
	if mode != "" {
		return mode
	}
	if strings.TrimSpace(c.APIToken) != "" {
		return AuthModeAPIToken
	}
	if strings.TrimSpace(c.AccessToken) != "" || strings.TrimSpace(c.RefreshToken) != "" {
		return AuthModeMCPOAuth
	}
	return ""
}

// AutoDiscoverEnabled reports whether workspace discovery via search is enabled.
func (c Config) AutoDiscoverEnabled() bool {
	if c.AutoDiscover != nil {
		return *c.AutoDiscover
	}
	return len(c.Databases) == 0 && len(c.Pages) == 0
}

// PageLimit returns the bounded number of pages to check per poll.
func (c Config) PageLimit() int {
	if c.MaxPages > 0 {
		return c.MaxPages
	}
	return DefaultMaxPages
}

// DatabaseLimit returns the bounded number of databases to check per poll.
func (c Config) DatabaseLimit() int {
	if c.MaxDatabases > 0 {
		return c.MaxDatabases
	}
	return DefaultMaxDatabases
}

// LoadConfig reads a Notion config file.
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("notion: parse %s: %w", path, err)
	}
	cfg.APIToken = strings.TrimSpace(cfg.APIToken)
	cfg.AccessToken = strings.TrimSpace(cfg.AccessToken)
	cfg.RefreshToken = strings.TrimSpace(cfg.RefreshToken)
	cfg.APIBase = strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
	cfg.MCPURL = strings.TrimRight(strings.TrimSpace(cfg.MCPURL), "/")
	cfg.OAuthIssuer = strings.TrimRight(strings.TrimSpace(cfg.OAuthIssuer), "/")
	cfg.NotionVersion = strings.TrimSpace(cfg.NotionVersion)
	return cfg, nil
}

// SaveConfig writes cfg atomically with mode 0600 inside a 0700 directory.
func SaveConfig(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

var (
	uuidHexPattern  = regexp.MustCompile(`[0-9a-fA-F]{32}`)
	uuidDashPattern = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
)

// NormalizeID extracts a dashed UUID from a Notion UUID, compact 32-hex ID, or URL.
func NormalizeID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.IndexByte(s, '?'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		s = s[:idx]
	}
	if m := uuidDashPattern.FindString(s); m != "" {
		return strings.ToLower(m)
	}
	// Take the last 32-hex sequence (Notion URLs end with the page/db ID).
	matches := uuidHexPattern.FindAllString(s, -1)
	if len(matches) > 0 {
		h := strings.ToLower(matches[len(matches)-1])
		return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
	}
	return strings.TrimSpace(raw)
}

// AuthError marks an authentication/authorization error that requires user re-login.
type AuthError struct {
	Reason string
	Err    error
}

func (e *AuthError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("notion auth error (%s): %v", e.Reason, e.Err)
	}
	return fmt.Sprintf("notion auth error: %s", e.Reason)
}

func (e *AuthError) Unwrap() error { return e.Err }

// IsAuthError reports whether err indicates expired or missing Notion credentials.
func IsAuthError(err error) bool {
	var ae *AuthError
	return errors.As(err, &ae)
}
