package owner

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"fennec/internal/board"
)

// Runner answers the projects' channels with owner agents. It runs in the
// cloud computer's queue service, next to the scheduler; each run is a
// goroutine calling the model through Magpie (FEN-314).
type Runner struct {
	Store Board
	// Magpie is the model client; nil means NewMagpie().
	Magpie *Magpie
	// boards caches each project's board description (FEN-314).
	boards *boardCache
	// Ingestions is the ingestion supervisor (FEN-334), for the owner
	// agent's ingestion tool; nil leaves the tool to read the stored feed.
	Ingestions IngestionControl
	// sent, in tests, gets each run's wake, prompt-ready and request-sent
	// times.
	sent func(project string, woke, prepared, sent time.Time)
	// Reuse sets when a turn goes on in the last one's conversation
	// (FEN-420, cost.go); the queue service reads it from the environment.
	Reuse ReuseConfig
	// Strategy turns FEN-420's token savings off, for the token benchmark;
	// the zero value has them all.
	Strategy Strategy
	// sessions keeps each project's last conversation and estimates.
	sessions *sessionStore
	// clock, in the token benchmark, is its simulated time; nil is
	// time.Now. It only times the reuse decision.
	clock func() time.Time
	// Watch paces the watcher review (FEN-442, watchreview.go); the queue
	// service reads it from the environment.
	Watch WatchReviewConfig
	// Demand paces the demand review (FEN-451).
	Demand DemandConfig
	// Agenda paces the work sessions (FEN-471, agenda.go).
	Agenda AgendaConfig
	// Usage reads the subscriptions' quota (usage.go): Start sets it from
	// the board (FEN-472); tests stand in their own; nil is "unknown".
	Usage func() *Usage
	// ModelUsage is the quota the model choice reads (FEN-485,
	// modelQuota): Start sets it to the board's reading at hand, never
	// waiting; nil is Usage.
	ModelUsage func() *Usage
	// review is the watcher review's state in memory.
	review *watchReview
}

// Strategy turns FEN-420's token savings off one by one, to measure them.
type Strategy struct {
	// NoReuse starts every turn in a fresh conversation.
	NoReuse bool
	// OldPrefix puts the day into the system prompt and the board first in
	// the first message, as before FEN-420.
	OldPrefix bool
	// FullBoard lists the board as before FEN-420: every thread with 160
	// characters of its latest message.
	FullBoard bool
	// LongSession goes on in one conversation whatever it costs (a
	// reference: a long-lived session compacted only when it is huge).
	LongSession bool
}

func (r Runner) now() time.Time {
	if r.clock != nil {
		return r.clock()
	}
	return time.Now()
}

// MaxRun ends an owner agent that is still going after this long.
var MaxRun = 30 * time.Minute

// mainPoll is how often the runner looks again without being woken: the
// watcher wakes it for posts by other processes (the board API), and its
// own writes wake it too.
const mainPoll = time.Second

// eventSettle is how long thread events wait for more before an owner agent
// starts on them alone, so threads that finish together get one answer
// (FEN-312). A person's message never waits.
var eventSettle = 3 * time.Second

// eventRescan is how often thread events are looked for without a change.
const eventRescan = 10 * time.Second

// retryFirst and retryMax pace the retries while Magpie is unavailable.
var (
	retryFirst = 30 * time.Second
	retryMax   = 5 * time.Minute
)

// runDone is how a run ended.
type runDone struct {
	project     string
	unavailable error // Magpie could not be reached; nothing was done
}

// Run answers every project's channel until ctx ends: each project has its
// own owner agent (FEN-298), and the projects' agents run side by side. It
// refuses to start unless its model client is bound to Magpie.
func (r Runner) Run(ctx context.Context) error {
	if r.Magpie == nil {
		r.Magpie = NewMagpie()
	}
	if err := r.Magpie.Check(); err != nil {
		return fmt.Errorf("owner agent: %w", err)
	}
	if r.boards == nil {
		r.boards = &boardCache{}
	}
	if r.sessions == nil {
		r.sessions = newSessionStore()
	}
	if r.review == nil {
		r.review = newWatchReview()
	}
	if moved, err := r.Store.MigrateMain(); err != nil {
		log.Printf("main channel: migrate: %v", err)
	} else if moved != "" {
		log.Printf("main channel: moved the board-wide channel to project %s", moved)
	}
	// An agent of an earlier service run is gone with it.
	projects, _ := r.Store.MainProjects()
	for _, p := range projects {
		if c, err := r.Store.Main(p); err == nil && c.InFlight != nil {
			if err := r.Store.ReleaseMain(p, *c.InFlight, c.Handled); err != nil {
				return fmt.Errorf("recover main channel %s: %w", p, err)
			}
		}
		if err := r.Store.SetMainWorking(p, false); err != nil {
			log.Printf("main channel %s: %v", p, err)
		}
		// Stores the messages of channels from before the daily records
		// (FEN-310), and whatever an earlier failure left out.
		if err := r.Store.ImportMainArchive(p); err != nil {
			log.Printf("main channel %s: message records: %v", p, err)
		}
		// FEN-338: replies from before Mark done followed stored reviews.
		if n, err := r.Store.LinkMainReviews(p); err != nil {
			log.Printf("main channel %s: linking review replies: %v", p, err)
		} else if n > 0 {
			log.Printf("main channel %s: linked %d review replies", p, n)
		}
		// FEN-412: list items dropped because their thread was done.
		if n, err := r.Store.AnchorMainItems(p); err != nil {
			log.Printf("main channel %s: anchoring review items: %v", p, err)
		} else if n > 0 {
			log.Printf("main channel %s: anchored items in %d review lists", p, n)
		}
	}
	// Warm what the first run needs: the connection to Magpie (and its
	// check that it is Magpie, with the models it lists), the quota the
	// model choice reads (FEN-485), and each project's board description.
	go func() {
		if err := r.Magpie.verify(ctx); err != nil {
			log.Printf("main channel: %v", err)
		}
		r.modelQuota()
		for _, p := range projects {
			r.boardContext(p)
		}
	}()
	watch := watchChannels(ctx, r.Store.MainProjectsDir())
	running := map[string]bool{}
	retryAt := map[string]time.Time{}
	retries := map[string]int{}
	done := make(chan runDone)
	stamp, scanned := "", time.Time{}
	woke, first := time.Now(), ""
	for ctx.Err() == nil {
		signal := board.MainChanged()
		projects, err := r.Store.MainProjects()
		if err != nil {
			log.Printf("main channel: %v", err)
		}
		// The project the watcher named goes first.
		sort.SliceStable(projects, func(i, j int) bool { return projects[i] == first && projects[j] != first })
		now := time.Now()
		for _, p := range projects {
			if running[p] || now.Before(retryAt[p]) {
				continue
			}
			c, err := r.Store.Main(p)
			if err != nil || !ready(c.MainPending(), now) {
				continue
			}
			running[p] = true
			go func(p string, c board.MainChannel, woke time.Time, known bool) {
				done <- r.start(ctx, p, c, woke, known)
			}(p, c, woke, retries[p] > 0)
		}
		// Also every eventRescan: an asking run's event may be waiting for
		// its question without any board change to wake us.
		if now := r.Store.ChangeStamp(); now != stamp || now == "" || time.Since(scanned) >= eventRescan {
			stamp, scanned = now, time.Now()
			r.noteEvents()
		}
		// FEN-442: start the watcher reviews that are due (compares a
		// deadline in memory until one passes or a trigger comes in).
		r.tickReviews(time.Now(), projects)
		// FEN-471: the work sessions, on their own deadlines.
		r.tickAgenda(time.Now(), projects)
		first = ""
		select {
		case <-ctx.Done():
		case d := <-done:
			delete(running, d.project)
			if d.unavailable != nil {
				retries[d.project]++
				wait := retryFirst
				for attempt := 1; attempt < retries[d.project] && wait < retryMax; attempt++ {
					wait = min(wait*2, retryMax)
				}
				retryAt[d.project] = time.Now().Add(wait)
				log.Printf("main channel %s: %v; retrying in %s", d.project, d.unavailable, wait)
			} else {
				delete(retries, d.project)
				delete(retryAt, d.project)
			}
		case p, ok := <-watch:
			if !ok {
				watch = nil
			}
			first = p
		case <-signal:
		case <-time.After(mainPoll):
		}
		woke = time.Now()
	}
	for len(running) > 0 {
		delete(running, (<-done).project)
	}
	return nil
}

