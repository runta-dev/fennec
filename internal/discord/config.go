package discord

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	defaultAPIBase = "https://discord.com/api/v10"
	defaultKeyword = "fennec"
	maxSeen        = 4096
)

// Config holds the Discord bot credentials and watch targets for the
// Routine listener and reply CLI. Stored at ~/.fen/discord/config.json (0600)
// on the cloud computer, never inside routine scripts or logs.
type Config struct {
	BotToken string   `json:"bot_token"`
	Forums   []string `json:"forums,omitempty"`
	Channels []string `json:"channels,omitempty"`
	Guilds   []string `json:"guilds,omitempty"`
	DM       *bool    `json:"dm,omitempty"`
	// KeywordGuilds are servers where every message the bot can see is
	// scanned for Keyword (FEN-723). Matches fire as kind "keyword": no
	// thread, no typing, the owner agent decides whether to reply.
	KeywordGuilds []string `json:"keyword_guilds,omitempty"`
	// Keyword is a case-insensitive regular expression; empty means "fennec".
	Keyword    string `json:"keyword,omitempty"`
	APIBase    string `json:"api_base,omitempty"`
	GatewayURL string `json:"gateway_url,omitempty"`
}

// DefaultConfigPath returns ~/.fen/discord/config.json.
func DefaultConfigPath(home string) string {
	return filepath.Join(home, ".fen", "discord", "config.json")
}

// LoadConfig reads and validates a Discord config file.
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("discord: parse %s: %w", path, err)
	}
	cfg.BotToken = strings.TrimSpace(cfg.BotToken)
	if cfg.BotToken == "" {
		return Config{}, errors.New("discord: bot_token is required")
	}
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

// Client connects to the Discord Gateway to emit Routine events and calls the
// Discord REST API to send replies and typing indicators.
type Client struct {
	cfg         Config
	http        *http.Client
	forums      map[string]bool
	channels    map[string]bool
	guilds      map[string]bool
	keywordIn   map[string]bool
	keyword     *regexp.Regexp
	dmEnabled   bool
	typingEvery time.Duration
	typingMax   time.Duration
	// AttachmentDir is where attachments are downloaded (FEN-711);
	// empty means AttachmentDir of the user's home.
	AttachmentDir string
	// fetchAttachments downloads a message's attachments; tests replace it.
	fetchAttachments func(ctx context.Context, dir, messageID string, refs []AttachmentRef) []EventAttachment

	mu       sync.Mutex
	botID    string
	known    map[string]channelInfo
	names    map[string]string // guild ID -> name, from GUILD_CREATE
	seen     map[string]bool   // message IDs already handled (FEN-723)
	seenRing []string
	typing   map[string]*typingLoop
	typingWG sync.WaitGroup
	// active are the conversations whose messages go to the external
	// history (FEN-795): something fired there or the bot posted.
	active map[string]bool
}

// New constructs a Client from cfg.
func New(cfg Config) (*Client, error) {
	token := strings.TrimSpace(cfg.BotToken)
	if token == "" {
		return nil, errors.New("discord: bot_token is required")
	}
	if !strings.HasPrefix(token, "Bot ") {
		token = "Bot " + token
	}
	cfg.BotToken = token
	if cfg.APIBase == "" {
		cfg.APIBase = defaultAPIBase
	}
	cfg.APIBase = strings.TrimRight(cfg.APIBase, "/")
	dm := true
	if cfg.DM != nil {
		dm = *cfg.DM
	}
	keyword, err := compileKeyword(cfg.Keyword)
	if err != nil {
		return nil, err
	}
	return &Client{
		cfg:         cfg,
		http:        &http.Client{Timeout: 30 * time.Second},
		forums:      idSet(cfg.Forums),
		channels:    idSet(cfg.Channels),
		guilds:      idSet(cfg.Guilds),
		keywordIn:   idSet(cfg.KeywordGuilds),
		keyword:     keyword,
		dmEnabled:   dm,
		typingEvery: typingEvery,
		typingMax:   typingMax,
		known:       map[string]channelInfo{},
		names:       map[string]string{},
		seen:        map[string]bool{},
		typing:      map[string]*typingLoop{},
	}, nil
}

// compileKeyword compiles the keyword pattern, always case-insensitive.
func compileKeyword(pattern string) (*regexp.Regexp, error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		pattern = defaultKeyword
	}
	re, err := regexp.Compile("(?i)" + pattern)
	if err != nil {
		return nil, fmt.Errorf("discord: keyword %q: %w", pattern, err)
	}
	return re, nil
}

// firstSight reports whether id has not been handled yet and records it.
// Discord can deliver a MESSAGE_CREATE twice (resume replay, reconnects);
// the routine also dedupes by key, but a second mention would start a
// second thread before that.
func (c *Client) firstSight(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen[id] {
		return false
	}
	c.seen[id] = true
	c.seenRing = append(c.seenRing, id)
	if len(c.seenRing) > maxSeen {
		delete(c.seen, c.seenRing[0])
		c.seenRing = c.seenRing[1:]
	}
	return true
}

func idSet(ids []string) map[string]bool {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			m[id] = true
		}
	}
	return m
}

// isSnowflake reports whether s looks like a Discord snowflake ID.
func isSnowflake(s string) bool {
	if len(s) < 17 || len(s) > 22 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
