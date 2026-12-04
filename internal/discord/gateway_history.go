package discord

import (
	"context"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"fennec/internal/board"
)

// The bot's part of the external history (FEN-795): the thread service
// records the "messages" of each line (board.RecordExternal); this decides
// which messages those are.

const (
	// backfillMessages is how many earlier messages a conversation brings
	// the first time something fires in it.
	backfillMessages = 25
	maxActive        = 2000
)

func (c *Client) markActive(channelID string) (first bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active == nil || len(c.active) >= maxActive {
		c.active = map[string]bool{}
	}
	first = !c.active[channelID]
	c.active[channelID] = true
	return first
}

func (c *Client) isActive(channelID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active[channelID]
}

// backfill records the messages before m in its conversation, once per
// conversation and process: the context the owner agent reads with it.
func (c *Client) backfill(ctx context.Context, emit func(RoutineEvent), m gatewayMessage) {
	if !c.markActive(m.ChannelID) {
		return
	}
	var earlier []gatewayMessage
	path := "/channels/" + m.ChannelID + "/messages?limit=" + strconv.Itoa(backfillMessages) + "&before=" + m.ID
	if err := c.call(ctx, http.MethodGet, path, nil, &earlier); err != nil {
		log.Printf("discord: earlier messages of %s: %v", m.ChannelID, err)
		return
	}
	slices.Reverse(earlier) // newest first from the API
	var out []board.ExternalMessage
	for _, e := range earlier {
		if !isSnowflake(e.ID) {
			continue
		}
		if e.GuildID == "" {
			e.GuildID = m.GuildID
		}
		if h := c.historyOf(ctx, e); h.Text != "" || len(h.Files) > 0 {
			out = append(out, h)
		}
	}
	if len(out) > 0 {
		emit(RoutineEvent{Messages: out})
	}
}

// historyOf is a gateway or REST message as the external history keeps it.
func (c *Client) historyOf(ctx context.Context, m gatewayMessage) board.ExternalMessage {
	c.mu.Lock()
	botID := c.botID
	guildName := c.names[m.GuildID]
	c.mu.Unlock()
	author := m.Author.displayName()
	if m.Member != nil && m.Member.Nick != "" {
		author = m.Member.Nick
	}
	h := board.ExternalMessage{
		Source: "discord", Kind: "dm", ConversationID: m.ChannelID,
		ID: m.ID, Author: author, AuthorID: m.Author.ID, Text: strings.TrimSpace(m.Content),
		Link:     "https://discord.com/channels/@me/" + m.ChannelID + "/" + m.ID,
		Outgoing: botID != "" && m.Author.ID == botID,
		At:       SnowflakeTime(m.ID),
	}
	if h.Outgoing {
		h.Author = "Fennec (bot)"
	}
	if m.GuildID != "" {
		h.Kind = "channel"
		h.Link = "https://discord.com/channels/" + m.GuildID + "/" + m.ChannelID + "/" + m.ID
		info := c.lookup(ctx, m.ChannelID)
		where := info.Name
		if info.thread() && info.ParentID != "" {
			h.Kind = "thread"
			if parent := c.lookup(ctx, info.ParentID); parent.Name != "" {
				where = parent.Name + " > " + info.Name
			}
		}
		if guildName != "" && where != "" {
			where = guildName + " #" + where
		}
		h.Conversation = where
	} else {
		h.Conversation = "bot DM"
	}
	for _, a := range m.Attachments {
		h.Files = append(h.Files, a.Filename)
	}
	return h
}