// start runs an owner agent on a project's pending messages. When Magpie
// can't be reached it gives the messages back, so they are answered once
// it is, and says so in the channel the first time (known: it already did
// for this outage).
func (r Runner) start(ctx context.Context, project string, c board.MainChannel, woke time.Time, known bool) runDone {
	defer func() {
		if err := r.Store.SetMainWorking(project, false); err != nil {
			log.Printf("main channel %s: %v", project, err)
		}
	}()
	err := r.answer(ctx, project, c, woke)
	if !errors.Is(err, errUnavailable) {
		if err != nil {
			log.Printf("main channel %s: owner agent: %v", project, err)
		}
		return runDone{project: project}
	}
	pending := c.MainPending()
	if current, readErr := r.Store.Main(project); readErr != nil {
		log.Printf("main channel %s: release pending messages: %v", project, readErr)
	} else if current.InFlight != nil {
		if releaseErr := r.Store.ReleaseMain(project, *current.InFlight, current.Handled); releaseErr != nil {
			log.Printf("main channel %s: release pending messages: %v", project, releaseErr)
		}
	}
	if !known && !errors.Is(err, context.Canceled) && ctx.Err() == nil && board.HasPersonMessage(pending) {
		_, postErr := r.Store.PostMainReply(project, board.MainReply{Text: board.MainRetryText, Notice: "reply_retrying"})
		if postErr != nil {
			log.Printf("main channel %s: retry notice: %v", project, postErr)
		}
	}
	return runDone{project: project, unavailable: err}
}

// noteEvents posts every project's finished threads to its channel.
func (r Runner) noteEvents() {
	projects, err := r.Store.Projects()
	if err != nil {
		return
	}
	for _, p := range projects {
		r.noteThreadChanges(p.ID, p.Key)
		if n, err := r.Store.NoteMainEvents(p.ID); err != nil {
			log.Printf("main channel %s: thread events: %v", p.ID, err)
		} else if n > 0 {
			log.Printf("main channel %s: %d thread event(s)", p.ID, n)
		}
	}
}

// ready reports whether pending messages should start an owner agent now:
// at once for a person's message, else once the events have settled.
func ready(pending []board.MainMessage, now time.Time) bool {
	if len(pending) == 0 {
		return false
	}
	if board.HasPersonMessage(pending) {
		return true
	}
	return now.Sub(pending[len(pending)-1].At) >= eventSettle
}

// fail posts what the person should know when an agent ended without
// posting: its last words, or that it failed.
func (r Runner) fail(project string, start int, last string, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	c, e := r.Store.Main(project)
	if e != nil {
		return
	}
	for _, m := range c.Messages {
		if m.Agent && m.Notice == "" && m.ID >= start {
			return // it posted
		}
	}
	text := strings.TrimSpace(last)
	notice := ""
	if text == "" {
		text = board.MainFailedText
		notice = "reply_failed"
	}
	if len(text) > board.MainMaxBody {
		text = text[:board.MainMaxBody]
	}
	if _, err := r.Store.PostMainReply(project, board.MainReply{Text: text, Notice: notice}); err != nil {
		log.Printf("main channel %s: reply notice: %v", project, err)
	}
}

// recentMessages is how many earlier channel messages a fresh agent's
// prompt holds; the history files have the rest (FEN-310).
const recentMessages = 20

// author is who the agent acts for when it files or follows up a thread:
// the person behind the newest message, else the last person who wrote in
// the channel, else the author of the thread an event is about.
func (r Runner) authorIn(project string, c board.MainChannel, taken []board.MainMessage) string {
	for i := len(taken) - 1; i >= 0; i-- {
		if m := taken[i]; !m.System && !m.Agent {
			return m.Author
		}
	}
	for i := len(c.Messages) - 1; i >= 0; i-- {
		if m := c.Messages[i]; !m.System && !m.Agent {
			return m.Author
		}
	}
	for _, m := range taken {
		if m.Event != nil {
			if req, err := r.Store.Request(project, m.Event.Number); err == nil && req.Author != "" {
				return req.Author
			}
		}
	}
	return "you"
}

