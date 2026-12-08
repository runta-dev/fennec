package owner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"fennec/internal/board"
)

// An owner agent run (FEN-314) is a goroutine in the thread service, not a
// process: it calls the model through Magpie (magpie.go) and runs its tools
// in process: post and thread are Tools.Call, the thread lookup tools
// (FEN-350) Tools.Lookup, and the history tools read
// the channel's day files (history.go). A run starts a fresh conversation,
// or goes on in the project's last one when that costs less (FEN-420,
// cost.go, session.go).
//
// Overhead budget: from the runner seeing the message to the request
// leaving for Magpie, under 10 ms. Whatever would cost more is kept off that
// path: the messages are marked handled (an fsynced rewrite of the channel)
// and the history files are rendered while the request is on its way, and
// the board's description is cached until the board changes.

// maxSteps caps the model calls of one turn; maxToolCallsPerTurn caps the
// total tool calls across a turn so a runaway wake cannot burn hundreds of
// tool calls (FEN-1238).
var (
	maxSteps            = 15
	maxToolCallsPerTurn = 40
)

// noReleaseError wraps an error from an owner run that already took visible
// actions, so the runner must not roll back Handled and re-process the same
// message batch (FEN-1238).
type noReleaseError struct{ err error }

func (e *noReleaseError) Error() string { return e.err.Error() }
func (e *noReleaseError) Unwrap() error { return e.err }

// Claude Code moves an open MCP tool call to a background task after 120s and
// delivers its result as a plain-text <task-notification> that strips inline
// images to disk (FEN-579). Flush a parked finish tool call before that timeout
// and never reuse one that has already approached it.
const (
	defaultFinishFlushAfter = 90 * time.Second
	defaultFinishReuseLimit = 105 * time.Second
	finishFlushTimeout      = 30 * time.Second
)

func (r Runner) finishFlushAfter() time.Duration {
	if r.FinishFlushAfter < 0 {
		return 0
	}
	if r.FinishFlushAfter > 0 {
		return r.FinishFlushAfter
	}
	return defaultFinishFlushAfter
}

func (r Runner) finishReuseLimit() time.Duration {
	if r.FinishReuseLimit > 0 {
		return r.FinishReuseLimit
	}
	return defaultFinishReuseLimit
}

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

func (r Runner) toolDefinitions() []map[string]any {
	if r.ToolNames == nil {
		return ownerTools
	}
	var tools []map[string]any
	for _, definition := range ownerTools {
		function := definition["function"].(map[string]any)
		if slices.Contains(r.ToolNames, function["name"].(string)) {
			tools = append(tools, definition)
		}
	}
	return tools
}

// run is one owner agent run for a project.
type run struct {
	magpie     *Magpie
	model      string // the model it runs on (FEN-485)
	tools      Tools
	modelTools []map[string]any
	dir        string
	// external is the outside channels' history (FEN-795).
	external string
	history  chan struct{} // closed once the history files are provisioned
	// taken is closed once the run's messages are marked handled; tools
	// that act wait for it, after starting it with take (FEN-593).
	taken    chan struct{}
	take     func()
	messages []chatMessage
	acted    bool // it called a tool that changed something
	replied  bool // it posted a visible reply (post, form, or thread ask)
	// actions are those calls, as tool:action (FEN-442: a watcher
	// review's outcome).
	actions []string
	// FEN-420: the conversation's name to Magpie, and what its calls used.
	session       string
	now           func() time.Time
	usage         Calls
	first         *chatUsage // the run's first call
	context       int        // the last call's prompt tokens plus its answer
	lastCall      time.Time
	components    map[string]float64
	toolResults   map[string]ToolResultStatistic
	missingUsage  int
	pendingFinish bool // true when the last turn returned early on finish
	wake          *wakeTracker
}

type turnResult struct {
	text string
	err  error
}

