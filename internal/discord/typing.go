package discord

import (
	"context"
	"log"
	"net/http"
	"time"
)

const (
	typingEvery = 8 * time.Second
	typingMax   = 3 * time.Minute
)

func (c *Client) typeOnce(ctx context.Context, channelID string) {
	if err := c.call(ctx, http.MethodPost, "/channels/"+channelID+"/typing", nil, nil); err != nil {
		log.Printf("discord: typing in %s: %v", channelID, err)
	}
}

type typingLoop struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// startTyping shows the typing indicator in channelID until stopTyping is
// called (when the bot posts a reply there) or typingMax elapses.
func (c *Client) startTyping(ctx context.Context, channelID string) {
	tctx, cancel := context.WithTimeout(ctx, c.typingMax)
	loop := &typingLoop{cancel: cancel, done: make(chan struct{})}
	c.mu.Lock()
	if old := c.typing[channelID]; old != nil {
		old.cancel()
	}
	c.typing[channelID] = loop
	c.typingWG.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.typingWG.Done()
		defer close(loop.done)
		defer c.endTyping(channelID, loop)
		for tctx.Err() == nil {
			c.typeOnce(tctx, channelID)
			if !sleep(tctx, c.typingEvery) {
				return
			}
		}
	}()
}

func (c *Client) stopTyping(channelID string) {
	c.mu.Lock()
	loop := c.typing[channelID]
	c.mu.Unlock()
	if loop != nil {
		loop.cancel()
		<-loop.done
	}
}

func (c *Client) stopAllTyping() {
	c.mu.Lock()
	for _, loop := range c.typing {
		loop.cancel()
	}
	c.mu.Unlock()
	c.typingWG.Wait()
}

func (c *Client) endTyping(channelID string, loop *typingLoop) {
	loop.cancel()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.typing[channelID] == loop {
		delete(c.typing, channelID)
	}
}