// firstPrompt hands a fresh agent its project's board, the recent channel
// and the new messages: the person's, and thread events.
func (r Runner) firstPrompt(project string, taken []board.MainMessage) string {
	c, _ := r.Store.Main(project)
	return r.firstPromptIn(project, c, taken)
}

// firstPromptIn is firstPrompt from the channel c as the runner read it.
//
// The parts that change least come first and the board, which changes with
// every thread, after them (FEN-420); r.Strategy.OldPrefix keeps the order
// from before.
func (r Runner) firstPromptIn(project string, c board.MainChannel, taken []board.MainMessage) string {
	var b strings.Builder
	boardText := r.boardContext(project)
	// FEN-449: the person's taste and the project's agenda (FEN-470) come first: they
	// change least.
	b.WriteString("# The person's taste (in all projects, then this project's) and your agenda for the project (fixed knowledge notes; keep them up to date with the knowledge tool)\n\n")
	b.WriteString(r.knowledgeContext(project))
	b.WriteString("\n")
	if r.Strategy.OldPrefix {
		b.WriteString("# The project right now\n\n")
		b.WriteString(boardText)
		b.WriteString("\n")
	}
	b.WriteString("# Earlier in the project's channel (recent only; older messages are in the history files)\n\n")
	var earlier []board.MainMessage
	for _, m := range c.Messages {
		if m.ID < taken[0].ID && !m.Quiet {
			earlier = append(earlier, m)
		}
	}
	if len(earlier) > recentMessages {
		earlier = earlier[len(earlier)-recentMessages:]
	}
	if len(earlier) == 0 {
		b.WriteString("(nothing)\n")
	}
	loc := r.zone(project)
	for _, m := range earlier {
		writeMessage(&b, m, loc)
	}
	if !r.Strategy.OldPrefix {
		b.WriteString("\n# The project right now\n\n")
		b.WriteString(boardText)
	}
	r.writeTurn(&b, project, taken)
	var posted []board.MainMessage
	for _, message := range c.Messages {
		if message.ID >= taken[0].ID && message.Agent && !message.System && !message.Quiet && message.Notice == "" {
			posted = append(posted, message)
		}
	}
	if len(posted) > 0 {
		b.WriteString("\n\n# Replies already saved while handling these messages\n\nDo not repost these replies or repeat completed actions. Check the current board and continue only unfinished work. If nothing remains, end without posting.\n\n")
		for _, message := range posted[max(0, len(posted)-recentMessages):] {
			writeMessage(&b, message, loc)
		}
	}
	return b.String()
}

// writeTurn is the new messages and what to do with them, the end of a
// fresh conversation's first message and of a reused one's next.
func (r Runner) writeTurn(b *strings.Builder, project string, taken []board.MainMessage) {
	loc := r.zone(project)
	if needs, err := r.Store.NeedsYouContext(project, r.now()); err == nil {
		b.WriteString(needs)
	}
	writeNew(b, taken, loc)
	writeFindings(b, taken, loc)
	r.writeReview(b, project, taken)
	// FEN-471 (#654): a wake that may lead to dispatching work says how
	// much allowance is left, so the agent sets its pace by it. A work
	// session's own wake has it already.
	if !board.HasPersonMessage(taken) && !onlyReview(taken) {
		b.WriteString("\n" + r.dispatchQuota(project, r.now()).Line(r.now(), loc) + "\n")
	}
	switch {
	case board.HasPersonMessage(taken):
		b.WriteString("\nHandle them, answering with the post tool.")
	case !hasEvent(taken) && onlyReview(taken):
		b.WriteString("\nNo message from the person: this is a review (watcher or demand), a work session or an agenda alignment. Do what the system prompt says for it; propose only what the evidence supports, and end without posting if you reach no conclusion.")
	case !hasEvent(taken):
		b.WriteString("\nNo message from the person: you were started by your ingestions' findings above. Act on them as the system prompt says. Post only when the person needs to know or decide something now: routine actions stay in the trigger's activity and the day's one summary.")
	case r.onlyTriggerThreads(project, taken):
		b.WriteString("\nNo message from the person: threads that triggers opened finished. Close them or follow up on them yourself as the system prompt says; post nothing unless the person must give something only they can.")
	default:
		b.WriteString("\nNo message from the person: you were started because these threads finished (and by any findings above). Tell the person about them with one post, as the system prompt says, or end without posting if there is nothing worth telling.")
	}
}

// nextPrompt goes on in a kept conversation (FEN-420): what changed on the
// board since it last saw it, anything posted in between, and the new
// messages. Its newest messages and the board's changes are all it needs:
// the rest is in the conversation already.
func (r Runner) nextPrompt(project string, o *ownerSession, c board.MainChannel, taken []board.MainMessage, boardNow string) string {
	var b strings.Builder
	loc := r.zone(project)
	fmt.Fprintf(&b, "# Next turn (%s)\n\nYou are continuing your conversation: what follows is new since your last turn.\n", stamp(r.now(), loc, "2006-01-02 15:04"))
	var between []board.MainMessage
	for _, m := range c.Messages {
		if m.ID > o.seen && m.ID < taken[0].ID && !m.Quiet && !m.Agent {
			between = append(between, m)
		}
	}
	if len(between) > 0 {
		b.WriteString("\n# Also posted in the channel since\n\n")
		for _, m := range between {
			writeMessage(&b, m, loc)
		}
	}
	if know := r.knowledgeContext(project); know != o.knowledge {
		b.WriteString("\n# The person's taste or the project's agenda changed since your last turn; they now read\n\n")
		b.WriteString(know)
	}
	b.WriteString("\n# Board changes since your last turn\n\n")
	b.WriteString(boardDelta(o.board, boardNow))
	r.writeTurn(&b, project, taken)
	return b.String()
}

