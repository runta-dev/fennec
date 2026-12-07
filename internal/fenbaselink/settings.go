// Package fenbaselink is the one client connection layer the fen CLI, the
// daemon (and through it Fennec Desktop and the menu bar) use to reach a
// Fenbase server: connection-string resolution and storage, a long-lived
// connection that reconnects by itself, and session following that resumes
// from the last applied durable event sequence. The wire protocol, SCRAM
// handshake and URI grammar stay in package fenbase; this package only
// composes fenbase.ParseURI, fenbase.Dial and Client.Call.
package fenbaselink

import (
	"encoding/json"
	"errors"
	"fennec/fenbase"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// EnvURI and EnvConfig are the environment variables the CLI reads. The URI
// carries the password, so prefer the environment or the settings file to
// putting it in argv.
const (
	EnvURI    = "FENBASE_URI"
	EnvConfig = "FENBASE_CONFIG"
)

// Where a resolved connection string came from.
const (
	SourceFlag     = "flag"
	SourceEnv      = "env"
	SourceSettings = "settings"
)

// ErrNotConfigured means no flag, environment variable or settings file
// supplies a connection string.
var ErrNotConfigured = errors.New("no Fenbase connection string: pass --uri, set FENBASE_URI, or run fen fenbase connect")

// Settings is the persisted connection. The file is private (0600) because
// URI holds the password; nothing here is ever returned over RPC unredacted.
type Settings struct {
	URI              string `json:"uri"`
	InsecureLoopback bool   `json:"insecure_loopback,omitempty"`
	// Origin records how the server was created: "manual" or "runta".
	Origin string `json:"origin,omitempty"`
	Source string `json:"-"`
}

// Target parses the connection string with Fenbase's own grammar
// (fennec://user:pass@host[:port]/workspace, default port 7443).
func (settings Settings) Target() (fenbase.ConnectionURI, error) {
	return fenbase.ParseURI(strings.TrimSpace(settings.URI), settings.InsecureLoopback)
}

// ConfigPath is the settings file shared by the CLI and the daemon:
// FENBASE_CONFIG when set to an absolute path, otherwise
// ~/.config/fennec/fenbase.json.
func ConfigPath(home string) string {
	if custom := os.Getenv(EnvConfig); custom != "" && filepath.IsAbs(custom) {
		return custom
	}
	return filepath.Join(home, ".config", "fennec", "fenbase.json")
}

// Load reads the settings file. A missing file is an empty Settings.
func Load(home string) (Settings, error) {
	data, err := os.ReadFile(ConfigPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	var settings Settings
	if err := json.Unmarshal(data, &settings); err != nil {
		return Settings{}, errors.New("invalid Fenbase settings file")
	}
	settings.Source = SourceSettings
	return settings, nil
}

// Save validates and atomically writes the settings file with mode 0600.
func Save(home string, settings Settings) error {
	settings.URI = strings.TrimSpace(settings.URI)
	if _, err := settings.Target(); err != nil {
		return err
	}
	path := ConfigPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".fenbase-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if err := temporary.Chmod(0600); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(append(data, '\n')); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}

// Clear removes the settings file.
func Clear(home string) error {
	err := os.Remove(ConfigPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Resolve picks the connection string in precedence order: the explicit flag,
// FENBASE_URI, then the settings file.
func Resolve(home, flagURI string, insecureLoopback bool) (Settings, error) {
	if value := strings.TrimSpace(flagURI); value != "" {
		return Settings{URI: value, InsecureLoopback: insecureLoopback, Source: SourceFlag}, nil
	}
	if value := strings.TrimSpace(os.Getenv(EnvURI)); value != "" {
		return Settings{URI: value, InsecureLoopback: insecureLoopback, Source: SourceEnv}, nil
	}
	settings, err := Load(home)
	if err != nil {
		return Settings{}, err
	}
	if settings.URI == "" {
		return Settings{}, ErrNotConfigured
	}
	settings.InsecureLoopback = settings.InsecureLoopback || insecureLoopback
	return settings, nil
}

// WithPassword fills in a password read separately (for example from stdin)
// when the connection string has none.
func WithPassword(raw, password string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.User == nil {
		return "", errors.New("invalid fennec connection URI")
	}
	if _, set := parsed.User.Password(); set || password == "" {
		return parsed.String(), nil
	}
	parsed.User = url.UserPassword(parsed.User.Username(), password)
	return parsed.String(), nil
}

// Redact returns the connection string without its password, safe for
// status output, logs and RPC replies: fennec://user@host[:port]/workspace.
func Redact(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "fennec" || parsed.Host == "" {
		return ""
	}
	user := ""
	if parsed.User != nil {
		user = url.User(parsed.User.Username()).String() + "@"
	}
	return "fennec://" + user + parsed.Host + "/" + strings.TrimPrefix(parsed.Path, "/")
}
