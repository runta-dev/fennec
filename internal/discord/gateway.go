package discord

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"

	"fennec/internal/board"
)

// Gateway opcodes and intents (API v10).
const (
	opDispatch       = 0
	opHeartbeat      = 1
	opIdentify       = 2
	opResume         = 6
	opReconnect      = 7
	opInvalidSession = 9
	opHello          = 10
	opHeartbeatAck   = 11

	intentGuilds         = 1 << 0  // THREAD_CREATE for forum posts
	intentGuildMessages  = 1 << 9  // server messages
	intentDirectMessages = 1 << 12 // DMs sent to the bot (non-privileged)
	intentMessageContent = 1 << 15 // privileged: enabled in Developer Portal

	messageTypeDefault        = 0
	messageTypeReply          = 19
	channelAnnouncementThread = 10
	channelPublicThread       = 11
	channelPrivateThread      = 12

	maxReconnectWait = 2 * time.Minute
	queueSize        = 1024
	threadArchive    = 10080 // 7 days in minutes
	maxThreadName    = 80
	maxKnownChannel  = 20000

	ackEmpty = "Hi! Mention me together with what's going on, and I'll take a look."
)

// ErrFatalGateway is returned by Listen when Discord refuses the bot for a
// reason reconnecting will not fix (bad token, disallowed intents).
var ErrFatalGateway = errors.New("discord: gateway refused the bot")

var fatalCloseCodes = map[int]string{
	4004: "authentication failed (check the bot token)",
	4010: "invalid shard",
	4011: "sharding required",
	4012: "invalid API version",
	4013: "invalid intents",
	4014: "disallowed intents (enable Message Content Intent in the Developer Portal)",
}

type channelInfo struct {
	ID       string `json:"id"`
	Type     int    `json:"type"`
	ParentID string `json:"parent_id"`
	Name     string `json:"name"`
}

func (c channelInfo) thread() bool {
	return c.Type == channelAnnouncementThread || c.Type == channelPublicThread || c.Type == channelPrivateThread
}

type discordUser struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	GlobalName string `json:"global_name"`
	Bot        bool   `json:"bot"`
}

func (u discordUser) displayName() string {
	if u.GlobalName != "" {
		return u.GlobalName
	}
	return u.Username
}

type gatewayMessage struct {
	ID        string      `json:"id"`
	ChannelID string      `json:"channel_id"`
	GuildID   string      `json:"guild_id"`
	Type      int         `json:"type"`
	Content   string      `json:"content"`
	WebhookID string      `json:"webhook_id"`
	Author    discordUser `json:"author"`
	Member    *struct {
		Nick string `json:"nick"`
	} `json:"member"`
	Attachments []struct {
		ID          string `json:"id"`
		Filename    string `json:"filename"`
		ContentType string `json:"content_type"`
		Size        int64  `json:"size"`
		URL         string `json:"url"`
	} `json:"attachments"`
	Embeds []messageEmbed `json:"embeds"`
}