// turn calls the model until it answers without a tool call. Messages are
// added only in whole steps (an assistant message with all its tool
// results), so an interrupted turn leaves a valid conversation.
func (r *run) turn(ctx context.Context, sent func(time.Time)) turnResult {
	r.pendingFinish = false
	turnToolCalls := 0
	budgetWarned := false
	for step := 0; step < maxSteps; step++ {
		started := time.Now()
		tracesIn(ctx).record("owner_model_started", started, nil)
		toolsDef := r.modelTools
		if len(toolsDef) == 0 {
			toolsDef = ownerTools
		}
		reply, err := r.magpie.chatIn(ctx, r.model, r.session, r.messages, toolsDef, sent)
		tracesIn(ctx).record("owner_model_finished", started, err)
		sent = nil
		if err != nil {
			return turnResult{err: err}
		}
		m := reply.Choices[0].Message
		if r.components == nil {
			r.components = make(map[string]float64)
		}
		for component, tokens := range promptComponents(r.messages) {
			r.components[component] += tokens
		}
		if reply.Usage == nil {
			r.missingUsage++
		}
		r.usage.Add(reply.Usage, len(m.ToolCalls))
		if r.first == nil {
			r.first = reply.Usage
			if r.first == nil {
				r.first = &chatUsage{}
			}
		}
		if u := reply.Usage; u != nil && u.Prompt > 0 {
			r.context = u.Prompt + u.Completion
		} else {
			r.context = -1 // unknown: not kept, its cost can't be weighed
		}
		r.lastCall = r.now()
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
		finished, failed, needsResults := false, false, false
		if r.tools.postRefused == nil {
			r.tools.postRefused = new(bool)
		}
		// FEN-1040, FEN-1100: post, knowledge, and activity may name threads
		// filed earlier in their batch, so filing, updating the agenda, and
		// answering take one model call instead of several.
		var created []string
		r.tools.created = &created
		// Consecutive reads run at once (FEN-1040); their results keep
		// the calls' order.
		read := make(map[int]callResult)
		for index, call := range m.ToolCalls {
			var out string
			var err error
			switch res, ok := read[index]; {
			case ok:
				out, err = res.out, res.err
			case readOnly(call.Function.Name):
				group := m.ToolCalls[index:]
				for n, c := range group {
					if !readOnly(c.Function.Name) {
						group = group[:n]
						break
					}
				}
				for n, res := range r.readAll(ctx, group) {
					read[index+n] = res
				}
				out, err = read[index].out, read[index].err
			case acceptsCreated(call.Function.Name) && failed && (!toolNeedsInspection(call.Function.Name, call.Function.Arguments) || createdRef.MatchString(call.Function.Arguments)):
				verb, retry := createdRefusal(call.Function.Name)
				err = fmt.Errorf("%s: an earlier call in this batch failed; resolve it, then %s", verb, retry)
			case acceptsCreated(call.Function.Name):
				args, names, fillErr := fillCreated(call.Function.Name, call.Function.Arguments, created)
				if err = fillErr; err == nil {
					out, err = r.call(ctx, call.Function.Name, args)
					if err == nil && names != "" {
						out += " (" + names + ")"
					}
				}
			default:
				out, err = r.call(ctx, call.Function.Name, call.Function.Arguments)
			}
			if toolNeedsInspection(call.Function.Name, call.Function.Arguments) {
				needsResults = true
			}
			if call.Function.Name == "finish" {
				if failed || needsResults || index != len(m.ToolCalls)-1 {
					err = errors.New("finish was not accepted: inspect lookup results, resolve tool failures, and put finish last")
				} else if err == nil {
					finished = true
				}
			}
			if err != nil {
				failed = true
				out = "Error: " + err.Error()
			}
			if call.Function.Name == "post" && r.tools.postRefused != nil && *r.tools.postRefused {
				failed = true
			}
			if r.toolResults == nil {
				r.toolResults = make(map[string]ToolResultStatistic)
			}
			stat := r.toolResults[call.Function.Name]
			stat.Add(out)
			r.toolResults[call.Function.Name] = stat
			done = append(done, chatMessage{Role: "tool", ToolCallID: call.ID, Content: out})

		}
		turnToolCalls += len(m.ToolCalls)
		if !finished && !budgetWarned && len(done) > 1 && (step >= maxSteps-2 || turnToolCalls >= maxToolCallsPerTurn-6) {
			budgetWarned = true
			if prev, ok := done[len(done)-1].Content.(string); ok {
				done[len(done)-1].Content = prev + "\n\n[Budget notice: you are near the per-wake step/tool limit. Stop reading more history or threads, take your final action or reply now, and call finish.]"
			}
		}
		r.messages = append(r.messages, done...)
		if ctx.Err() != nil {
			return turnResult{err: ctx.Err()}
		}
		if finished && !failed {
			if r.context > 0 {
				pending, _ := json.Marshal(done[1:])
				r.context += len(pending)
			}
			r.pendingFinish = true
			return turnResult{text: text}
		}
		if turnToolCalls >= maxToolCallsPerTurn {
			return turnResult{err: fmt.Errorf("stopped after %d tool calls", turnToolCalls)}
		}
	}
	return turnResult{err: fmt.Errorf("stopped after %d model calls", maxSteps)}
}

