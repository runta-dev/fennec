package discord

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Command handles `fennec-terminal discord <listen|reply|status|web-read|web-login|web-poll|web-send|web-import-profile>`.
func Command(ctx context.Context, home string, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: fennec-terminal discord <listen|reply|status|web-read|web-login|web-poll|web-send|web-import-profile> [flags]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "listen":
		return listenCommand(ctx, home, rest, stdout)
	case "reply":
		return replyCommand(ctx, home, rest, stdin, stdout)
	case "status":
		return statusCommand(ctx, home, rest, stdout)
	case "web-read":
		return webReadCommand(ctx, home, rest, stdout)
	case "web-login":
		return webLoginCommand(ctx, home, rest, stdout)
	case "web-poll":
		return webPollCommand(ctx, home, rest, stdout)
	case "web-send":
		return webSendCommand(ctx, home, rest, stdin, stdout)
	case "web-import-profile":
		return webImportProfileCommand(home, rest, stdout)
	default:
		return fmt.Errorf("discord: unknown subcommand %q (expected listen, reply, status, web-read, web-login, web-poll, web-send, or web-import-profile)", sub)
	}
}

func listenCommand(ctx context.Context, home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("discord listen", flag.ContinueOnError)
	configPath := fs.String("config", DefaultConfigPath(home), "path to discord config json")
	keywordGuilds := fs.String("keyword-guilds", "", "comma-separated server IDs whose every channel is scanned for --keyword (overrides keyword_guilds in the config)")
	keyword := fs.String("keyword", "", "case-insensitive regular expression for keyword servers (default \"fennec\")")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	if ids := splitList(*keywordGuilds); len(ids) > 0 {
		cfg.KeywordGuilds = ids
	}
	if strings.TrimSpace(*keyword) != "" {
		cfg.Keyword = *keyword
	}
	client, err := New(cfg)
	if err != nil {
		return err
	}
	client.AttachmentDir = AttachmentDir(home)
	return client.Listen(ctx, stdout)
}

func replyCommand(ctx context.Context, home string, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("discord reply", flag.ContinueOnError)
	configPath := fs.String("config", DefaultConfigPath(home), "path to discord config json")
	channelID := fs.String("channel", "", "Discord channel or DM channel ID")
	mention := fs.String("mention", "", "optional Discord user ID to mention (server channels)")
	replyTo := fs.String("reply-to", "", "optional Discord message ID to reply to")
	textFlag := fs.String("text", "", "reply text (reads stdin when empty)")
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
		return errors.New("discord reply: empty text (pass --text or pipe on stdin)")
	}
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	client, err := New(cfg)
	if err != nil {
		return err
	}
	if err := client.Reply(ctx, strings.TrimSpace(*channelID), strings.TrimSpace(*mention), strings.TrimSpace(*replyTo), text); err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(map[string]string{
		"status":     "sent",
		"channel_id": strings.TrimSpace(*channelID),
	})
}

