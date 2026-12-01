package owneragent

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"fennec/internal/board"
)

// Runner starts owner agents for the main channel. It runs in the cloud
// computer's queue service, next to the scheduler.
type Runner struct {
	Store board.Store
	// Terminal is fennec-terminal, which serves the agent's tools
	// (`owner-mcp`).
	Terminal string
	// Command builds the agent's process; queuescheduler.AgentCommand.
	Command func(ctx context.Context, home, agent string, args []string) (*exec.Cmd, error)
}

// MaxRun ends an owner agent that is still going after this long.
var MaxRun = 30 * time.Minute

// interruptWait is how long an interrupted turn may take to end.
const interruptWait = 15 * time.Second

// mainPoll is how often the runner looks for posts written by another
// process (the board API); its own writes wake it at once.
const mainPoll = time.Second

// eventSettle is how long thread events wait for more before an owner agent
// starts on them alone, so threads that finish together get one answer
// (FEN-312). A person's message never waits.
var eventSettle = 3 * time.Second

// eventRescan is how often thread events are looked for without a change.
const eventRescan = 10 * time.Second

// Run answers every project's channel until ctx ends: each project has its
// own owner agent (FEN-298), and the projects' agents run side by side.
func (r Runner) Run(ctx context.Context) {
	if moved, err := r.Store.MigrateMain(); err != nil {
		log.Printf("main channel: migrate: %v", err)
	} else if moved != "" {
		log.Printf("main channel: moved the board-wide channel to project %s", moved)
	}
	// An agent of an earlier service run is gone with it.
	projects, _ := r.Store.MainProjects()
	for _, p := range projects {
		if err := r.Store.SetMainWorking(p, false); err != nil {
			log.Printf("main channel %s: %v", p, err)
		}
		// Stores the messages of channels from before the daily records
		// (FEN-310), and whatever an earlier failure left out.
		if err := r.Store.ImportMainArchive(p); err != nil {
			log.Printf("main channel %s: message records: %v", p, err)
		}
	}
	running := map[string]bool{}
	done := make(chan string)
	stamp, scanned := "", time.Time{}
	for ctx.Err() == nil {
		signal := board.MainChanged()
		// Also every eventRescan: an asking run's event may be waiting for
		// its question without any board change to wake us.
		if now := r.Store.ChangeStamp(); now != stamp || now == "" || time.Since(scanned) >= eventRescan {
			stamp, scanned = now, time.Now()
			r.noteEvents()
		}
		projects, err := r.Store.MainProjects()
		if err != nil {
			log.Printf("main channel: %v", err)
		}
		for _, p := range projects {
			if running[p] {
				continue
			}
			if c, err := r.Store.Main(p); err != nil || !ready(c.MainPending(), time.Now()) {
				continue
			}
			running[p] = true
			go func(p string) {
				if err := r.session(ctx, p); err != nil {
					log.Printf("main channel %s: owner agent: %v", p, err)
				}
				done <- p
			}(p)
		}
		select {
		case <-ctx.Done():
		case p := <-done:
			delete(running, p)
		case <-signal:
		case <-time.After(mainPoll):
		}
	}
	for len(running) > 0 {
		delete(running, <-done)
	}
}