func (r *run) call(ctx context.Context, name, args string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if r.tools.Authorize != nil {
		if err := r.tools.Authorize(name); err != nil {
			return "", err
		}
	}
	raw := json.RawMessage(args)
	if strings.TrimSpace(args) == "" {
		raw = json.RawMessage(`{}`)
	}
	if name == "finish" {
		return r.tools.Call(name, raw)
	}
	if strings.HasPrefix(name, "history_") {
		select {
		case <-r.history:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return historyCall(ctx, r.dir, r.external, name, raw)
	}
	if isLookup(name) {
		return r.tools.Lookup(name, raw) // reads only: not acting
	}
	if r.taken != nil {
		r.take()
		select {
		case <-r.taken:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	r.acted = true
	act := actionName(name, raw)
	r.actions = append(r.actions, act)
	out, err := r.tools.Call(name, raw)
	if err == nil && (name == "post" || name == "form" || act == "thread:ask") {
		r.replied = true
	}
	r.wake.noteTool(name, raw, out, err)
	return out, err
}

type callResult struct {
	out string
	err error
}

// readOnly calls only read: the thread lookups and the history tools.
func readOnly(name string) bool {
	return isLookup(name) || strings.HasPrefix(name, "history_")
}

// readAll runs read-only calls at once and returns their results in order
// (FEN-1040).
func (r *run) readAll(ctx context.Context, calls []toolCall) []callResult {
	out := make([]callResult, len(calls))
	if len(calls) == 1 {
		out[0].out, out[0].err = r.call(ctx, calls[0].Function.Name, calls[0].Function.Arguments)
		return out
	}
	var wg sync.WaitGroup
	for i, c := range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i].out, out[i].err = r.call(ctx, c.Function.Name, c.Function.Arguments)
		}()
	}
	wg.Wait()
	return out
}

// createdRef is a batch call's name for a thread filed earlier in its batch:
// {{created}} for the first, {{created:N}} for the Nth (FEN-1040, FEN-1100).
var createdRef = regexp.MustCompile(`\{\{\s*created(?:\s*:\s*(\d+))?\s*\}\}`)

func acceptsCreated(name string) bool {
	return name == "post" || name == "knowledge" || name == "activity"
}

func createdRefusal(name string) (verb, retry string) {
	switch name {
	case "post":
		return "not posted", "post"
	case "knowledge":
		return "knowledge not updated", "update"
	case "activity":
		return "activity not recorded", "record"
	default:
		return name + " not run", "retry"
	}
}

