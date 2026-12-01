package owneragent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"fennec/internal/board"
)

// An owner agent run (FEN-314) is a goroutine in the queue service, not a
// process: it calls the model through Magpie (magpie.go) and runs its tools
// in process: reply and thread are Tools.Call, the thread lookup tools
// (FEN-350) Tools.Lookup, and the history tools read
// the channel's day files (history.go). Every run starts a fresh
// conversation; nothing carries over between runs.
//
// Overhead budget: from the runner seeing the message to the request
// leaving for Magpie, under 10 ms. Whatever would cost more is kept off that
// path: the messages are marked handled (an fsynced rewrite of the channel)
// and the history files are rendered while the request is on its way, and
// the board's description is cached until the board changes.

// maxSteps caps the model calls of one turn.
const maxSteps = 40

// ownerTools are the model's tool definitions.
var ownerTools = func() []map[string]any {
	var out []map[string]any
	for _, t := range slices.Concat(toolList, threadLookupTools, historyTools) {
		out = append(out, map[string]any{"type": "function", "function": map[string]any{
			"name": t["name"], "description": t["description"], "parameters": t["inputSchema"],
		}})
	}
	return out
}()

// run is one owner agent run for a project.
type run struct {
	magpie   *Magpie
	tools    Tools
	dir      string
	history  chan struct{} // closed once the history files are provisioned
	messages []chatMessage
	acted    bool // it called a tool that changed something
}

type turnResult struct {
	text string
	err  error
}

// turn calls the model until it answers without a tool call. Messages are
// added only in whole steps (an assistant message with all its tool
// results), so an interrupted turn leaves a valid conversation.
func (r *run) turn(ctx context.Context, sent func(time.Time)) turnResult {
	for step := 0; step < maxSteps; step++ {
		reply, err := r.magpie.chat(ctx, r.messages, ownerTools, sent)
		sent = nil
		if err != nil {
			return turnResult{err: err}
		}
		m := reply.Choices[0].Message
		text := ""
		if m.Content != nil {
			text = *m.Content
		}
		if len(m.ToolCalls) == 0 {
			if text != "" {
				r.messages = append(r.messages, chatMessage{Role: "assistant", Content: text})
			}
			return turnResult{text: text}
		}
		done := []chatMessage{{Role: "assistant", Content: text, ToolCalls: m.ToolCalls}}
		for _, call := range m.ToolCalls {
			out, err := r.call(ctx, call.Function.Name, call.Function.Arguments)
			if err != nil {
				out = "Error: " + err.Error()
			}
			done = append(done, chatMessage{Role: "tool", ToolCallID: call.ID, Content: out})
		}
		r.messages = append(r.messages, done...)
		if ctx.Err() != nil {
			return turnResult{err: ctx.Err()}
		}
	}
	return turnResult{err: fmt.Errorf("stopped after %d model calls", maxSteps)}
}