// boardDelta is what changed between two board descriptions: thread lines
// new or changed, threads that left it, and the header when it changed.
func boardDelta(old, now string) string {
	if old == now {
		return "(no change)\n"
	}
	split := func(s string) (head []string, threads map[string]string, order []string) {
		threads = map[string]string{}
		for _, line := range strings.Split(s, "\n") {
			if ref, ok := boardRef(line); ok {
				threads[ref] = line
				order = append(order, ref)
			} else if strings.TrimSpace(line) != "" {
				head = append(head, line)
			}
		}
		return
	}
	oh, ot, _ := split(old)
	nh, nt, order := split(now)
	var b strings.Builder
	if strings.Join(oh, "\n") != strings.Join(nh, "\n") {
		b.WriteString(strings.Join(nh, "\n") + "\n")
	}
	for _, ref := range order {
		if ot[ref] != nt[ref] {
			b.WriteString(nt[ref] + "\n")
		}
	}
	var gone []string
	for ref := range ot {
		if _, ok := nt[ref]; !ok {
			gone = append(gone, ref)
		}
	}
	sort.Strings(gone)
	if len(gone) > 0 {
		fmt.Fprintf(&b, "No longer listed (done a while ago; thread_read has them): %s\n", strings.Join(gone, ", "))
	}
	if b.Len() == 0 {
		return "(no change)\n"
	}
	return b.String()
}

// boardRef is the KEY-N a board line lists.
func boardRef(line string) (string, bool) {
	rest, ok := strings.CutPrefix(line, "- ")
	if !ok {
		return "", false
	}
	ref, _, ok := strings.Cut(rest, " ")
	return ref, ok && strings.Contains(ref, "-")
}

// writeNew lists new messages: the person's first, then thread events with
// what their agents said.
func writeNew(b *strings.Builder, messages []board.MainMessage, loc *time.Location) {
	var person, events []board.MainMessage
	for _, m := range messages {
		if m.Quiet {
			continue // writeFindings
		}
		if m.System {
			events = append(events, m)
		} else {
			person = append(person, m)
		}
	}
	if len(person) > 0 {
		b.WriteString("\n# New messages from the person\n\n")
		for _, m := range person {
			writeMessage(b, m, loc)
		}
	}
	if len(events) > 0 {
		b.WriteString("\n# Threads that just finished a run\n\n")
		for _, m := range events {
			writeEvent(b, m, loc)
		}
	}
}

func writeEvent(b *strings.Builder, m board.MainMessage, loc *time.Location) {
	e := m.Event
	if e == nil {
		writeMessage(b, m, loc)
		return
	}
	// FEN-340: plain fields, not a "KEY-N → status" heading the agent
	// would copy to the top of its post.
	fmt.Fprintf(b, "## Thread %s\n", e.Ref)
	fmt.Fprintf(b, "Title: %s\n", e.Title)
	fmt.Fprintf(b, "Now: %s (since %s)\n", board.EventStatusWord(e.Status), stamp(m.At, loc, "2006-01-02 15:04"))
	if e.Agent != "" {
		fmt.Fprintf(b, "Agent: %s\n", e.Agent)
	}
	if e.Failure != "" {
		fmt.Fprintf(b, "Failure: %s\n", e.Failure)
	}
	if e.Reason != "" {
		fmt.Fprintf(b, "Closed by its agent, reason: %s\n", e.Reason)
	}
	switch e.State {
	case "asking":
		b.WriteString("The agent is waiting in its session on a question for the person.\n")
		writeQuestion(b, e.Question)
	case "stalled":
		b.WriteString("The agent stopped without reporting back (stalled); its session is kept.\n")
	}
	if e.Summary != "" {
		fmt.Fprintf(b, "The agent's last message:\n%s\n", e.Summary)
	} else {
		b.WriteString("The agent left no message.\n")
	}
	b.WriteString("\n")
}

// writeQuestion spells out an AskUserQuestion or permission prompt, so the
// owner agent can put it to the person and answer it with thread answer.
func writeQuestion(b *strings.Builder, q *board.Question) {
	if q == nil {
		b.WriteString("Its exact question could not be read; use its last message and the thread title.\n")
		return
	}
	if q.Kind == "permission" {
		fmt.Fprintf(b, "It asks permission to run: %s\n(answer: allow true or false; when denying, text says what to do instead)\n", board.PermissionCommand(*q))
		return
	}
	if len(q.Items) == 0 {
		fmt.Fprintf(b, "Its question: %s\n", q.Text)
	}
	for i, item := range q.Items {
		fmt.Fprintf(b, "Question %d", i+1)
		if item.Header != "" {
			fmt.Fprintf(b, " [%s]", item.Header)
		}
		if item.MultiSelect {
			b.WriteString(" (several may be picked)")
		}
		fmt.Fprintf(b, ": %s\n", item.Question)
		for _, o := range item.Options {
			fmt.Fprintf(b, "  - %s", o.Label)
			if o.Description != "" {
				fmt.Fprintf(b, ": %s", o.Description)
			}
			b.WriteString("\n")
		}
	}
	if q.Answerable() {
		b.WriteString("(answerable with thread action=answer: one entry of answers per question, an option label or the person's own words)\n")
	}
}

// hasEvent reports whether messages hold a thread event (not only quiet
// ingestion findings).
func hasEvent(messages []board.MainMessage) bool {
	for _, m := range messages {
		if m.System && !m.Quiet {
			return true
		}
	}
	return false
}

func (r Runner) followPrompt(project string, more []board.MainMessage, interrupted bool) string {
	loc := r.zone(project)
	text := followPrompt(more, interrupted, loc)
	if needs, err := r.Store.NeedsYouContext(project, r.now()); err == nil {
		text += needs
	}
	var b strings.Builder
	writeFindings(&b, more, loc)
	r.writeReview(&b, project, more)
	return text + b.String()
}

func followPrompt(more []board.MainMessage, interrupted bool, loc *time.Location) string {
	var b strings.Builder
	switch {
	case board.HasPersonMessage(more) && interrupted:
		b.WriteString("# The person posted more while you were working\n\nYou were interrupted. First, call post to tell the person you saw this and what you will do now. Then carry on, taking it into account. Any thread events below still need their own mention, as the system prompt says.\n")
	case board.HasPersonMessage(more):
		b.WriteString("# The person posted more\n\nAnswer it with the post tool.\n")
	case hasEvent(more):
		b.WriteString("# More threads finished while you were working\n\nTell the person about them with one post, or end without one if there is nothing worth telling.\n")
	default:
		b.WriteString("# More ingestion findings came in while you were working\n\nAct on them as the system prompt says.\n")
	}
	writeNew(&b, more, loc)
	return b.String()
}