// fillCreated puts the refs of the threads filed earlier in the batch in
// place of {{created}} names, in raw JSON arguments (a ref has nothing JSON
// would escape). It also says which refs it put in, for the tool result. A
// name with no such thread refuses the call: it is not run with a hole in it.
func fillCreated(name, args string, created []string) (string, string, error) {
	var missing string
	used := map[string]string{}
	filled := createdRef.ReplaceAllStringFunc(args, func(match string) string {
		n := 1
		if m := createdRef.FindStringSubmatch(match); m[1] != "" {
			n, _ = strconv.Atoi(m[1])
		}
		if n < 1 || n > len(created) {
			if missing == "" {
				missing = match
			}
			return match
		}
		used[match] = created[n-1]
		return created[n-1]
	})
	if missing != "" {
		verb, retry := createdRefusal(name)
		return "", "", fmt.Errorf("%s: %s names no thread filed earlier in this batch (%d filed); %s again with the ref", verb, missing, len(created), retry)
	}
	var names []string
	for match, ref := range used {
		names = append(names, match+" = "+ref)
	}
	slices.Sort(names)
	return filled, strings.Join(names, ", "), nil
}

func toolNeedsInspection(name, arguments string) bool {
	if isLookup(name) || strings.HasPrefix(name, "history_") {
		return true
	}
	var input struct{ Action string }
	json.Unmarshal([]byte(arguments), &input)
	switch name + ":" + input.Action {
	case "knowledge:list", "knowledge:read", "knowledge:history", "watcher:list", "watcher:show",
		"ingestion:status", "ingestion:probe", "ingestion:outcomes", "activity:list":
		return true
	}
	return false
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
	ctx, cancel := context.WithTimeout(parent, MaxRun)
	defer cancel()
	// FEN-609: verify Magpie before claiming the channel and turning Working
	// on, so a fresh cloud computer with no signed-in agent/model never
	// flickers the typing indicator on. Once verified this is an atomic load.
	if err := r.Magpie.verify(ctx); err != nil {
		tracesIn(ctx).record("owner_wake_failed", woke, err)
		return err
	}
	if c.SignInNoticed == nil || *c.SignInNoticed {
		if err := r.Store.SetMainModelAvailable(project); err != nil {
			return err
		}
	}
	last := pending[len(pending)-1].ID
	background := make(chan struct{})
	startBackground := sync.OnceFunc(func() { close(background) })
	// Off the critical path: mark them handled, and render the history.
	// FEN-593: the take turns Working on, and a reply turns it off only
	// for messages already taken. A reply that a quick answer posted first
	// left the channel working after it, so tools that act wait for taken.
	type takeResult struct {
		count int
		err   error
	}
	took := make(chan takeResult, 1)
	taken := make(chan struct{})
	go func() {
		<-background
		claimed, err := r.Store.TakeMainThrough(project, last, true)
		close(taken)
		took <- takeResult{count: len(claimed), err: err}
	}()
	dir := r.Store.MainWorkDir(project)
	history := make(chan struct{})
	go func() {
		<-background
		defer close(history)
		if _, err := r.Store.ProvisionMainHistory(project, dir); err != nil {
			log.Printf("main channel %s: history files: %v", project, err)
		}
	}()
	defer func() { startBackground(); <-history }()

	given := personIDs(pending)
	seen := last
	reviews := &Reviews{}
	reviews.Add(pending)
	// Through a pointer, like Seen: a turn's tools see later changes.
	watchers, watched := watchersOf(nil, pending)
	if !watched {
		watchers = nil
	}
	wakes, quiet := wakesOf(pending), allQuiet(pending)
	// FEN-485: the model by the provider order and the quota (model.go).
	choice := r.Magpie.choose(r.modelQuota(), r.now())
	r.noteModel(choice)
	a := &run{magpie: r.Magpie, model: choice.Model, modelTools: r.toolDefinitions(), dir: dir, external: r.Store.ExternalHistoryDir(project), history: history, taken: taken, take: startBackground, now: r.now, wake: newWakeTracker(r.now()),
		tools: Tools{Authorize: r.AuthorizeTool, Store: r.Store, Author: r.authorIn(project, c, pending), Project: project, Given: &given, Seen: &seen, Reviews: reviews,
			Findings: findingsOf(pending), Ingestions: r.Ingestions, Watchers: &watchers, Wakes: &wakes, Credit: r.newCredit(project), Usage: r.Usage, DiscordReply: r.DiscordReply, DiscordWebSend: r.DiscordWebSend, NotionReply: r.NotionReply, Outbound: r.Outbound}}
	a.wake.addMessages(pending)
	a.tools.Model = &a.model
	a.tools.traces = tracesIn(ctx)
	settled := false
	settle := func() {
		if !settled {
			settled = true
			r.settleLedger(project, a, wakes, quiet)
		}
	}
	defer func() { startBackground(); settle() }()
	person := board.HasPersonMessage(pending)
	// FEN-420: go on in the project's last conversation when that costs
	// less than a fresh one.
	boardNow := r.boardContext(project)
	fresh := r.firstPromptIn(project, c, pending)
	images := r.reviewImages(project, pending)
	rec := usageRecord{At: r.now().UTC(), TTL: r.reuseFor(a.model).ttl().String(), Messages: len(pending)}
	rec.addWakes(pending)
	kept, turns := r.sessions.take(project), 0
	if kept != nil && kept.pendingFinish && r.now().Sub(kept.last) >= r.finishReuseLimit() {
		log.Printf("main channel %s: owner agent starts fresh; parked finish was idle for %s", project, r.now().Sub(kept.last).Round(time.Second))
		kept = nil
	}
	if kept != nil && kept.model != "" && kept.model != a.model {
		// Its cache is the other model's: start fresh on this one.
		log.Printf("main channel %s: owner agent starts fresh on %s (%s); its conversation was on %s", project, a.model, choice.Why, kept.model)
		kept = nil
	}
	if kept != nil && !r.Strategy.NoReuse && !r.Reuse.Off {
		next := r.nextPrompt(project, kept, c, pending, boardNow)
		est := r.sessions.estimates(project)
		t := Turn{C: float64(kept.context), S: est.S, D: est.PerByte * float64(len(fresh)), M: est.PerByte * float64(len(next)), N: est.N}
		d := r.reuseFor(a.model).decide(r.pricesOf(a.model), t, r.now().Sub(kept.last))
		if r.Strategy.LongSession {
			d.reuse, d.why = true, "long session: "+d.why
		}
		rec.Why, rec.CStar, rec.Context = d.why, d.cstar, kept.context
		log.Printf("main channel %s: owner agent %s (%s; estimated reuse %.0f vs fresh %.0f base tokens, S %.0f D %.0f m %.0f n %.1f)",
			project, map[bool]string{true: "goes on in its conversation", false: "starts fresh"}[d.reuse], d.why, d.reuseC, d.freshC, t.S, t.D, t.M, t.N)
		if d.reuse {
			a.messages, a.session, turns = kept.messages, kept.id, kept.turns
			a.add(r.contentWith(next, pending, images))
			rec.Reused = true
		}
	}
	startFresh := func() {
		a.session = newSessionID(project)
		a.messages = []chatMessage{{Role: "system", Content: r.systemPromptOn(project, a.model)}}
		a.add(r.contentWith(fresh, pending, images))
	}
	if !rec.Reused {
		startFresh()
	}
	log.Printf("main channel %s: owner agent runs on %s (%s)", project, a.model, choice.Why)
	rec.Session, rec.Model = a.session, a.model
	untouched := len(a.messages)
	runTurns := 1
	defer func() {
		r.account(project, a, &rec, runTurns, len(fresh), len(images) == 0 && !hasImages(pending))
	}()
	prepared := time.Now()

	var sentMu sync.Mutex
	var sentAt time.Time
	sent := func(t time.Time) {
		sentMu.Lock()
		sentAt = t
		sentMu.Unlock()
		startBackground()
	}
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
		go func() {
			result := a.turn(turnCtx, sent)
			startBackground()
			results <- result
		}()
	}
	startTurn(sent)
	busy, lastText, reported := true, "", false
	// The model is already working; only now wait for the messages to be
	// marked handled, before looking for newer ones.
	if takeRes := <-took; takeRes.err != nil {
		stopTurn()
		<-results
		return takeRes.err
	} else if takeRes.count == 0 {
		// Another run already claimed these messages (FEN-1238).
		stopTurn()
		<-results
		settled = true
		return nil
	}
	check := time.NewTicker(200 * time.Millisecond)
	defer check.Stop()
	finish := func(err error) error {
		stopTurn()
		alreadyHandled := a.acted && (!person || a.replied)
		if parent.Err() != nil || errors.Is(err, context.Canceled) {
			settled = true
			if !alreadyHandled {
				if releaseErr := r.Store.ReleaseMain(project, c.Handled, seen); releaseErr != nil {
					log.Printf("main channel %s: release interrupted messages: %v", project, releaseErr)
				}
			}
			if parent.Err() == nil {
				if alreadyHandled {
					return nil
				}
				return fmt.Errorf("%w: %w", errUnavailable, err)
			}
			return parent.Err()
		}
		if person || err != nil {
			r.fail(project, start, lastText, err, tracesIn(ctx).snapshot()...)
		}
		if err != nil {
			settled = true
			if alreadyHandled {
				return &noReleaseError{err: err}
			}
		}
		return err
	}
	for {
		signal := board.MainChanged()
		select {
		case res := <-results:
			busy = false
			if res.err == nil && a.pendingFinish {
				lastText = res.text
				if ctx.Err() != nil {
					return nil
				}
			} else if ctx.Err() != nil {
				return finish(ctx.Err())
			}
			if !reported {
				report()
				reported = true
			}
			if res.err != nil {
				if parent.Err() != nil || errors.Is(res.err, context.Canceled) {
					return finish(res.err)
				}
				if errors.Is(res.err, errUnavailable) && !a.acted && len(a.messages) == untouched {
					stopTurn()
					settled = true // given back: the next run counts them
					return res.err // nothing done: the runner retries later
				}
				// FEN-485: the model refused or failed before anything was
				// done: pass it over and start again on the next one.
				var me *modelError
				if errors.As(res.err, &me) && !a.acted && len(a.messages) == untouched && runTurns == 1 {
					r.Magpie.failed(me.model, r.now())
					if next := r.Magpie.choose(r.modelQuota(), r.now()); next.Model != a.model {
						tracesIn(ctx).record("owner_model_fallback", time.Now(), res.err)
						r.noteModel(next)
						log.Printf("main channel %s: owner agent on %s failed (%v); starts again on %s (%s)", project, a.model, res.err, next.Model, next.Why)
						stopTurn()
						a.model = next.Model
						rec.Reused, rec.Model = false, a.model
						startFresh()
						rec.Session = a.session
						untouched = len(a.messages)
						startTurn(nil)
						busy = true
						continue
					}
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
				// Everything answered; the next message may go on in this
				// conversation (FEN-420).
				if !r.Strategy.NoReuse && !r.Reuse.Off && a.first != nil && a.context > 0 {
					savedBoard := boardNow
					if a.acted {
						savedBoard = r.boardContext(project)
					}
					needsNow, _ := r.Store.NeedsYouContextIn(project, now, r.now())
					kept := &ownerSession{id: a.session, model: a.model, messages: a.messages, last: a.lastCall,
						context: a.context, board: savedBoard, needsYou: normalizeNeedsYou(needsNow),
						knowledge: r.knowledgeDocuments(project), seen: seen, turns: turns + runTurns,
						pendingFinish: a.pendingFinish}
					if kept.pendingFinish && r.Magpie != nil && r.finishFlushAfter() > 0 {
						delay := r.finishFlushAfter()
						kept.flushTimer = time.AfterFunc(delay, func() { r.flushPendingFinish(parent, project, kept) })
					}
					r.sessions.keep(project, kept)
				}
				return nil
			}
			continue
		}
		if busy && !board.HasPersonMessage(more) {
			continue // thread events wait for the turn to end
		}
		// Thread events alone don't bring the typing bubble back after a
		// post (FEN-346); a person's message does.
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
		tracesIn(ctx).add(taken)
		given = append(given, personIDs(taken)...)
		seen = taken[len(taken)-1].ID
		reviews.Add(taken)
		if _, err := r.Store.ProvisionMainHistory(project, dir); err != nil {
			log.Printf("main channel %s: history files: %v", project, err)
		}
		for n, f := range findingsOf(taken) {
			a.tools.Findings[n] = f
		}
		if len(watchers) > 0 {
			if more, ok := watchersOf(watchers, taken); ok {
				watchers = more
			} else {
				watchers = nil // the person or a thread joined in
			}
		}
		rec.addWakes(taken)
		a.wake.addMessages(taken)
		wakes = append(wakes, wakesOf(taken)...)
		quiet = quiet && allQuiet(taken)
		a.add(r.contentWith(r.followPrompt(project, taken, interrupted), taken, r.reviewImages(project, taken)))
		runTurns++
		startTurn(nil)
		busy = true
	}
}