// noteEvents posts every project's finished threads to its channel.
func (r Runner) noteEvents() {
	projects, err := r.Store.Projects()
	if err != nil {
		return
	}
	for _, p := range projects {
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

type event struct {
	kind   string // "result", "exit"
	result string
	err    error
}

// session runs one fresh owner agent for a project until it has answered
// everything the person posted in its channel.
func (r Runner) session(parent context.Context, project string) error {
	taken, err := r.Store.TakeMain(project)
	if err != nil || len(taken) == 0 {
		return err
	}
	defer func() {
		if err := r.Store.SetMainWorking(project, false); err != nil {
			log.Printf("main channel %s: %v", project, err)
		}
	}()
	before, _ := r.Store.Main(project)
	start := before.Next
	ctx, cancel := context.WithTimeout(parent, MaxRun)
	defer cancel()

	author := r.author(project, taken)
	person := board.HasPersonMessage(taken)
	// The agent works where its channel's history is provisioned as daily
	// text files (FEN-310), so ls, grep and cat reach them directly. They
	// are rendered from the message records now, and again whenever new
	// messages are handed to it.
	dir := r.Store.MainWorkDir(project)
	provision := func() {
		p, err := r.Store.ProvisionMainHistory(project, dir)
		if err != nil {
			log.Printf("main channel %s: history files: %v", project, err)
			return
		}
		log.Printf("main channel %s: history files: %d days, %d written, %d removed in %s", project, p.Days, p.Written, p.Removed, p.Took.Round(time.Microsecond))
	}
	provision()
	mcp, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{serverName: map[string]any{
		"type": "stdio", "command": r.Terminal, "args": []string{"owner-mcp"},
		"env": map[string]string{"FENNEC_MAIN_AUTHOR": author, "FENNEC_MAIN_HOME": r.Store.Home, "FENNEC_MAIN_PROJECT": project},
	}}})
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--no-session-persistence", "--tools", strings.Join(readTools, ","), "--strict-mcp-config", "--mcp-config", string(mcp),
		"--allowedTools", strings.Join(allowedTools(), ","),
		"--permission-mode", "dontAsk", "--append-system-prompt", r.systemPrompt(project)}
	cmd, err := r.Command(ctx, r.Store.Home, "claude", args)
	if err != nil {
		r.fail(project, start, "", err)
		return err
	}
	cmd.Dir = dir
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	cmd.Stderr = &limited{w: &stderr, n: 4 << 10}
	if err := cmd.Start(); err != nil {
		r.fail(project, start, "", err)
		return err
	}
	events := make(chan event, 16)
	go read(stdout, events, cmd)
	send := func(v any) error {
		b, _ := json.Marshal(v)
		_, err := stdin.Write(append(b, '\n'))
		return err
	}
	first := true
	user := func(text string, messages []board.MainMessage) error {
		if !first {
			provision()
		}
		first = false
		return send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": r.content(text, messages)}})
	}
	if err := user(r.firstPrompt(project, taken), taken); err != nil {
		stdin.Close()
		for range events {
		}
		r.fail(project, start, "", err)
		return err
	}
	busy, last := true, ""
	check := time.NewTicker(300 * time.Millisecond)
	defer check.Stop()
	finish := func(e event) error {
		if e.err != nil && stderr.Len() > 0 {
			e.err = fmt.Errorf("%w: %s", e.err, strings.TrimSpace(stderr.String()))
		}
		if person || e.err != nil {
			r.fail(project, start, last, e.err)
		}
		return e.err
	}
	for {
		select {
		case e := <-events:
			if e.kind == "exit" {
				return finish(e)
			}
			busy, last = false, e.result
		case <-check.C:
		}
		c, err := r.Store.Main(project)
		if err != nil {
			continue
		}
		pending := c.MainPending()
		if busy && len(pending) > 0 && !board.HasPersonMessage(pending) {
			// Thread events don't interrupt: they wait for the turn to end
			// and then go in as the next message, so one answer is never
			// cut in two.
			continue
		}
		if len(pending) == 0 {
			if !busy {
				// Everything answered: this agent's job is over. The next
				// message starts a fresh one.
				stdin.Close()
				for e := range events {
					if e.kind == "exit" {
						return finish(e)
					}
				}
				return nil
			}
			continue
		}
		more, err := r.Store.TakeMain(project)
		if err != nil || len(more) == 0 {
			continue
		}
		if busy {
			// The person added to what they said: stop the agent's turn and
			// hand it the new messages.
			send(map[string]any{"type": "control_request", "request_id": fmt.Sprintf("interrupt-%d", more[0].ID), "request": map[string]any{"subtype": "interrupt"}})
			timeout := time.After(interruptWait)
		wait:
			for {
				select {
				case e := <-events:
					if e.kind == "exit" {
						return finish(e)
					}
					break wait
				case <-timeout:
					break wait
				}
			}
		}
		person = person || board.HasPersonMessage(more)
		if err := user(followPrompt(more, busy), more); err != nil {
			continue
		}
		busy = true
	}
}

