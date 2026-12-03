package discord

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
)

// Discord permission bits and application flags used by the access check.
const (
	permAdministrator      = 1 << 3
	permViewChannel        = 1 << 10
	permReadMessageHistory = 1 << 16

	appFlagMessageContent        = 1 << 18
	appFlagMessageContentLimited = 1 << 19

	channelCategory = 4
)

// textChannelTypes are the channel types whose messages the listener can
// receive: text, voice/stage chat, announcement, forum and media.
var textChannelTypes = map[int]bool{0: true, 2: true, 5: true, 13: true, 15: true, 16: true}

// GuildAccess reports what the bot can read in one keyword server (FEN-723).
type GuildAccess struct {
	ID         string   `json:"id"`
	Name       string   `json:"name,omitempty"`
	Joined     bool     `json:"joined"`
	Channels   int      `json:"text_channels,omitempty"`
	Readable   int      `json:"readable_channels,omitempty"`
	Unreadable []string `json:"unreadable_channels,omitempty"`
	NoHistory  []string `json:"no_read_history_channels,omitempty"`
	Error      string   `json:"error,omitempty"`
	Fix        string   `json:"fix,omitempty"`
}

type guildChannel struct {
	ID         string `json:"id"`
	Type       int    `json:"type"`
	Name       string `json:"name"`
	ParentID   string `json:"parent_id"`
	Overwrites []struct {
		ID    string `json:"id"`
		Type  int    `json:"type"` // 0 role, 1 member
		Allow string `json:"allow"`
		Deny  string `json:"deny"`
	} `json:"permission_overwrites"`
}

// messageContentIntent reports whether the application has the Message
// Content intent switched on in the Developer Portal.
func (c *Client) messageContentIntent(ctx context.Context) (bool, error) {
	var app struct {
		Flags int64 `json:"flags"`
	}
	if err := c.call(ctx, http.MethodGet, "/applications/@me", nil, &app); err != nil {
		return false, err
	}
	return app.Flags&(appFlagMessageContent|appFlagMessageContentLimited) != 0, nil
}

// guildAccess checks the bot's View Channel and Read Message History
// permissions in every text channel of guildID.
func (c *Client) guildAccess(ctx context.Context, botID, guildID string, joined map[string]string) GuildAccess {
	a := GuildAccess{ID: guildID, Name: joined[guildID]}
	if _, ok := joined[guildID]; !ok {
		a.Fix = "Invite the bot to this server: a server admin opens the bot's OAuth2 invite link (Developer Portal > OAuth2 > URL Generator, scope bot, permissions View Channels and Read Message History) and picks this server."
		return a
	}
	a.Joined = true
	var roles []struct {
		ID          string `json:"id"`
		Permissions string `json:"permissions"`
	}
	var member struct {
		Roles []string `json:"roles"`
	}
	var channels []guildChannel
	for _, step := range []struct {
		path string
		out  any
	}{
		{"/guilds/" + guildID + "/roles", &roles},
		{"/guilds/" + guildID + "/members/" + botID, &member},
		{"/guilds/" + guildID + "/channels", &channels},
	} {
		if err := c.call(ctx, http.MethodGet, step.path, nil, step.out); err != nil {
			a.Error = err.Error()
			return a
		}
	}
	rolePerms := map[string]int64{}
	for _, r := range roles {
		rolePerms[r.ID] = parsePerm(r.Permissions)
	}
	base := rolePerms[guildID] // @everyone has the guild's ID
	mine := map[string]bool{guildID: true}
	for _, id := range member.Roles {
		base |= rolePerms[id]
		mine[id] = true
	}
	for _, ch := range channels {
		if ch.Type == channelCategory || !textChannelTypes[ch.Type] {
			continue
		}
		a.Channels++
		p := channelPerms(base, guildID, botID, mine, ch)
		switch {
		case p&permViewChannel == 0:
			a.Unreadable = append(a.Unreadable, "#"+ch.Name)
		case p&permReadMessageHistory == 0:
			a.Readable++
			a.NoHistory = append(a.NoHistory, "#"+ch.Name)
		default:
			a.Readable++
		}
	}
	sort.Strings(a.Unreadable)
	sort.Strings(a.NoHistory)
	if len(a.Unreadable) > 0 {
		a.Fix = fmt.Sprintf("The bot can't see %d channel(s). If they should be watched, a server admin grants the Fennec role (or the bot) View Channel on them in Server Settings > Channels > Permissions; private channels are skipped on purpose otherwise.", len(a.Unreadable))
	}
	return a
}

// channelPerms applies Discord's overwrite order: @everyone, then roles,
// then the member.
func channelPerms(base int64, guildID, botID string, mine map[string]bool, ch guildChannel) int64 {
	if base&permAdministrator != 0 {
		return -1
	}
	p := base
	var roleAllow, roleDeny int64
	for _, o := range ch.Overwrites {
		if o.Type == 0 && o.ID == guildID {
			p = p&^parsePerm(o.Deny) | parsePerm(o.Allow)
		}
	}
	for _, o := range ch.Overwrites {
		if o.Type == 0 && o.ID != guildID && mine[o.ID] {
			roleAllow |= parsePerm(o.Allow)
			roleDeny |= parsePerm(o.Deny)
		}
	}
	p = p&^roleDeny | roleAllow
	for _, o := range ch.Overwrites {
		if o.Type == 1 && o.ID == botID {
			p = p&^parsePerm(o.Deny) | parsePerm(o.Allow)
		}
	}
	return p
}

func parsePerm(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}
