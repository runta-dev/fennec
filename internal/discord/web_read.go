package discord

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fennec/internal/board"
)

type WebReadOptions struct {
	Home         string
	ChannelID    string
	Conversation string
	Limit        int
}

type WebConversation struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type WebMessage struct {
	ID                string   `json:"id"`
	Author            string   `json:"author"`
	AuthorID          string   `json:"author_id,omitempty"`
	Content           string   `json:"content"`
	Attachments       []string `json:"attachments,omitempty"`
	ImageDescriptions []string `json:"image_descriptions,omitempty"`
	Timestamp         string   `json:"timestamp"`
	Link              string   `json:"link"`
}

type WebReadResult struct {
	Connected     bool              `json:"connected"`
	Conversation  *WebConversation  `json:"conversation,omitempty"`
	Conversations []WebConversation `json:"conversations,omitempty"`
	Messages      []WebMessage      `json:"messages,omitempty"`
}

// WebRead lists personal DM conversations or reads one through the resident
// signed-in browser without advancing the Monitor's delivery checkpoint.
func WebRead(ctx context.Context, opts WebReadOptions) (WebReadResult, error) {
	opts.ChannelID = strings.TrimSpace(opts.ChannelID)
	opts.Conversation = strings.TrimSpace(opts.Conversation)
	if opts.ChannelID != "" && !isSnowflake(opts.ChannelID) {
		return WebReadResult{}, errors.New("discord web-read: invalid channel_id")
	}
	if opts.Limit <= 0 || opts.Limit > 100 {
		opts.Limit = 50
	}
	unlock, err := lockProfileContext(ctx, filepath.Join(opts.Home, ".fen", "discord", "shared-web-poll"))
	if err != nil {
		return WebReadResult{}, err
	}
	defer unlock()
	host, err := webHost(opts.Home)
	if err != nil {
		return WebReadResult{}, err
	}
	session, err := attachSharedBrowser(ctx, opts.Home, "https://"+host+"/channels/@me")
	if err != nil {
		return WebReadResult{}, err
	}
	defer session.Close()

	var state webPageState
	for range 25 {
		if !sleep(ctx, time.Second) {
			return WebReadResult{}, ctx.Err()
		}
		if err := session.evalJSON(ctx, jsInspectState, &state); err == nil {
			if state.LoggedOut || (state.HasApp && state.DMCount > 0 && state.SelfID != "") {
				break
			}
		}
	}
	if state.LoggedOut {
		return WebReadResult{}, errors.New("discord web-read: not logged in")
	}
	if !state.HasApp || state.SelfID == "" {
		return WebReadResult{}, errors.New("discord web-read: Discord is still loading; try again")
	}
	var listed []webDMChannel
	if err := session.evalJSON(ctx, jsListDMs, &listed); err != nil {
		return WebReadResult{}, fmt.Errorf("discord web-read: list conversations: %w", err)
	}
	for i := range listed {
		listed[i].Name = board.CleanDiscordName(listed[i].Name)
	}
	conversations := make([]WebConversation, 0, len(listed))
	for _, dm := range listed {
		conversations = append(conversations, WebConversation{ID: dm.ID, Name: dm.Name})
	}
	result := WebReadResult{Connected: true, Conversations: conversations}
	if opts.ChannelID == "" && opts.Conversation == "" {
		return result, nil
	}
	selected := WebConversation{ID: opts.ChannelID}
	for _, dm := range conversations {
		if dm.ID == opts.ChannelID || strings.EqualFold(dm.Name, strings.TrimSpace(opts.Conversation)) {
			selected = dm
			break
		}
	}
	if selected.ID == "" {
		var matches []WebConversation
		needle := strings.ToLower(opts.Conversation)
		for _, dm := range conversations {
			if needle != "" && strings.Contains(strings.ToLower(dm.Name), needle) {
				matches = append(matches, dm)
			}
		}
		if len(matches) != 1 {
			return WebReadResult{}, fmt.Errorf("discord web-read: conversation %q not found or not unique; use list and channel_id", opts.Conversation)
		}
		selected = matches[0]
	}
	if selected.Name == "" {
		for _, dm := range conversations {
			if dm.ID == selected.ID {
				selected.Name = dm.Name
			}
		}
	}
	result.Conversation = &selected
	result.Conversations = nil

	var clicked bool
	clickJS := fmt.Sprintf(`(() => { const a = document.querySelector('a[href="/channels/@me/%s"]'); if (!a) return false; a.click(); return true; })()`, selected.ID)
	if err := session.evalJSON(ctx, clickJS, &clicked); err != nil || !clicked {
		if err := session.navigate(ctx, "https://"+host+"/channels/@me/"+selected.ID); err != nil {
			return WebReadResult{}, err
		}
	}
	var messages []webDOMMessage
	for range 25 {
		if !sleep(ctx, time.Second) {
			return WebReadResult{}, ctx.Err()
		}
		var current struct {
			Path string `json:"path"`
		}
		if err := session.evalJSON(ctx, `({path: window.location.pathname || ""})`, &current); err == nil && current.Path != "/channels/@me/"+selected.ID {
			continue
		}
		messages = nil
		if err := session.evalJSON(ctx, strings.Replace(jsReadMessages, "items.length - 12", "items.length - 100", 1), &messages); err == nil && len(messages) > 0 {
			break
		}
	}
	if len(messages) == 0 {
		return WebReadResult{}, errors.New("discord web-read: conversation did not finish loading; try again")
	}
	if len(messages) > opts.Limit {
		messages = messages[len(messages)-opts.Limit:]
	}
	for _, message := range messages {
		if !isSnowflake(message.ID) {
			continue
		}
		author := message.Author
		if author == "" {
			author = selected.Name
		}
		value := WebMessage{
			ID: message.ID, Author: author, AuthorID: message.AuthorID, Content: message.Content,
			Attachments: message.Attachments, ImageDescriptions: message.ImageDescriptions, Link: webHomeURL + "/" + selected.ID + "/" + message.ID,
		}
		if snowflake, err := strconv.ParseUint(message.ID, 10, 64); err == nil {
			value.Timestamp = time.UnixMilli(int64(snowflake>>22) + 1420070400000).UTC().Format(time.RFC3339)
		}
		result.Messages = append(result.Messages, value)
	}
	return result, nil
}