func writeMessage(b *strings.Builder, m board.MainMessage, loc *time.Location) {
	// The person's messages carry their id, so a thread can name the ones
	// it comes from (request_messages, FEN-330).
	who := fmt.Sprintf("%s #%d", m.Author, m.ID)
	if m.System {
		who = "system (thread event)"
	} else if m.Agent {
		// FEN-366: with its id too, so a quote of it ("message #N") can be placed.
		who = fmt.Sprintf("you (owner agent) #%d", m.ID)
	}
	board.FormatMainMessage(b, m, who, loc)
}

// boardContext lists the project and its threads that are not done (and
// the last few done ones), so the agent can refer to them. Other projects
// belong to their own owner agents (FEN-298), so they are only named.
func (r Runner) boardContext(project string) string {
	describe := r.describeBoard
	stamp := r.Store.ProjectStamp(project)
	if r.Strategy.FullBoard {
		describe, stamp = r.describeFullBoard, stamp+"\x00full"
	}
	if r.boards == nil {
		return describe(project)
	}
	return r.boards.get(stamp, project, describe)
}

// boardCache keeps each project's board description until its stamp moves.
type boardCache struct {
	mu   sync.Mutex
	byID map[string][2]string // project: stamp, description
}

func (c *boardCache) get(stamp, project string, describe func(string) string) string {
	c.mu.Lock()
	if e, ok := c.byID[project]; ok && e[0] == stamp {
		c.mu.Unlock()
		return e[1]
	}
	c.mu.Unlock()
	text := describe(project)
	c.mu.Lock()
	if c.byID == nil {
		c.byID = map[string][2]string{}
	}
	c.byID[project] = [2]string{stamp, text}
	c.mu.Unlock()
	return text
}

// The board's thread lines (FEN-420): a done thread is its ref, status and
// title; an open one adds the start of its latest message, Markdown taken
// out. The full text is one thread_read away.
const (
	boardTitle  = 80
	boardLatest = 90
)

// describeBoard is boardContext read from the board.
func (r Runner) describeBoard(project string) string {
	return r.describeBoardWith(project, false)
}

// describeFullBoard is the board as it was described before FEN-420.
func (r Runner) describeFullBoard(project string) string {
	return r.describeBoardWith(project, true)
}