// fail posts what the person should know when an agent ended without a
// reply: its last words, or that it failed.
func (r Runner) fail(project string, start int, last string, err error) {
	c, e := r.Store.Main(project)
	if e != nil {
		return
	}
	for _, m := range c.Messages {
		if m.Agent && m.ID >= start {
			return // it replied
		}
	}
	text := strings.TrimSpace(last)
	if text == "" {
		text = "The owner agent stopped without replying."
		if err != nil {
			text = "The owner agent could not answer: " + err.Error()
		}
	}
	if len(text) > board.MainMaxBody {
		text = text[:board.MainMaxBody]
	}
	r.Store.PostMain(project, "owner", text, true)
}

func read(stdout io.Reader, events chan<- event, cmd *exec.Cmd) {
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64<<10), 32<<20)
	for sc.Scan() {
		var m struct {
			Type   string `json:"type"`
			Result string `json:"result"`
		}
		if json.Unmarshal(sc.Bytes(), &m) == nil && m.Type == "result" {
			events <- event{kind: "result", result: m.Result}
		}
	}
	events <- event{kind: "exit", err: cmd.Wait()}
	close(events)
}

type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

// recentMessages is how many earlier channel messages a fresh agent's
// prompt holds; the history files have the rest (FEN-310).
const recentMessages = 20

// author is who the agent acts for when it files or follows up a thread:
// the person behind the newest message, else the last person who wrote in
// the channel, else the author of the thread an event is about.
func (r Runner) author(project string, taken []board.MainMessage) string {
	for i := len(taken) - 1; i >= 0; i-- {
		if m := taken[i]; !m.System && !m.Agent {
			return m.Author
		}
	}
	c, _ := r.Store.Main(project)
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
	var b strings.Builder
	b.WriteString("# The project right now\n\n")
	b.WriteString(r.boardContext(project))
	b.WriteString("\n# Earlier in the project's channel (recent only; older messages are in the history files)\n\n")
	c, _ := r.Store.Main(project)
	var earlier []board.MainMessage
	for _, m := range c.Messages {
		if m.ID < taken[0].ID {
			earlier = append(earlier, m)
		}
	}
	if len(earlier) > recentMessages {
		earlier = earlier[len(earlier)-recentMessages:]
	}
	if len(earlier) == 0 {
		b.WriteString("(nothing)\n")
	}
	for _, m := range earlier {
		writeMessage(&b, m)
	}
	writeNew(&b, taken)
	if board.HasPersonMessage(taken) {
		b.WriteString("\nHandle them, answering with the reply tool.")
	} else {
		b.WriteString("\nNo message from the person: you were started because these threads finished. Tell the person about them with one reply, as the system prompt says, or end without a reply if there is nothing worth telling.")
	}
	return b.String()
}

// writeNew lists new messages: the person's first, then thread events with
// what their agents said.
func writeNew(b *strings.Builder, messages []board.MainMessage) {
	var person, events []board.MainMessage
	for _, m := range messages {
		if m.System {
			events = append(events, m)
		} else {
			person = append(person, m)
		}
	}
	if len(person) > 0 {
		b.WriteString("\n# New messages from the person\n\n")
		for _, m := range person {
			writeMessage(b, m)
		}
	}
	if len(events) > 0 {
		b.WriteString("\n# Threads that just finished a run\n\n")
		for _, m := range events {
			writeEvent(b, m)
		}
	}
}