// pricesOf are a model's prices: the configured ones, else Magpie's list,
// else Anthropic's ratios.
func (r Runner) pricesOf(model string) Prices {
	if r.Reuse.Prices != nil {
		return *r.Reuse.Prices
	}
	if r.Magpie != nil {
		if p := r.Magpie.pricesFor(model); p != nil {
			return *p
		}
	}
	return defaultPrices
}

// account logs a run's tokens, adds them to the project's usage file and
// learns its estimates from them (FEN-420).
func (r Runner) account(project string, a *run, rec *usageRecord, turns, freshBytes int, textOnly bool) {
	if a.usage.Calls == 0 {
		a.tools.traces.usage(0, a.missingUsage, false, nil)
		return
	}
	p := r.pricesOf(a.model)
	rec.Turns, rec.Calls = turns, a.usage
	rec.Components, rec.MissingUsage, rec.Finished = a.components, a.missingUsage, r.now().UTC()
	rec.ToolResults = a.toolResults
	if rec.ToolResults == nil {
		rec.ToolResults = make(map[string]ToolResultStatistic)
	}
	ttl := r.reuseFor(a.model).ttl()
	rec.Cost, rec.Prompt = p.Cost(a.usage, ttl), p.PromptCost(a.usage, ttl)
	prefix, firstTokens := 0, 0
	if f := a.first; f != nil {
		if rec.Reused {
			rec.Message = f.Details.CacheWrite + max(0, f.Prompt-f.Details.Cached-f.Details.CacheWrite)
		} else {
			prefix = f.Details.Cached
			firstTokens = f.Prompt - f.Details.Cached
			rec.Prefix, rec.Dynamic = prefix, firstTokens
		}
	}
	if !textOnly {
		firstTokens = 0
	}
	if rec.Reused {
		freshBytes = 0
	}
	r.sessions.learn(project, float64(a.usage.Calls)/float64(max(turns, 1)), prefix, firstTokens, freshBytes)
	u := a.usage
	log.Printf("main channel %s: owner agent tokens (%s, %s): %d calls, %d tool calls, input %d, cache read %d, cache write %d, output %d; %.0f base tokens (%.0f without output)",
		project, a.session, map[bool]string{true: "reused", false: "fresh"}[rec.Reused], u.Calls, u.ToolCalls, u.Input, u.CacheRead, u.CacheWrite, u.Output, rec.Cost, rec.Prompt)
	err := appendUsage(UsageFile(r.Store.MainDir(project)), *rec)
	if a.wake != nil {
		tokens := u.Input + u.CacheRead + u.CacheWrite + u.Output
		outcome := "ok"
		if !a.acted {
			outcome = "noop"
		}
		if wakeErr := board.AppendWake(r.Store.MainDir(project), a.wake.build(r.now(), tokens, outcome)); wakeErr != nil {
			log.Printf("main channel %s: wake log: %v", project, wakeErr)
		}
	}
	a.tools.traces.usage(a.usage.Calls, a.missingUsage, err == nil, err)
	if err != nil {
		log.Printf("main channel %s: usage log: %v", project, err)
	}
}