type messageEmbed struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Author      *struct {
		Name string `json:"name"`
	} `json:"author"`
	Footer *struct {
		Text string `json:"text"`
	} `json:"footer"`
	Fields []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"fields"`
}

func (e messageEmbed) text() string {
	parts := []string{e.Title, e.Description, e.URL}
	if e.Author != nil {
		parts = append(parts, e.Author.Name)
	}
	if e.Footer != nil {
		parts = append(parts, e.Footer.Text)
	}
	for _, f := range e.Fields {
		parts = append(parts, f.Name, f.Value)
	}
	return strings.Join(parts, "\n")
}

type gatewaySession struct {
	id        string
	resumeURL string
	seq       atomic.Int64
}

func (s *gatewaySession) reset() {
	s.id, s.resumeURL = "", ""
	s.seq.Store(0)
}

type gatewayPayload struct {
	Op int             `json:"op"`
	D  json.RawMessage `json:"d,omitempty"`
	S  *int64          `json:"s,omitempty"`
	T  string          `json:"t,omitempty"`
}

// Listen connects to the Discord Gateway and writes one RoutineEvent JSON line
// to out for each matching server message or DM sent to the bot. It reconnects
// with resume on transient disconnects and exits on ctx cancellation or fatal
// Gateway close codes.
func (c *Client) Listen(ctx context.Context, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	queue := make(chan gatewayMessage, queueSize)
	var outMu sync.Mutex
	emit := func(ev RoutineEvent) {
		var v any = ev
		if ev.Fire == "" {
			// Messages for the external history only (FEN-795): no fire.
			if len(ev.Messages) == 0 {
				return
			}
			v = struct {
				Messages any `json:"messages"`
			}{ev.Messages}
		}
		raw, err := json.Marshal(v)
		if err != nil {
			log.Printf("discord: marshal event %s: %v", ev.Key, err)
			return
		}
		outMu.Lock()
		_, err = out.Write(append(raw, '\n'))
		outMu.Unlock()
		if err != nil {
			log.Printf("discord: write event %s: %v", ev.Key, err)
		}
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-queue:
				c.handle(ctx, emit, m)
			}
		}
	}()
	defer func() {
		cancel()
		wg.Wait()
		c.stopAllTyping()
	}()

	var s gatewaySession
	failures := 0
	for {
		ready, err := c.runOnce(ctx, queue, &s)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrFatalGateway) {
			return err
		}
		if ready {
			failures = 0
		}
		wait := min(time.Duration(1<<min(failures, 7))*time.Second, maxReconnectWait)
		wait += time.Duration(rand.Int64N(int64(time.Second)))
		log.Printf("discord: gateway disconnected (%v), reconnecting in %s", err, wait.Round(time.Second))
		failures++
		if !sleep(ctx, wait) {
			return ctx.Err()
		}
	}
}

func (c *Client) runOnce(ctx context.Context, queue chan<- gatewayMessage, s *gatewaySession) (ready bool, err error) {
	base := s.resumeURL
	if base == "" {
		if base, err = c.gatewayURL(ctx); err != nil {
			return false, err
		}
	}
	u, err := url.Parse(base)
	if err != nil {
		return false, err
	}
	q := u.Query()
	q.Set("v", "10")
	q.Set("encoding", "json")
	u.RawQuery = q.Encode()

	conn, _, err := websocket.DefaultDialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	conn.SetReadLimit(4 << 20)

	var writeMu sync.Mutex
	send := func(op int, d any) error {
		raw, err := json.Marshal(d)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteJSON(gatewayPayload{Op: op, D: raw})
	}

	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { <-connCtx.Done(); conn.Close() }()

	var hello gatewayPayload
	if err := conn.ReadJSON(&hello); err != nil {
		return false, err
	}
	if hello.Op != opHello {
		return false, fmt.Errorf("discord: expected hello, got op %d", hello.Op)
	}
	var h struct {
		HeartbeatInterval int64 `json:"heartbeat_interval"`
	}
	if err := json.Unmarshal(hello.D, &h); err != nil || h.HeartbeatInterval <= 0 {
		return false, errors.New("discord: bad hello")
	}

	token := strings.TrimPrefix(c.cfg.BotToken, "Bot ")
	intents := intentGuilds | intentGuildMessages | intentMessageContent
	if c.dmEnabled {
		intents |= intentDirectMessages
	}
	if s.id != "" {
		err = send(opResume, map[string]any{"token": token, "session_id": s.id, "seq": s.seq.Load()})
	} else {
		err = send(opIdentify, map[string]any{
			"token":   token,
			"intents": intents,
			"properties": map[string]string{
				"os": "linux", "browser": "fennec", "device": "fennec",
			},
		})
	}
	if err != nil {
		return false, err
	}

	var acked atomic.Bool
	acked.Store(true)
	beat := func() error {
		var seq any
		if n := s.seq.Load(); n > 0 {
			seq = n
		}
		return send(opHeartbeat, seq)
	}
	go func() {
		interval := time.Duration(h.HeartbeatInterval) * time.Millisecond
		if !sleep(connCtx, time.Duration(rand.Float64()*float64(interval))) {
			return
		}
		for {
			if !acked.Swap(false) {
				log.Printf("discord: heartbeat not acknowledged, reconnecting")
				cancel()
				return
			}
			if beat() != nil {
				cancel()
				return
			}
			if !sleep(connCtx, interval) {
				return
			}
		}
	}()

	for {
		var p gatewayPayload
		if err := conn.ReadJSON(&p); err != nil {
			var ce *websocket.CloseError
			if errors.As(err, &ce) {
				if why, ok := fatalCloseCodes[ce.Code]; ok {
					return ready, fmt.Errorf("%w: %s", ErrFatalGateway, why)
				}
				if ce.Code == 4007 || ce.Code == 4009 {
					s.reset()
				}
			}
			return ready, err
		}
		if p.S != nil {
			s.seq.Store(*p.S)
		}
		switch p.Op {
		case opHeartbeat:
			if err := beat(); err != nil {
				return ready, err
			}
		case opHeartbeatAck:
			acked.Store(true)
		case opReconnect:
			return ready, errors.New("discord asked to reconnect")
		case opInvalidSession:
			var resumable bool
			_ = json.Unmarshal(p.D, &resumable)
			if !resumable {
				s.reset()
			}
			return ready, errors.New("invalid session")
		case opDispatch:
			switch p.T {
			case "READY":
				var r struct {
					SessionID        string      `json:"session_id"`
					ResumeGatewayURL string      `json:"resume_gateway_url"`
					User             discordUser `json:"user"`
				}
				_ = json.Unmarshal(p.D, &r)
				s.id, s.resumeURL = r.SessionID, r.ResumeGatewayURL
				c.mu.Lock()
				c.botID = r.User.ID
				c.mu.Unlock()
				ready = true
				log.Printf("discord: gateway ready as %s (forums=%d channels=%d dm=%v keyword_guilds=%d keyword=%q)", r.User.Username, len(c.forums), len(c.channels), c.dmEnabled, len(c.keywordIn), c.keywordPattern())
			case "RESUMED":
				ready = true
			case "GUILD_CREATE":
				var g struct {
					ID          string        `json:"id"`
					Name        string        `json:"name"`
					Unavailable bool          `json:"unavailable"`
					Channels    []channelInfo `json:"channels"`
					Threads     []channelInfo `json:"threads"`
				}
				if json.Unmarshal(p.D, &g) != nil || g.ID == "" || g.Unavailable {
					break
				}
				c.mu.Lock()
				c.names[g.ID] = g.Name
				c.mu.Unlock()
				for _, ch := range append(g.Channels, g.Threads...) {
					if ch.ID != "" {
						c.remember(ch)
					}
				}
				if c.keywordIn[g.ID] {
					log.Printf("discord: server %s (%s) available, scanning %d channel(s) and %d active thread(s) for %q", g.Name, g.ID, len(g.Channels), len(g.Threads), c.keywordPattern())
				}
			case "THREAD_CREATE", "CHANNEL_CREATE":
				var info channelInfo
				if json.Unmarshal(p.D, &info) == nil && info.ID != "" {
					c.remember(info)
				}
			case "MESSAGE_CREATE":
				var m gatewayMessage
				if json.Unmarshal(p.D, &m) == nil {
					select {
					case queue <- m:
					default:
						log.Printf("discord: queue full, dropped message %s", m.ID)
					}
				}
			}
		}
	}
}

func (c *Client) handle(ctx context.Context, emit func(RoutineEvent), m gatewayMessage) {
	c.mu.Lock()
	botID := c.botID
	c.mu.Unlock()

	if botID != "" && m.Author.ID == botID {
		c.stopTyping(m.ChannelID)
		// FEN-795: what the bot sent goes to the external history.
		if isSnowflake(m.ID) && c.firstSight(m.ID) {
			c.markActive(m.ChannelID)
			emit(RoutineEvent{Messages: []board.ExternalMessage{c.historyOf(ctx, m)}})
		}
		return
	}
	if m.Author.Bot || m.WebhookID != "" || m.Author.ID == botID ||
		(m.Type != messageTypeDefault && m.Type != messageTypeReply) ||
		!isSnowflake(m.ID) || !isSnowflake(m.ChannelID) || !isSnowflake(m.Author.ID) {
		return
	}
	if !c.firstSight(m.ID) {
		return
	}
	// FEN-795: a message that fires brings the conversation's recent
	// history with it the first time; one that doesn't, in a conversation
	// that fired before or where the bot posted, is still kept.
	fired := false
	outer := emit
	emit = func(ev RoutineEvent) {
		fired = true
		c.backfill(ctx, outer, m)
		outer(ev)
	}
	defer func() {
		if !fired && c.isActive(m.ChannelID) {
			outer(RoutineEvent{Messages: []board.ExternalMessage{c.historyOf(ctx, m)}})
		}
	}()

	attachments := make([]AttachmentRef, 0, len(m.Attachments))
	for _, at := range m.Attachments {
		if at.URL != "" || at.Filename != "" {
			attachments = append(attachments, AttachmentRef{ID: at.ID, Filename: at.Filename, ContentType: at.ContentType, Size: at.Size, URL: at.URL})
		}
	}
	authorName := m.Author.displayName()
	if m.Member != nil && m.Member.Nick != "" {
		authorName = m.Member.Nick
	}

	// 1. Direct message to the bot (guild_id is empty).
	if m.GuildID == "" {
		if !c.dmEnabled {
			return
		}
		text := strings.TrimSpace(m.Content)
		if text == "" && len(attachments) == 0 {
			return
		}
		c.startTyping(ctx, m.ChannelID)
		emit(buildEvent(MessageData{
			Source:       "discord",
			Kind:         "dm",
			MessageID:    m.ID,
			ChannelID:    m.ChannelID,
			AuthorID:     m.Author.ID,
			AuthorName:   authorName,
			AuthorHandle: m.Author.Username,
			Link:         "https://discord.com/channels/@me/" + m.ChannelID + "/" + m.ID,
			Attachments:  c.download(ctx, m.ID, attachments),
		}, text))
		return
	}

	// 2. Server messages. guilds limits the forum and mention entries;
	// keyword servers are scanned regardless (FEN-723).
	inGuild := len(c.guilds) == 0 || c.guilds[m.GuildID]
	scan := c.keywordIn[m.GuildID]
	if !inGuild && !scan {
		return
	}
	mentioned := botID != "" && (strings.Contains(m.Content, "<@"+botID+">") || strings.Contains(m.Content, "<@!"+botID+">"))
	text := m.Content
	if botID != "" {
		text = strings.NewReplacer("<@"+botID+">", "", "<@!"+botID+">", "").Replace(text)
	}
	text = strings.TrimSpace(text)

	if !mentioned && len(c.forums) == 0 && !scan {
		return
	}
	info := c.lookup(ctx, m.ChannelID)
	link := "https://discord.com/channels/" + m.GuildID + "/" + m.ChannelID + "/" + m.ID

	// 2a. Watched forum thread (new post or reply in a watched forum).
	if inGuild && info.thread() && c.forums[info.ParentID] {
		kind := "forum_reply"
		if m.ID == m.ChannelID {
			kind = "forum_post"
			if text == "" && len(attachments) == 0 {
				text = info.Name
			}
		}
		if text == "" && len(attachments) == 0 {
			return
		}
		c.startTyping(ctx, m.ChannelID)
		emit(buildEvent(MessageData{
			Source:       "discord",
			Kind:         kind,
			MessageID:    m.ID,
			ChannelID:    m.ChannelID,
			GuildID:      m.GuildID,
			ChannelName:  info.Name,
			AuthorID:     m.Author.ID,
			AuthorName:   authorName,
			AuthorHandle: m.Author.Username,
			Link:         link,
			Attachments:  c.download(ctx, m.ID, attachments),
		}, text))
		return
	}

	// 2b. @mention in a server channel or thread.
	allowed := len(c.channels) == 0 || c.channels[m.ChannelID] || (info.thread() && c.channels[info.ParentID])
	if !inGuild || !mentioned || !allowed {
		// 2c. Anything else in a keyword server that mentions Fennec.
		if scan {
			c.keywordHit(ctx, emit, m, info, link, text, authorName, mentioned, attachments)
		}
		return
	}
	if text == "" && len(attachments) == 0 {
		_ = c.Reply(ctx, m.ChannelID, m.Author.ID, m.ID, ackEmpty)
		return
	}
	targetChannel := m.ChannelID
	replyTo := ""
	if !info.thread() {
		if threadID, err := c.startThread(ctx, m, threadName(text, authorName)); err == nil {
			targetChannel = threadID
		} else {
			log.Printf("discord: starting thread on %s: %v", m.ID, err)
			replyTo = m.ID
		}
	}
	c.startTyping(ctx, targetChannel)
	emit(buildEvent(MessageData{
		Source:       "discord",
		Kind:         "mention",
		MessageID:    m.ID,
		ChannelID:    targetChannel,
		GuildID:      m.GuildID,
		ChannelName:  info.Name,
		AuthorID:     m.Author.ID,
		AuthorName:   authorName,
		AuthorHandle: m.Author.Username,
		Link:         link,
		ReplyTo:      replyTo,
		Attachments:  c.download(ctx, m.ID, attachments),
	}, text))
}

// keywordHit fires for a message in a keyword server whose text,
// attachment names or embeds match the keyword, or that mentions the bot
// outside the mention channels. Nobody asked the bot directly, so it starts
// no thread and shows no typing: the owner agent decides.
func (c *Client) keywordHit(ctx context.Context, emit func(RoutineEvent), m gatewayMessage, info channelInfo, link, text, authorName string, mentioned bool, attachments []AttachmentRef) {
	match := c.keywordMatch(m, mentioned)
	if match == "" {
		return
	}
	where := info.Name
	if info.thread() && info.ParentID != "" {
		if parent := c.lookup(ctx, info.ParentID); parent.Name != "" {
			where = parent.Name + " > " + info.Name
		}
	}
	c.mu.Lock()
	guildName := c.names[m.GuildID]
	c.mu.Unlock()
	emit(buildEvent(MessageData{
		Source:       "discord",
		Kind:         "keyword",
		Match:        match,
		MessageID:    m.ID,
		ChannelID:    m.ChannelID,
		GuildID:      m.GuildID,
		GuildName:    guildName,
		ChannelName:  where,
		AuthorID:     m.Author.ID,
		AuthorName:   authorName,
		AuthorHandle: m.Author.Username,
		Link:         link,
		ReplyTo:      m.ID,
		Attachments:  c.download(ctx, m.ID, attachments),
	}, text))
}

// keywordMatch says where m matches the keyword: "text", "attachment",
// "embed", "bot mention", or "" for no match.
func (c *Client) keywordMatch(m gatewayMessage, mentioned bool) string {
	switch {
	case c.keyword.MatchString(m.Content):
		return "text"
	case mentioned:
		return "bot mention"
	}
	for _, a := range m.Attachments {
		if c.keyword.MatchString(a.Filename) {
			return "attachment"
		}
	}
	for _, e := range m.Embeds {
		if c.keyword.MatchString(e.text()) {
			return "embed"
		}
	}
	return ""
}

func (c *Client) keywordPattern() string {
	return strings.TrimPrefix(c.keyword.String(), "(?i)")
}

// download fetches a message's attachments before their signed links
// expire (FEN-711).
func (c *Client) download(ctx context.Context, messageID string, refs []AttachmentRef) []EventAttachment {
	if len(refs) == 0 {
		return nil
	}
	dir := c.AttachmentDir
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = AttachmentDir(home)
	}
	fetch := c.fetchAttachments
	if fetch == nil {
		fetch = DownloadAttachments
	}
	return fetch(ctx, dir, messageID, refs)
}

func threadName(text, author string) string {
	name := ""
	for _, line := range strings.Split(text, "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			name = line
			break
		}
	}
	if name == "" {
		name = "Message from " + author
	}
	if utf8.RuneCountInString(name) > maxThreadName {
		name = string([]rune(name)[:maxThreadName-1]) + "…"
	}
	return name
}

func (c *Client) startThread(ctx context.Context, m gatewayMessage, name string) (string, error) {
	var out channelInfo
	err := c.call(ctx, http.MethodPost, "/channels/"+m.ChannelID+"/messages/"+m.ID+"/threads",
		map[string]any{"name": name, "auto_archive_duration": threadArchive}, &out)
	if err != nil {
		return "", err
	}
	if out.ID == "" {
		out.ID = m.ID
	}
	out.Type, out.ParentID, out.Name = channelPublicThread, m.ChannelID, name
	c.remember(out)
	return out.ID, nil
}

func (c *Client) lookup(ctx context.Context, id string) channelInfo {
	c.mu.Lock()
	info, ok := c.known[id]
	c.mu.Unlock()
	if ok {
		return info
	}
	if err := c.call(ctx, http.MethodGet, "/channels/"+id, nil, &info); err != nil {
		log.Printf("discord: looking up channel %s: %v", id, err)
		return channelInfo{ID: id}
	}
	c.remember(info)
	return info
}

func (c *Client) remember(info channelInfo) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.known) >= maxKnownChannel {
		c.known = map[string]channelInfo{}
	}
	c.known[info.ID] = info
}

func (c *Client) gatewayURL(ctx context.Context) (string, error) {
	if c.cfg.GatewayURL != "" {
		return c.cfg.GatewayURL, nil
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := c.call(ctx, http.MethodGet, "/gateway/bot", nil, &out); err != nil {
		if errors.Is(err, ErrPermanent) {
			return "", fmt.Errorf("%w: %v", ErrFatalGateway, err)
		}
		return "", err
	}
	if out.URL == "" {
		return "", errors.New("discord: /gateway/bot returned no url")
	}
	return out.URL, nil
}