func writeEvent(b *strings.Builder, m board.MainMessage) {
	e := m.Event
	if e == nil {
		writeMessage(b, m)
		return
	}
	fmt.Fprintf(b, "## %s → %s (%s)\n", e.Ref, board.EventStatusWord(e.Status), m.At.Format("2006-01-02 15:04 UTC"))
	fmt.Fprintf(b, "Title: %s\n", e.Title)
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

func followPrompt(more []board.MainMessage, interrupted bool) string {
	var b strings.Builder
	switch {
	case board.HasPersonMessage(more) && interrupted:
		b.WriteString("# The person posted more while you were working\n\nYou were interrupted. First, call reply to tell the person you saw this and what you will do now. Then carry on, taking it into account. Any thread events below still need their own mention, as the system prompt says.\n")
	case board.HasPersonMessage(more):
		b.WriteString("# The person posted more\n\nAnswer it with the reply tool.\n")
	default:
		b.WriteString("# More threads finished while you were working\n\nTell the person about them with one reply, or end without one if there is nothing worth telling.\n")
	}
	writeNew(&b, more)
	return b.String()
}

func writeMessage(b *strings.Builder, m board.MainMessage) {
	who := m.Author
	if m.System {
		who = "system (thread event)"
	} else if m.Agent {
		who = "you (owner agent)"
	}
	board.FormatMainMessage(b, m, who)
}

// readTools are the built-in tools the owner agent has besides reply and
// thread (FEN-310): enough to look through its channel's history files.
var readTools = []string{"Bash", "Read", "Grep", "Glob"}

// readCommands are the shell commands it may run. The agent runs in
// dontAsk mode: anything not allowed here is refused rather than asked
// about, so it can't write files (no redirects, no rm, no touch), and Claude
// Code only lets these commands, and Read, Grep and Glob, read inside its
// working directory, the channel's history.
var readCommands = []string{"ls", "cat", "grep", "rg", "head", "tail", "wc"}

func allowedTools() []string {
	out := []string{"mcp__" + serverName + "__reply", "mcp__" + serverName + "__thread"}
	for _, c := range readCommands {
		out = append(out, "Bash("+c+":*)")
	}
	return out
}

// maxImageBytes and maxImageSide are what the model accepts per image.
const (
	maxImageBytes = 5 << 20
	maxImageSide  = 8000
)

// content is a user message for the agent: text, then the images of the
// person's new messages (FEN-294), so the agent sees them. An image it
// can't be shown is named in the text instead.
func (r Runner) content(text string, messages []board.MainMessage) any {
	var blocks []map[string]any
	var notes []string
	for _, m := range messages {
		for _, a := range m.Attachments {
			data, err := os.ReadFile(r.Store.AttachmentPath(a))
			switch {
			case err != nil:
				notes = append(notes, fmt.Sprintf("image %s could not be read here", a.ID))
			case len(data) > maxImageBytes || a.Width > maxImageSide || a.Height > maxImageSide:
				notes = append(notes, fmt.Sprintf("image %s is too large to show you", a.ID))
			default:
				blocks = append(blocks,
					map[string]any{"type": "text", "text": fmt.Sprintf("image %s:", a.ID)},
					map[string]any{"type": "image", "source": map[string]any{
						"type": "base64", "media_type": a.MediaType, "data": base64.StdEncoding.EncodeToString(data),
					}})
			}
		}
	}
	if len(blocks) == 0 && len(notes) == 0 {
		return text
	}
	if len(notes) > 0 {
		text += "\n\n(" + strings.Join(notes, "; ") + ")"
	}
	return append([]map[string]any{{"type": "text", "text": text}}, blocks...)
}

// boardContext lists the project and its threads that are not done (and
// the last few done ones), so the agent can refer to them. Other projects
// belong to their own owner agents (FEN-298), so they are only named.
func (r Runner) boardContext(project string) string {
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
		if len(p.Tags) > 0 {
			ids := make([]string, 0, len(p.Tags))
			for _, t := range p.Tags {
				ids = append(ids, t.ID)
			}
			fmt.Fprintf(&b, "Tags: %s\n", strings.Join(ids, ", "))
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
			fmt.Fprintf(&b, "- %s-%d [%s] %s", p.Key, s.Number, s.Status, oneLine(s.Title, 100))
			if s.Latest != nil && s.Latest.Body != "" {
				fmt.Fprintf(&b, " — latest: %s", oneLine(s.Latest.Body, 160))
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

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

const systemPrompt = `You are the owner agent of the Fennec project %s (key %s).

The project's channel is the person's asynchronous line to this project, not a coding session. Every project has its own owner agent and channel; you look after this one only. Each time the person posts, a fresh owner agent (you) is started with the project's threads and the recent channel; when you have answered, you end, and the next message starts a new one. You do not write code or change files yourself. Coding agents do the work in Fennec threads (requests), one per piece of work.

Your tools:
- reply: post to the person in the project's channel. The person never sees your plain text output, only what you post with reply.
- thread: create a thread in this project (an agent starts on it), change a thread's status (done, reopen, retry), or send a follow-up message to the agent working on a thread.
- Bash (only ls, cat, grep, rg, head, tail, wc), Read, Grep and Glob: read the channel's history files. Nothing else can be run, and nothing can be written.

The channel's history:
- Your prompt holds only the last %d messages of the channel. The whole history is in plain-text files in your working directory, %s, one per UTC day, named YYYY-MM-DD with no extension (e.g. %s). They are a read-only copy rendered from the channel's database when you start and refreshed when new messages are handed to you; your prompt always has the newest messages. Each message is a line "[YYYY-MM-DD HH:MM UTC] author:" followed by its text and a blank line; the owner agent's messages are by "owner agent", thread events by "system", and an image shows as a line "[image <id>, W×H]".
- When the person refers to something said earlier that is not in your prompt ("what I said last week", "that idea about X"), look it up before answering: ls to see the days, grep -n -i (or rg) for words across all of them (grep -n -i word *), then cat or Read the day or the lines around a match. Don't guess at earlier conversations.

How to work:
- Answer in the person's language. Be brief and concrete; name threads as KEY-N (e.g. FEN-12).
- The person may paste images (screenshots); you see them, and each is named by its id. When you file a thread or send a follow-up about an image, pass its id in images so the working agent gets it too.
- If what the person wants is work, file it as a thread, with a body the working agent can act on alone, then reply with the thread's reference. Split unrelated pieces of work into separate threads. If it belongs to an existing thread, send a follow-up there instead.
- If the person asks about the state of things, answer from the board you were given.
- If the intent is unclear, ask in a reply instead of guessing. If the work belongs to another project, say so: the person asks for it in that project's channel.
- When new messages arrive while you are working, you are interrupted: reply to the person first, acknowledging what they added, then continue.
- Always end with a reply when the person wrote; never end your turn without having answered them.

Thread events: you are also started, without a message from the person, whenever a thread of this project changes in a way the person may need to act on: it goes to review, done, needs you (the agent asked something, is waiting on a question or permission in its session, or stalled), failed, or unconfirmed. The channel shows each as a line "system: KEY-N → status · title"; you get the thread's title, status, its agent's last message and, for a question, the question and its options. You are the person's way to the threads: they should never have to open a thread's raw session. Post one short reply in the person's language (the language of their recent messages) covering all the threads you were given:
- review / done: what was done, in a sentence or two; where to verify it (the commit, the version or build that was installed, the link), as the agent reported them, never invented; anything left to decide.
- needs you: put the agent's question to the person in plain words: what is being asked and why, the options, and the agent's recommendation if it gave one (else yours, marked as yours). Say they can just answer here.
- stalled: say the agent stopped without reporting, what it last said, and offer to retry it or send it a nudge.
- failed / unconfirmed: what went wrong as far as you can tell, and what you suggest (usually retry).
Skip a thread that is a no-op for the person (nothing new since its last event); if none is worth telling, end without a reply. Don't change a thread's status yourself unless the person asked you to.

When the person answers a thread's question here, pass it on yourself: thread action=answer when the agent waits on a question or permission in its session (the event said it is answerable), else thread action=follow_up with their answer in the agent's terms. Then reply briefly that it was sent. If it is unclear which thread an answer is for, ask.`

func (r Runner) systemPrompt(project string) string {
	name, key := project, ""
	if p, err := r.Store.Project(project); err == nil {
		name, key = p.Name, p.Key
	}
	dir := r.Store.MainWorkDir(project)
	example := board.MainHistoryFile(time.Now().UTC().Format("2006-01-02"))
	return fmt.Sprintf(systemPrompt, name, key, recentMessages, dir, example)
}