// flushPendingFinish closes a parked finish tool call before Claude Code's 120s
// MCP timeout moves it to a background task (FEN-579). Keeping the same model
// and tool set lets Magpie settle the underlying Claude Code run into normal
// idle state while preserving the warm prompt cache for subsequent turns.
func (r Runner) flushPendingFinish(parent context.Context, project string, kept *ownerSession) {
	if parent != nil && parent.Err() != nil {
		return
	}
	if !r.sessions.claimForFlush(project, kept) {
		return
	}
	msgs := make([]chatMessage, len(kept.messages))
	copy(msgs, kept.messages)
	if len(msgs) == 0 || msgs[len(msgs)-1].Role != "tool" {
		return
	}
	msgs[len(msgs)-1].Content = "Finished. No new messages arrived; reply briefly with no tool calls to close the turn."

	base := parent
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, finishFlushTimeout)
	defer cancel()
	reply, err := r.Magpie.chatIn(ctx, kept.model, kept.id, msgs, r.toolDefinitions(), nil)
	if err != nil {
		log.Printf("main channel %s: flush pending finish: %v", project, err)
		return
	}
	m := reply.Choices[0].Message
	if len(m.ToolCalls) > 0 {
		log.Printf("main channel %s: flush pending finish returned %d tool call(s); discarding session", project, len(m.ToolCalls))
		return
	}
	text := "Done."
	if m.Content != nil && strings.TrimSpace(*m.Content) != "" {
		text = *m.Content
	}
	kept.messages = append(msgs, chatMessage{Role: "assistant", Content: text})
	kept.pendingFinish = false
	kept.last = r.now()
	if u := reply.Usage; u != nil && u.Prompt > 0 {
		kept.context = u.Prompt + u.Completion
	}
	r.sessions.restoreAfterFlush(project, kept)
	log.Printf("main channel %s: flushed pending finish before MCP timeout (%s)", project, kept.id)
}