func (r *run) call(ctx context.Context, name, args string) (string, error) {
	raw := json.RawMessage(args)
	if strings.TrimSpace(args) == "" {
		raw = json.RawMessage(`{}`)
	}
	if strings.HasPrefix(name, "history_") {
		select {
		case <-r.history:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return historyCall(ctx, r.dir, name, raw)
	}
	if isLookup(name) {
		return r.tools.Lookup(name, raw) // reads only: not acting
	}
	r.acted = true
	return r.tools.Call(name, raw)
}

// add appends a user message, joined to a user message that ended the
// conversation (an interrupted call), so roles keep alternating.
func (r *run) add(content []map[string]any) {
	if n := len(r.messages); n > 0 && r.messages[n-1].Role == "user" {
		if prev, ok := r.messages[n-1].Content.([]map[string]any); ok {
			r.messages[n-1].Content = append(prev, content...)
			return
		}
	}
	r.messages = append(r.messages, chatMessage{Role: "user", Content: content})
}

// answer runs the owner agent on a project's pending messages, as read in
// c when the runner woke (woke). It returns errUnavailable, having done
// nothing, when Magpie can't be reached: the runner gives the messages back
// and tries again later.
func (r Runner) answer(parent context.Context, project string, c board.MainChannel, woke time.Time) error {
	pending := c.MainPending()
	if len(pending) == 0 {
		return nil
	}
	last := pending[len(pending)-1].ID
	// Off the critical path: mark them handled, and render the history.
	took := make(chan error, 1)
	go func() {
		_, err := r.Store.TakeMainThrough(project, last, true)
		took <- err
	}()
	dir := r.Store.MainWorkDir(project)
	history := make(chan struct{})
	go func() {
		defer close(history)
		if _, err := r.Store.ProvisionMainHistory(project, dir); err != nil {
			log.Printf("main channel %s: history files: %v", project, err)
		}
	}()
	defer func() { <-history }()

	ctx, cancel := context.WithTimeout(parent, MaxRun)
	defer cancel()
	given := personIDs(pending)
	seen := last
	reviews := &Reviews{}
	reviews.Add(pending)
	a := &run{magpie: r.Magpie, dir: dir, history: history,
		tools: Tools{Store: r.Store, Author: r.authorIn(project, c, pending), Project: project, Given: &given, Seen: &seen, Reviews: reviews,
			Findings: findingsOf(pending), Ingestions: r.Ingestions}}
	person := board.HasPersonMessage(pending)
	a.messages = []chatMessage{{Role: "system", Content: r.systemPrompt(project)}}
	a.add(r.contentWith(r.firstPromptIn(project, c, pending), pending, r.reviewImages(project, pending)))
	prepared := time.Now()

	var sentMu sync.Mutex
	var sentAt time.Time
	sent := func(t time.Time) { sentMu.Lock(); sentAt = t; sentMu.Unlock() }
	report := func() {
		sentMu.Lock()
		at := sentAt
		sentMu.Unlock()
		if !at.IsZero() {
			if r.sent != nil {
				r.sent(project, woke, prepared, at)
			}
			log.Printf("main channel %s: owner agent request sent to Magpie %s after the wake (prompt ready at %s; %s after the post)",
				project, ms(at.Sub(woke)), ms(prepared.Sub(woke)), ms(at.Sub(pending[len(pending)-1].At)))
		}
	}

	start := c.Next
	results := make(chan turnResult, 1)
	stopTurn := func() {}
	defer func() { stopTurn() }() // whichever turn is current
	startTurn := func(sent func(time.Time)) {
		var turnCtx context.Context
		turnCtx, stopTurn = context.WithCancel(ctx)
		go func() { results <- a.turn(turnCtx, sent) }()
	}
	startTurn(sent)
	busy, lastText, reported := true, "", false
	// The model is already working; only now wait for the messages to be
	// marked handled, before looking for newer ones.
	if err := <-took; err != nil {
		stopTurn()
		<-results
		return err
	}
	check := time.NewTicker(200 * time.Millisecond)
	defer check.Stop()
	finish := func(err error) error {
		stopTurn()
		if person || err != nil {
			r.fail(project, start, lastText, err)
		}
		return err
	}
	for {
		signal := board.MainChanged()
		select {
		case res := <-results:
			busy = false
			if !reported {
				report()
				reported = true
			}
			if res.err != nil {
				if errors.Is(res.err, errUnavailable) && !a.acted && len(a.messages) == 2 {
					stopTurn()
					return res.err // nothing done: the runner retries later
				}
				return finish(res.err)
			}
			lastText = res.text
		case <-signal:
		case <-check.C:
		case <-ctx.Done():
			stopTurn()
			if busy {
				<-results
			}
			return finish(ctx.Err())
		}
		now, err := r.Store.Main(project)
		if err != nil {
			continue
		}
		more := now.MainPending()
		if len(more) == 0 {
			if !busy {
				stopTurn()
				return nil // everything answered; the next message starts a fresh run
			}
			continue
		}
		if busy && !board.HasPersonMessage(more) {
			continue // thread events wait for the turn to end
		}
		// Thread events alone don't bring the typing bubble back after a
		// reply (FEN-346); a person's message does.
		taken, err := r.Store.TakeMainThrough(project, more[len(more)-1].ID, board.HasPersonMessage(more))
		if err != nil || len(taken) == 0 {
			continue
		}
		interrupted := busy
		if busy {
			// The person added to what they said: stop the call in flight
			// and hand the model the new messages.
			stopTurn()
			<-results
			if !reported {
				report()
				reported = true
			}
		}
		person = person || board.HasPersonMessage(taken)
		// No turn is running here, so the tools see this at their next call.
		given = append(given, personIDs(taken)...)
		seen = taken[len(taken)-1].ID
		reviews.Add(taken)
		if _, err := r.Store.ProvisionMainHistory(project, dir); err != nil {
			log.Printf("main channel %s: history files: %v", project, err)
		}
		for n, f := range findingsOf(taken) {
			a.tools.Findings[n] = f
		}
		a.add(r.contentWith(r.followPrompt(project, taken, interrupted), taken, r.reviewImages(project, taken)))
		startTurn(nil)
		busy = true
	}
}

func ms(d time.Duration) string { return fmt.Sprintf("%.2f ms", float64(d.Microseconds())/1000) }

// maxImageBytes and maxImageSide are what the model accepts per image.
const (
	maxImageBytes = 5 << 20
	maxImageSide  = 8000
)

// content is a user message: the text, then the new messages' images
// (FEN-294) as data URLs, so the agent sees them. An image it can't be
// shown is named in the text instead.
func (r Runner) content(text string, messages []board.MainMessage) []map[string]any {
	return r.contentWith(text, messages, nil)
}

// contentWith is content with more images: the original requests' of
// threads that went to review (FEN-334).
func (r Runner) contentWith(text string, messages []board.MainMessage, extra []board.Attachment) []map[string]any {
	var notes []string
	var images []map[string]any
	all := []board.Attachment{}
	for _, m := range messages {
		all = append(all, m.Attachments...)
	}
	all = append(all, extra...)
	for _, a := range all {
		data, err := os.ReadFile(r.Store.AttachmentPath(a))
		switch {
		case err != nil:
			notes = append(notes, fmt.Sprintf("image %s could not be read here", a.ID))
		case len(data) > maxImageBytes || a.Width > maxImageSide || a.Height > maxImageSide:
			notes = append(notes, fmt.Sprintf("image %s is too large to show you", a.ID))
		default:
			images = append(images,
				map[string]any{"type": "text", "text": fmt.Sprintf("image %s:", a.ID)},
				map[string]any{"type": "image_url", "image_url": map[string]any{
					"url": "data:" + a.MediaType + ";base64," + base64.StdEncoding.EncodeToString(data),
				}})
		}
	}
	if len(notes) > 0 {
		text += "\n\n(" + strings.Join(notes, "; ") + ")"
	}
	return append([]map[string]any{{"type": "text", "text": text}}, images...)
}