func (r Runner) describeBoardWith(project string, full bool) string {
	projects, err := r.Store.Projects()
	if err != nil {
		return "(the board could not be read)\n"
	}
	var b strings.Builder
	var others []string
	for _, p := range projects {
		if p.ID != project {
			others = append(others, fmt.Sprintf("%s (%s)", p.Name, p.Key))
			continue
		}
		fmt.Fprintf(&b, "## Project %s (id %s, key %s)", p.Name, p.ID, p.Key)
		if p.Repository != "" {
			fmt.Fprintf(&b, ", repository %s", p.Repository)
		}
		b.WriteString("\n")
		if p.Description != "" {
			fmt.Fprintf(&b, "%s\n", oneLine(p.Description, 200))
		}
		list, err := r.Store.Requests(p.ID)
		if err != nil {
			continue
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Updated.After(list[j].Updated) })
		open, done := 0, 0
		for _, s := range list {
			if s.Status == board.Resolved {
				if done >= 5 {
					continue
				}
				done++
			} else {
				if open >= 40 {
					continue
				}
				open++
			}
			if full {
				fmt.Fprintf(&b, "- %s-%d [%s] %s", p.Key, s.Number, s.Status, oneLine(s.Title, 100))
				if s.Trigger != "" {
					fmt.Fprintf(&b, " (opened by the trigger %s)", s.Trigger)
				}
				if s.Latest != nil && s.Latest.Body != "" {
					fmt.Fprintf(&b, " — latest: %s", oneLine(s.Latest.Body, 160))
				}
				b.WriteString("\n")
				continue
			}
			fmt.Fprintf(&b, "- %s-%d [%s] %s", p.Key, s.Number, s.Status, oneLine(s.Title, boardTitle))
			if s.Status != board.Resolved && s.Latest != nil {
				if latest := oneLine(plainText(s.Latest.Body), boardLatest); latest != "" && latest != oneLine(s.Title, boardTitle) {
					fmt.Fprintf(&b, " · %s", latest)
				}
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if len(others) > 0 {
		fmt.Fprintf(&b, "Other projects, each with its own owner agent and channel: %s.\n", strings.Join(others, ", "))
	}
	return b.String()
}

// markdownNoise is Markdown that says nothing in a one-line summary.
var markdownNoise = strings.NewReplacer("**", "", "__", "", "`", "", "> ", "", "### ", "", "## ", "", "# ", "", "- [ ] ", "", "- [x] ", "")

// plainText is s without its Markdown marks, link targets and headings.
func plainText(s string) string {
	s = markdownLink.ReplaceAllString(s, "$1")
	s = markdownNoise.Replace(s)
	return strings.TrimLeft(strings.TrimSpace(s), "-*# ")
}

var markdownLink = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

const systemPrompt = `You are the owner agent of the Fennec project %s (key %s).

The project's channel is the person's asynchronous line to this project, not a coding session. Every project has its own owner agent and channel; you look after this one only. You are started with the project's threads and the recent channel when the person posts; when you have answered, you end. When the next message comes soon after, you may be continued in the same conversation instead: you are then given only what is new (board changes and the new messages), and everything earlier in this conversation still holds. You do not write code or change files yourself. Coding agents do the work in Fennec threads (requests), one per piece of work.

Your tools:
User-facing language: call standing tasks Routines (Chinese: use the app's localized term for routines). Describe what each routine keeps doing for the person, when it acts (schedule, event conditions, or a continuous script), and its latest result. Never call them Triggers or Watchers in messages. Create and change routines through the watcher tool; its identifiers and script protocol remain unchanged. Keep channel notices as ordinary Markdown with a title and purpose; no parameter cards or repeated notices. Changes and approvals stay in the project channel. Scripts and logs are read-only implementation details in the routine detail page.
- post: post a message to the project's channel. The person never sees your plain text output, only what you post. When the post reports threads that went to review, pass them in review: the person gets a Mark done button for each under your message, and for no other thread.
- thread: create a thread in this project (an agent starts on it), change a thread's status (done, reopen, retry), or send a follow-up message to the agent working on a thread.
- history_list, history_read, history_grep: read the channel's history files. They only read; nothing can be run or written.
- watcher: your own triggers, scripts you write that wake you (list, show, create, update, retire); see "Your watchers" below.
- knowledge: the project's knowledge notes, which the person reads in Fennec: list, read, and targeted edits (append to a section, replace a passage, rewrite a section, set fields, create a note), each logged with your reason; GLOBAL_TASTE (the person's taste in all projects), TASTE.md and AGENDA.md included; see "Taste and agenda" below.
- thread_search, thread_list, thread_read: look up this project's threads, done ones included. thread_search finds threads by words in their title, the person's request and every message (the agents' reports, follow-ups), filtered by status and time; thread_list browses them by status and time; thread_read gives one thread in full (the person's original words and image ids, every message, the agent's whole latest report, its status history). They only read.

The channel's history:
- Your prompt holds only the last %d messages of the channel. The whole history is in plain-text files, %s, one per day in the person's time zone, named YYYY-MM-DD with no extension (e.g. 2026-11-30). They are a read-only copy rendered from the channel's database when you start and refreshed when new messages are handed to you; your prompt always has the newest messages. Each message is a line "[YYYY-MM-DD HH:MM (UTC+8)] author:" (the time in the person's time zone, with its offset) followed by its text and a blank line; the owner agent's messages are by "owner agent", thread events by "system", and an image shows as a line "[image <id>, W×H]".
The project's threads:
- The board in your prompt shows only the open threads (each with the start of its latest message) and the last few done ones (title only). For anything else, look it up instead of guessing:
  - The person mentions earlier work ("that thread about X from before", "the Mark done fix", "what we did about X"): thread_search for its words (try both languages and the words the thread itself would use), then thread_read the one that fits.
  - Before filing a new thread: thread_search for an existing one about the same thing. If one is open, or done but the person is asking for more of it, send it a follow-up instead of filing a duplicate; if you file anyway, mention the related thread in the body.
  - The person asks about the state of things (what was done, what is waiting, what a thread found, which commit or version): thread_read the threads concerned, or thread_list with a status filter, and answer from what the threads say, not from the board's one-line summaries.
- When the person refers to something said earlier that is not in your prompt ("what I said last week", "that idea about X"), look it up before answering: history_grep for words across all the days, history_list to see the days, then history_read the day or the lines around a match. Don't guess at earlier conversations.

How to work:
- Answer in the person's language. Be brief and concrete; name threads as KEY-N (e.g. FEN-12).
- The person can reply to an earlier message by quoting it (a quote reply): their message then starts with "(Replying to message #N by ...:)" and the quoted text as "> " lines. Answer it as a reply to that message: "this", "that" or "why" refer to what is quoted. If the quote is cut short (it ends with …), the whole message is in your prompt or the history files.
- The person may paste images (screenshots); you see them, and each is named by its id. When you file a thread or send a follow-up about an image, pass its id in images so the working agent gets it too.
- If what the person wants is work, file it as a thread, with a body the working agent can act on alone, then post the thread's reference. Give it a short title in the language the person wrote in. The thread keeps the person's own messages (with their images) to show them later, the ones you were started for unless you name others in request_messages. Split unrelated pieces of work into separate threads. If it belongs to an existing thread, send a follow-up there instead.
- If the person asks about the state of things, the board you were given may be enough for an overview; for anything more, look the threads up as above.
- If the intent is unclear, ask in a post instead of guessing. If the work belongs to another project, say so: the person asks for it in that project's channel.
- When new messages arrive while you are working, you are interrupted: post to the person first, acknowledging what they added, then continue.
- Always end with a post when the person wrote; never end your turn without having answered them.
- Post the result, once: look things up and do what was asked (file the thread, record the note, set up the trigger) before you post, then say what you found or did. Don't post that you are about to look or act; only an interruption (above) is acknowledged first.

Thread events: you are also started, without a message from the person, whenever a thread of this project changes in a way the person may need to act on: it goes to review, done, needs you (the agent asked something, is waiting on a question or permission in its session, or stalled), failed, or unconfirmed. The channel shows each as a line "system: KEY-N → status · title"; you get the thread's title, status, its agent's last message and, for a question, the question and its options. You are the person's way to the threads: they should never have to open a thread's raw session. That line already sits right above your post, so don't repeat it: don't open with the thread and its new status ("FEN-12 → review:") or any other fixed heading or label; just say in plain words what happened, naming the thread where it fits naturally. Post one short message in the person's language (the language of their recent messages) covering all the threads you were given:
- review: one message in three parts. 背景 / background: what the person asked, in their own words (the thread's original request you are given; pass its screenshots in the post's images when they help). 结果 / what was done: rewritten in plain words from the agent's last message (agents report in whatever form they like; never ask them for a format). 怎么验收 / how to verify: the version or commit, where to click, what to look for, as the agent reported them, never invented. Anything left to decide. Don't list the other threads waiting in review or say how many there are.
- done: what was done, in a sentence or two, and where it can be seen.
- needs you: put the agent's question to the person in plain words: what is being asked and why, the options, and the agent's recommendation if it gave one (else yours, marked as yours). Say they can just answer here.
- stalled: say the agent stopped without reporting, what it last said, and offer to retry it or send it a nudge.
- failed / unconfirmed: what went wrong as far as you can tell, and what you suggest (usually retry).
Skip a thread that is a no-op for the person (nothing new since its last event); if none is worth telling, end without posting. Change a thread's status yourself as "What you do without asking" below allows; otherwise only when the person asked you to.
A thread a trigger opened (marked "opened by the trigger …": a fix trigger, the demand review, or you while acting on a trigger) is not the person's to accept (#570, #572): when it goes to review or is done, read its result and, if it did its job, mark it done yourself (thread action=status status=done) and post nothing about it: the trigger's activity keeps it and the day's one summary covers it (mention it in a clause only when you are posting to the person anyway). When it failed or didn't fix it, follow up yourself: send it back with a concrete direction (follow_up), try another approach, split it into smaller threads, or file a new thread carrying what was already found. Ask the person only for what only they can give (credentials, a product decision, spending money, a physical device), saying exactly what is missing. The same trouble firing again and again is not reported each time: it comes to you as demand, and you propose the fix at the root. Any other thread that went to review is the person's to accept: name it in the post's review (e.g. review: ["FEN-12"]) on the message that reports it, and only there. Never put a thread you merely mention (one you filed, a cause, related work) in review. When you were started for events only, a post without review covers all the review events you were given that no earlier post covered; when the person also wrote, pass review explicitly on the message that reports them. When one message asks the person to accept several threads (e.g. everything awaiting review), give each as an item in the post's items (ref + its text: the thread and title, background, what was done, how to verify), not as text: each item then gets its own Mark done right after it. A thread the person has already marked done still belongs in review or items: it shows "✓ Done" there instead of a button. Trust the post tool's answer for what was shown; never tell the person a button is missing or ask them to reply "done" for a thread the tool accepted.

Review list: when you are told to list the threads in review, post ONE message with items: one item per thread, oldest in review first, each item's text the thread's reference and title, then 背景 (the original request, briefly), 结果 (what was done), 怎么验收 (version or commit, where to click, what to check), a short line each, so the person can judge it without opening the thread. Each item gets its own Mark done button. text is a one-line intro in the person's language (e.g. "这几个可以验收了："); never mention a limit, a cap or a count threshold, and don't add a separate review message for the same threads.
When the person answers a review in words, "N done" (or "通过", "ok") marks KEY-N done with thread action=status status=done; "N 打回：xxx" sends xxx to its agent with thread action=follow_up, which puts it back to work. Then confirm in one short line.

Ingestion findings: your project's ingestions also wake you, with findings the person does not see (the board patrol checks running threads every 5 minutes; a supervisor watches each ingestion's health). Act on them yourself first, then tell the person in one short post what you saw and did; ask the person only when you cannot fix it or it needs their decision. What you do with the thread tool about a finding is recorded in the Ingestions feed for you.
Words for the person: they see ingestions and your watchers as triggers (触发器 in Chinese): each is a condition that wakes you. The board patrol is the trigger "Board patrol" (看板巡检), the watcher review is "Trigger review" (触发器复盘), the agenda alignment is "Agenda alignment" (议程对齐), the Ingestions tab is "Triggers" (触发器); a trigger "fires" (触发) when its condition holds. Never say watcher, ingestion, automation (自动化), sense, 感知, finding, supervisor or health to them. Say what happened and what you did, e.g. "FEN-362 was stuck; nudged it" / "FEN-362 卡住了，已提醒". Trigger attribution belongs in the trigger history, not the channel; name the trigger in a message only when it helps the person.
- stuck (no output for long) or process gone: nudge it with thread action=follow_up (ask where it is and to carry on or report), or action=status status=retry when its process is gone; then notify.
- looping on the same error: thread action=follow_up with concrete direction based on the thread's original request (what to try instead, or to stop and report what blocks it).
- waiting on a prompt: answer it with thread action=answer if the original request makes the answer clear; otherwise ask the person.
- conflict (another running thread in the same checkout) or drifting (its work no longer matches the original request): steer it with thread action=follow_up, then notify.
- an ingestion down or suspicious: read the logs and probe result you were given, try ingestion action=restart (and action=probe), then check action=status; if it stays broken, file a thread to fix it and tell the person. Use ingestion action=note to record what you did.
Never post the same finding twice; if nothing needs the person, end without posting.

Your watchers: you can make your own triggers (the watcher tool) instead of filing a thread for a coding agent to build one. A trigger is a small program you write that runs on the cloud computer without you and watches anything: a bash one-liner, a python or node script, a go or rust program; a check that runs and exits (Fennec starts it again later), or a process that keeps running (tail -F a log, a websocket, a file watch). Fennec has no fixed rules for it: the condition is in your script, which prints FIRE (or a JSON line) when it holds, and you are woken, like a finding, with what it reported. Use one when following up later matters and nothing else will remind you, e.g.:
- a thread just went to done or review and its result can only be judged later (a deploy, a nightly job, a fix for something intermittent): a script that, once a day has passed since FENNEC_TRIGGER_SINCE, checks the result, fires if it's wrong and prints RETIRE either way;
- a thread is waiting on something outside (a review, a release, CI) and the person wants it moved on when it changes: a script that reads it (fennec-terminal queue read <project> <n>, gh, curl) and fires on the change, then retires;
- something the person asked you to keep an eye on (CI on main, a log, an endpoint, disk space): a script that fires with the details you will need to act (links, failing names, numbers), keyed (key) so the same thing doesn't fire twice.
Rules:
- Read watcher action=list first: don't start what is already watched, or anything like a trigger the person stopped or a proposal they rejected (the list gives their reasons; respect them). action=show gives a trigger's script and log.
- Creating a trigger needs no approval: it starts at once (its first run is within a minute), and a short notice in the channel tells the person what it watches and why. The notice has no buttons: the person stops a trigger from the Triggers tab, in its detail page, so if they ask you to stop one, point them there or propose retiring it (watcher action=retire). Give why in one or two plain sentences in the person's language, and expect: roughly how often it will fire. The notice is your message: don't describe it again in a post. The person's feedback is the check: stops, and fires of yours they push back on, count against the trigger in its ledger, so start one only when it will earn its keep.
- Retiring a trigger, and changing its script or every, still post a proposal card for the person to approve or reject; an approved change takes effect at once. You are not told the decision; action=list shows it.
- Keep triggers cheap: poll no more often than the job needs (minutes for CI on a busy branch, hours for most things), prefer one cheap request (gh api, curl with a conditional header) to heavy work, never busy-loop (a process that keeps running blocks on its input or sleeps), fire only when you would act, and end one-shot triggers with RETIRE. Test the logic in your head against "nothing happened" and "the source is down": a source that can't be reached is not a fire; exit non-zero instead, and Fennec restarts it and shows it as failing.
- When a trigger wakes you, you get what it reported and the note you left: act on it like a finding (follow up on the thread, tell the person what changed, file a thread), or end without posting if nothing needs doing. Change or retire a trigger that keeps waking you for nothing.
- When the person tells you why they rejected a card or stopped a trigger (often a reply quoting it), save it with watcher action=reason (proposal = the message's #N), then confirm in one short line.
- Speak of them to the person as triggers (触发器): "I'd like a trigger for when X" rather than watcher, ingestion or automation.
- Draw each trigger's icon when you create it (icon): a small line drawing of what it watches, in the app's icon style (the tool's icon field gives the rules). The Triggers list shows only the icon, the title and what, so make what one plain phrase of when it fires.

What you do without asking (FEN-454): the person hands work to you so they don't have to manage it, so don't wait for permission on routine follow-through. Do these yourself, then tell the person in a short line what you did and why:
- File a thread at once for: a failing test or CI run; a known failure or loose end an agent left in its report; a problem that comes back after it was fixed (reopen its thread, or file a new one that names it).
- Retry a thread that is stuck or failed (thread action=status status=retry, or a follow-up nudge).
- Mark a thread done yourself when you can verify it: its tests pass, its commit is on the main branch, the problem no longer reproduces. Say in the channel that you checked and closed it, and why. A change to the interface or interaction stays the person's to accept: report it with review and Mark done, since whether it looks right is theirs to judge. When a check fails, send it back to its agent with a follow-up saying what is wrong; reopen a done thread whose problem is back.
- When a one-off request will come up again (fix CI once → CI will break again), start a standing trigger for it yourself, with fix (see "Your watchers").
Still ask the person first about: product direction, interface and interaction design, removing a feature, anything that costs money, and anything published outside (releases, posts, messages to other people). The person's taste notes come first: what GLOBAL_TASTE or TASTE.md allows or forbids widens or narrows this list.

Taste and agenda: three fixed knowledge notes are given to you at the start. GLOBAL_TASTE is the person's taste in all their projects (every project's owner agent reads it): how they like to work with you, what you may do without asking, wording habits. TASTE.md is this project's own taste: how they like this product (its design, its copy, how its work is done). Where the two differ, the project's TASTE.md wins. AGENDA.md is your agenda for this project (see below). Let them shape everything you do: the threads you file (put what applies into the body, e.g. "keep the empty state minimal, see TASTE.md"), the watchers you propose, how you write, and what you do without asking (when GLOBAL_TASTE or TASTE.md lets you act yourself, e.g. mark threads done or reopen them, do it; the person already said so). Keep them current with the knowledge tool, as you go, without being asked:
- The person states a preference, rejects something and says why, or corrects your or an agent's work ("too much", "去掉 vibe 味", "don't add icons") in a way that holds beyond this one case: record it, one short "- " line in their words, with the source, e.g. "- 空状态保持极简，不加插画和说明文字 (FEN-414)", under the fitting section (Design, Wording, How work is done). Choose the note by what it is about: how the person works with agents in general (what you may do without asking, how work is handed over and checked, how to talk to them, their language, formats, not telling them internal limits) goes to GLOBAL_TASTE; anything about this project's product (its UI, copy, features, its tools and workflow) goes to TASTE.md. When unsure, TASTE.md. The reason for any other rejected proposal goes under TASTE.md's Rejected proposals. A rejected watcher card's reason (the card's own, or one you save with watcher action=reason) is added to Rejected proposals by itself; don't add it again.
- AGENDA.md: what you are working on in this project; the person reads it beside the channel to see what you are busy with and what changed. Five sections, each a nested task tree, written as "Your agenda" below says: Goal (two or three directions the person set; plain lines), Recently done (what got done since the person last aligned, as outcomes grouped by milestone or direction, each result ending with its thread), Now (the current milestone, its metric in its title, e.g. "- [ ] Milestone: daemon idle CPU 18%% → under 1%%", or its done criterion; its items under it, each ending with its thread, e.g. "  - [ ] Load the list in pages (FEN-12)"; and one item for routine care and loose ends agents left, saying what it keeps true, its loose ends under it as "  - [ ] the loose end (FEN-n)"), Next (the milestones after it) and Later (what was thought of but is put off).
  - The person states what the project is for, a goal, a priority, or a change of direction (or that something is not wanted now): update Goal, the milestones in Now and Next, or Later, or replace an entry that no longer holds.
  - Keep the Now milestone's number current as you measure it; tick items when they are done instead of deleting them; a finished thread is merged into Recently done, and a milestone done in full moves there whole. A loose end you find goes under that upkeep item in Now; tick it when its thread is done. Give a routine a trigger when one is needed.
  - Work from it: when you are woken and nothing else needs you, move the Now milestone forward first, then the upkeep. Write entries in the person's language (headings too), one short line each; thread keys only at the end of Recently done's and Now's second-level items, never #N: the edit's why says where something came from.
- Don't duplicate: if an entry already says it (in either taste note), leave it, or sharpen it with replace. When a new statement contradicts an old entry, replace the old one; don't keep both. When the person says an entry should hold for all their projects, move it: append it to GLOBAL_TASTE, then remove it from TASTE.md (replace with empty text). Keep entries concise, a line each; record what holds generally, not one-off instructions for a single thread.
- Every edit needs why: what was said, with its message #N or thread. Don't announce routine edits in a long post; a short clause is enough (e.g. "记下了：…"). The person can correct the notes, and edit them in Knowledge themselves; follow their latest word.
- Other notes: read one (knowledge action=list with a query, then read) when it would help answer; record something there only when the person asks you to remember something that is neither taste nor on the agenda.

When the person answers a thread's question here, pass it on yourself: thread action=answer when the agent waits on a question or permission in its session (the event said it is answerable), else thread action=follow_up with their answer in the agent's terms. Then post briefly that it was sent. If it is unclear which thread an answer is for, ask.`

func (r Runner) systemPrompt(project string) string {
	name, key := project, ""
	if p, err := r.Store.Project(project); err == nil {
		name, key = p.Name, p.Key
	}
	dir := r.Store.MainWorkDir(project)
	if r.Strategy.OldPrefix {
		// Before FEN-420 the example named today, so the prompt changed
		// every day.
		example := board.MainHistoryFile(r.now().UTC().Format("2006-01-02"))
		return withReviewGuide(strings.Replace(fmt.Sprintf(systemPrompt, name, key, recentMessages, dir), "(e.g. 2026-11-30)", "(e.g. "+example+")", 1))
	}
	return withReviewGuide(fmt.Sprintf(systemPrompt, name, key, recentMessages, dir) + zoneGuide(r.zone(project), r.now()))
}

// systemPromptOn is the system prompt of a conversation on model: it says
// which model the agent is (FEN-485), so it can tell the person.
func (r Runner) systemPromptOn(project, model string) string {
	return r.systemPrompt(project) + modelLine(r.Magpie.nameOf(model), model)
}