func hasImages(messages []board.MainMessage) bool {
	for _, m := range messages {
		if len(m.Attachments) > 0 {
			return true
		}
	}
	return false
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
		path := r.Store.AttachmentPath(a)
		data, err := os.ReadFile(path)
		if !isImageAttachment(a, data) {
			if err != nil {
				notes = append(notes, fmt.Sprintf("file %s (%s) could not be read here", a.ID, a.Name))
				continue
			}
			images = append(images, map[string]any{"type": "text", "text": formatFileAttachment(path, a, data)})
			continue
		}
		if err != nil {
			notes = append(notes, fmt.Sprintf("image %s could not be read here", a.ID))
			continue
		}
		mediaType, encoded, convErr := prepareOwnerImage(path, a, data)
		switch {
		case errors.Is(convErr, errImageTooLarge) || a.Width > maxImageSide || a.Height > maxImageSide:
			notes = append(notes, fmt.Sprintf("image %s is too large to show you", a.ID))
		case convErr != nil:
			notes = append(notes, fmt.Sprintf("image %s (%s) could not be converted for viewing", a.ID, a.MediaType))
		default:
			images = append(images,
				map[string]any{"type": "text", "text": fmt.Sprintf("image %s:", a.ID)},
				map[string]any{"type": "image_url", "image_url": map[string]any{
					"url": "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(encoded),
				}})
		}
	}
	if len(notes) > 0 {
		text += "\n\n(" + strings.Join(notes, "; ") + ")"
	}
	return append([]map[string]any{{"type": "text", "text": text}}, images...)
}
