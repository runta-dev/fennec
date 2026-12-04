// Package analytics provides a read-only Cloudflare Workers Analytics Engine
// client, CLI and credential keep-alive check for Fennec Analytics.
package analytics

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	DefaultAPIBase            = "https://api.cloudflare.com/client/v4"
	DefaultDataset            = "fennec_telemetry"
	DefaultIntegrationDataset = "fennec_telemetry_integration"
	DefaultTestDataset        = "fennec_telemetry_test"
	AuthModeAPIToken          = "api_token"
	AuthModeWrangler          = "wrangler_oauth"
	wranglerOAuthURL          = "https://dash.cloudflare.com/oauth2/token"
	wranglerClientID          = "54d11594-84e4-41aa-b438-e81b8fa78ee7"
)

var (
	ErrNotConfigured = errors.New("analytics: not configured; save a read-only Cloudflare Analytics Engine token in ~/.fen/analytics/config.json")
	ErrAuth          = errors.New("analytics: Cloudflare API token is invalid or lacks Account Analytics:Read permission")
)

// Config holds the read-only Cloudflare Analytics Engine configuration.
// Stored at ~/.fen/analytics/config.json (0600) on the cloud computer,
// never inside repository files, logs, or knowledge notes.
type Config struct {
	AuthMode           string `json:"auth_mode,omitempty"`
	AccountID          string `json:"account_id"`
	APIToken           string `json:"api_token,omitempty"`
	WranglerConfig     string `json:"wrangler_config,omitempty"`
	Dataset            string `json:"dataset,omitempty"`
	IntegrationDataset string `json:"integration_dataset,omitempty"`
	TestDataset        string `json:"test_dataset,omitempty"`
	APIBase            string `json:"api_base,omitempty"`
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
	if strings.TrimSpace(c.WranglerConfig) != "" {
		return AuthModeWrangler
	}
	return ""
}

// DefaultConfigPath returns ~/.fen/analytics/config.json.
func DefaultConfigPath(home string) string {
	return filepath.Join(home, ".fen", "analytics", "config.json")
}

// DefaultWranglerConfigPath returns ~/.config/.wrangler/config/default.toml.
func DefaultWranglerConfigPath(home string) string {
	return filepath.Join(home, ".config", ".wrangler", "config", "default.toml")
}

// LoadConfig reads and normalizes an Analytics Engine config file.
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return Config{}, ErrNotConfigured
	}
	if err != nil {
		return Config{}, errors.New("analytics: cannot read private credential file")
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, errors.New("analytics: invalid private credential file")
	}
	cfg.AuthMode = strings.ToLower(strings.TrimSpace(cfg.AuthMode))
	cfg.AccountID = strings.TrimSpace(cfg.AccountID)
	cfg.APIToken = strings.TrimSpace(cfg.APIToken)
	cfg.WranglerConfig = strings.TrimSpace(cfg.WranglerConfig)
	cfg.Dataset = strings.TrimSpace(cfg.Dataset)
	cfg.IntegrationDataset = strings.TrimSpace(cfg.IntegrationDataset)
	cfg.TestDataset = strings.TrimSpace(cfg.TestDataset)
	cfg.APIBase = strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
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
	mode := cfg.EffectiveAuthMode()
	if cfg.AccountID == "" || mode == "" {
		return Config{}, ErrNotConfigured
	}
	if mode == AuthModeAPIToken && cfg.APIToken == "" {
		return Config{}, ErrNotConfigured
	}
	if mode == AuthModeWrangler && cfg.WranglerConfig == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cfg.WranglerConfig = DefaultWranglerConfigPath(home)
		}
	}
	return cfg, nil
}

// SaveConfig writes cfg atomically with mode 0600 inside a 0700 directory.
func SaveConfig(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("analytics: create config dir: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return fmt.Errorf("analytics: write config: %w", err)
	}
	if err := os.Chmod(tmp, 0600); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("analytics: chmod config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("analytics: save config: %w", err)
	}
	return nil
}
