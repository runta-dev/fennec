package board

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// The main channel (FEN-291) is the person's asynchronous line to Fennec,
// not an agent session. Each message the person posts wakes a fresh owner
// agent on the cloud computer; messages posted while it works interrupt it
// and are handed to it, and it answers in the channel. The channel lives on
// the cloud computer only (like knowledge): it is not replicated, and the
// Mac's daemon forwards /v1/main to the cloud board.

// MainMessage is one line of the main channel.
type MainMessage struct {
	ID     int    `json:"id"`
	Author string `json:"author"`
	// Agent marks a message the owner agent wrote; the others are the
	// person's.
	Agent bool   `json:"agent,omitempty"`
	Body  string `json:"body"`
	// Attachments are the images the person pasted with the message
	// (FEN-294). Their files are on the cloud computer before the message
	// is: the Mac's daemon uploads them first.
	Attachments []Attachment `json:"attachments,omitempty"`
	At          time.Time    `json:"at"`
}

// MainChannel is the channel as clients read it.
type MainChannel struct {
	Messages []MainMessage `json:"messages"`
	// Working: an owner agent is handling the channel right now.
	Working bool `json:"working"`
	// Handled is the last person's message an owner agent was given.
	Handled int `json:"handled"`
	// Next numbers the next message.
	Next int `json:"next"`
}

// MainKeep is how many messages the channel keeps.
const MainKeep = 500

// MainMaxBody caps one message.
const MainMaxBody = 16000

func (s Store) mainPath() string { return filepath.Join(s.root(), "main", "channel.json") }

// mainLock serializes channel writers: the board API, the runner and the
// owner agent's tool. It is separate from the board lock, so a busy board
// never delays the channel.
func (s Store) mainLock() (func(), error) {
	dir := filepath.Dir(s.mainPath())
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return func() { syscall.Flock(int(file.Fd()), syscall.LOCK_UN); file.Close() }, nil
}

// Main reads the main channel; an empty one before the first message.
func (s Store) Main() (MainChannel, error) {
	var c MainChannel
	err := readJSON(s.mainPath(), &c)
	if errors.Is(err, ErrNotFound) {
		err = nil
	}
	if c.Messages == nil {
		c.Messages = []MainMessage{}
	}
	if c.Next < 1 {
		c.Next = 1
	}
	return c, err
}

func (s Store) changeMain(change func(*MainChannel) error) (MainChannel, error) {
	unlock, err := s.mainLock()
	if err != nil {
		return MainChannel{}, err
	}
	defer unlock()
	c, err := s.Main()
	if err != nil {
		return c, err
	}
	if err = change(&c); err != nil {
		return c, err
	}
	if len(c.Messages) > MainKeep {
		c.Messages = append([]MainMessage(nil), c.Messages[len(c.Messages)-MainKeep:]...)
	}
	if err = writeJSON(s.mainPath(), c); err != nil {
		return c, err
	}
	notifyChanged()
	return c, nil
}

// PostMain adds a message to the main channel: the person's (agent false),
// which wakes an owner agent, or the owner agent's answer.
func (s Store) PostMain(author, body string, agent bool) (MainMessage, error) {
	return s.PostMainWith(author, body, agent, nil)
}

// PostMainWith is PostMain with images (FEN-294). Each must already be on
// this computer; a message may be only images.
func (s Store) PostMainWith(author, body string, agent bool, images []Attachment) (MainMessage, error) {
	body = strings.TrimSpace(body)
	author = strings.TrimSpace(author)
	if (body == "" && len(images) == 0) || len(body) > MainMaxBody || !utf8.ValidString(body) || len(author) > 80 {
		return MainMessage{}, ErrInvalid
	}
	var attachments []Attachment
	if len(images) > 0 {
		valid, err := s.validateAttachments(images)
		if err != nil {
			return MainMessage{}, err
		}
		attachments = valid
	}
	if author == "" {
		author = "you"
		if agent {
			author = "owner"
		}
	}
	var m MainMessage
	_, err := s.changeMain(func(c *MainChannel) error {
		m = MainMessage{ID: c.Next, Author: author, Agent: agent, Body: body, Attachments: attachments, At: s.now()}
		c.Next++
		c.Messages = append(c.Messages, m)
		return nil
	})
	return m, err
}

// MainAttachment finds an image posted in the main channel, for the owner
// agent to pass on to a thread.
func (s Store) MainAttachment(id string) (Attachment, error) {
	c, err := s.Main()
	if err != nil {
		return Attachment{}, err
	}
	for _, m := range c.Messages {
		for _, a := range m.Attachments {
			if a.ID == id && s.HasAttachment(a) {
				return a, nil
			}
		}
	}
	return Attachment{}, ErrNotFound
}

// MainPending lists the person's messages no owner agent was given yet.
func (c MainChannel) MainPending() []MainMessage {
	var out []MainMessage
	for _, m := range c.Messages {
		if !m.Agent && m.ID > c.Handled {
			out = append(out, m)
		}
	}
	return out
}

// TakeMain hands the person's pending messages to the owner agent: they
// count as handled, and the channel shows it working.
func (s Store) TakeMain() ([]MainMessage, error) {
	var taken []MainMessage
	_, err := s.changeMain(func(c *MainChannel) error {
		taken = c.MainPending()
		if len(taken) > 0 {
			c.Handled = taken[len(taken)-1].ID
			c.Working = true
		}
		return nil
	})
	return taken, err
}

// SetMainWorking records whether an owner agent is running.
func (s Store) SetMainWorking(working bool) error {
	c, err := s.Main()
	if err == nil && c.Working == working {
		return nil
	}
	_, err = s.changeMain(func(c *MainChannel) error {
		c.Working = working
		return nil
	})
	return err
}

// WaitMain returns the channel once it differs from what since names (its
// Next and Working, as MainStamp prints them), or after wait.
func (s Store) WaitMain(ctx context.Context, since string, wait time.Duration) (MainChannel, error) {
	deadline := time.Now().Add(wait)
	for {
		signal := changedSignal()
		c, err := s.Main()
		if err != nil || c.Stamp() != since || !time.Now().Before(deadline) {
			return c, err
		}
		timer := time.NewTimer(min(ChangePoll, time.Until(deadline)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return c, nil
		case <-signal:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// Stamp names the channel's state for WaitMain.
func (c MainChannel) Stamp() string {
	w := "0"
	if c.Working {
		w = "1"
	}
	return strconv.Itoa(c.Next) + "-" + w
}