func statusCommand(ctx context.Context, home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("discord status", flag.ContinueOnError)
	configPath := fs.String("config", DefaultConfigPath(home), "path to discord config json")
	keywordGuilds := fs.String("keyword-guilds", "", "comma-separated server IDs to check read access in (default: keyword_guilds from the config)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}
	if ids := splitList(*keywordGuilds); len(ids) > 0 {
		cfg.KeywordGuilds = ids
	}
	client, err := New(cfg)
	if err != nil {
		return err
	}
	var bot discordUser
	if err := client.call(ctx, http.MethodGet, "/users/@me", nil, &bot); err != nil {
		return err
	}
	var guilds []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	_ = client.call(ctx, http.MethodGet, "/users/@me/guilds", nil, &guilds)
	report := map[string]any{
		"bot_id":       bot.ID,
		"bot_username": bot.Username,
		"dm_enabled":   client.dmEnabled,
		"forums":       cfg.Forums,
		"channels":     cfg.Channels,
		"guilds":       guilds,
	}
	if intent, err := client.messageContentIntent(ctx); err != nil {
		report["message_content_intent"] = "unknown: " + err.Error()
	} else if intent {
		report["message_content_intent"] = "on"
	} else {
		report["message_content_intent"] = "off: the app owner turns on Message Content Intent in the Discord Developer Portal > Applications > Fennec > Bot > Privileged Gateway Intents"
	}
	if len(cfg.KeywordGuilds) > 0 {
		joined := map[string]string{}
		for _, g := range guilds {
			joined[g.ID] = g.Name
		}
		var access []GuildAccess
		for _, id := range splitList(strings.Join(cfg.KeywordGuilds, ",")) {
			access = append(access, client.guildAccess(ctx, bot.ID, id, joined))
		}
		report["keyword"] = client.keywordPattern()
		report["keyword_guilds"] = access
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

func webReadCommand(ctx context.Context, home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("discord web-read", flag.ContinueOnError)
	channelID := fs.String("channel", "", "Discord personal DM channel ID")
	conversation := fs.String("conversation", "", "Discord personal DM conversation name")
	limit := fs.Int("limit", 50, "maximum messages to read")
	if err := fs.Parse(args); err != nil {
		return err
	}
	result, err := WebRead(ctx, WebReadOptions{Home: home, ChannelID: *channelID, Conversation: *conversation, Limit: *limit})
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(result)
}

func webLoginCommand(ctx context.Context, home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("discord web-login", flag.ContinueOnError)
	profile := fs.String("profile", DefaultWebProfileDir(home), "persistent Chromium profile directory")
	qrOut := fs.String("qr-out", filepath.Join(home, ".fen", "discord", "login-qr.png"), "path to write login QR screenshot")
	wait := fs.Duration("wait", 3*time.Minute, "how long to wait for the user to finish login")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return WebLogin(ctx, WebLoginOptions{
		ProfileDir: *profile,
		QROut:      *qrOut,
		Wait:       *wait,
	}, stdout)
}

func webPollCommand(ctx context.Context, home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("discord web-poll", flag.ContinueOnError)
	profile := fs.String("profile", DefaultWebProfileDir(home), "persistent Chromium profile directory")
	sharedBrowser := fs.Bool("shared-browser", false, "connect to the resident FEN-647 shared cloud browser via CDP")
	state := fs.String("state", DefaultWebStatePath(home), "path to dm-seen state json")
	project := fs.String("project", strings.TrimSpace(os.Getenv("FENNEC_PROJECT")), "project ID for monitor connection updates")
	watcher := fs.String("watcher", strings.TrimSpace(os.Getenv("FENNEC_TRIGGER")), "monitor name for connection updates")
	syncWatchers := fs.String("sync-watchers", "", "comma-separated extra monitor names whose connection state should stay in sync")
	maxDMs := fs.Int("max-dms", maxDMsPerPoll, "maximum DM conversations to inspect per poll")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var extra []string
	if raw := strings.TrimSpace(*syncWatchers); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if p := strings.TrimSpace(part); p != "" {
				extra = append(extra, p)
			}
		}
	}
	return WebPoll(ctx, WebPollOptions{
		Home:          home,
		ProfileDir:    *profile,
		SharedBrowser: *sharedBrowser,
		StatePath:     *state,
		Project:       *project,
		Watcher:       *watcher,
		SyncWatchers:  extra,
		MaxDMs:        *maxDMs,
	}, stdout)
}

func webSendCommand(ctx context.Context, home string, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("discord web-send", flag.ContinueOnError)
	profile := fs.String("profile", DefaultWebProfileDir(home), "persistent Chromium profile directory (when --shared-browser=false)")
	sharedBrowser := fs.Bool("shared-browser", true, "connect to the resident FEN-647 shared cloud browser via CDP")
	channelID := fs.String("channel", "", "Discord DM or channel ID")
	guildID := fs.String("guild", "", "optional Discord server (guild) ID; omit for DMs")
	replyTo := fs.String("reply-to", "", "optional Discord message ID to reply to")
	textFlag := fs.String("text", "", "message text to send (reads stdin when empty)")
	requestID := fs.String("request-id", "", "stable send ID for retry deduplication; defaults to identical content for ten minutes")
	project := fs.String("project", strings.TrimSpace(os.Getenv("FENNEC_PROJECT")), "project ID for monitor connection updates")
	watcher := fs.String("watcher", strings.TrimSpace(os.Getenv("FENNEC_TRIGGER")), "monitor name for connection updates")
	syncWatchers := fs.String("sync-watchers", "", "comma-separated extra monitor names whose connection state should stay in sync")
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
	var extra []string
	if raw := strings.TrimSpace(*syncWatchers); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if p := strings.TrimSpace(part); p != "" {
				extra = append(extra, p)
			}
		}
	}
	_, err := WebSend(ctx, WebSendOptions{
		Home:          home,
		ProfileDir:    *profile,
		SharedBrowser: *sharedBrowser,
		ChannelID:     *channelID,
		GuildID:       *guildID,
		ReplyTo:       *replyTo,
		Text:          text,
		RequestID:     *requestID,
		Project:       *project,
		Watcher:       *watcher,
		SyncWatchers:  extra,
	}, stdout)
	return err
}

func webImportProfileCommand(home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("discord web-import-profile", flag.ContinueOnError)
	from := fs.String("from", "", "source Chromium profile directory to import")
	profile := fs.String("profile", DefaultWebProfileDir(home), "destination persistent Chromium profile directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := ImportWebProfile(*from, *profile); err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(map[string]string{
		"status":  "imported",
		"profile": *profile,
	})
}

func splitList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
