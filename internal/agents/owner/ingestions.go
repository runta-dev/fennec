package owner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"time"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

// Ingestions (FEN-334): the owner agent is woken by its project's
// ingestions too. A finding (a stuck or looping thread, an ingestion that is
// down) arrives as a quiet message: the agent acts on it directly (nudge,
// retry, steer, restart), what it did is recorded in the Ingestions feed,
// and the person is told only what they need to know.

// ReviewCap is how many threads may wait in review before the owner agent
// lists them all for the person (and again each time one more arrives while
// at or above it). Creating threads is never blocked by it.
// 3 since 2026-12-01 (was 5): a list of 5 needs scrolling to read.
var ReviewCap = 3

// IngestionControl is the supervisor, as the owner agent's tool uses it.
type IngestionControl interface {
	Status(project string) []ingestion.Status
	Restart(ctx context.Context, key string) error
	ProbeNow(ctx context.Context, key string) (ingestion.Probe, error)
}

var ingestionTool = map[string]any{
	"name": "ingestion",
	"description": "This project's ingestions (sources that wake you, such as the board patrol) and their health. " +
		"action=status lists them: health, why, last run, probe result and recent logs. " +
		"action=restart kills a run in progress and runs it again now (needs name). " +
		"action=probe checks its dependencies now (needs name). " +
		"action=note records what you did in the Ingestions feed the person can look at (needs text; ref when it is about a thread). " +
		"What you do with the thread tool about a finding is recorded for you; note the rest, e.g. \"board-patrol down → restarted\". " +
		"action=outcomes shows a watcher's logic versions and what its actions led to, each with its context (needs name). " +
		"action=resume turns a paused or down-weighted watcher back on with full weight, when the person asks (needs name). " +
		"action=lesson writes what a watcher review learned to the project's knowledge (needs name, text, evidence; version when it is about one).",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action":   map[string]any{"type": "string", "enum": []string{"status", "restart", "probe", "note", "outcomes", "lesson", "resume"}},
			"name":     map[string]any{"type": "string", "description": "restart, probe: the ingestion, e.g. board-patrol."},
			"text":     map[string]any{"type": "string", "description": "note: one line, e.g. \"FEN-318 stuck 25 min → retried\"."},
			"ref":      map[string]any{"type": "string", "description": "note: the thread it is about, e.g. FEN-318."},
			"evidence": map[string]any{"type": "string", "description": "lesson: the outcomes it rests on, with numbers, e.g. \"6 of the last 8 nudges interrupted a running build\"."},
			"version":  map[string]any{"type": "integer", "description": "lesson: the logic version it is about."},
		},
		"required":             []string{"action"},
		"additionalProperties": false,
	},
}

// findingsOf maps the threads the quiet wakes are about to their finding.
func findingsOf(messages []board.MainMessage) map[int]board.OwnerWake {
	out := map[int]board.OwnerWake{}
	for _, m := range messages {
		if m.Quiet && m.Wake != nil && m.Wake.Number > 0 {
			out[m.Wake.Number] = *m.Wake
		}
	}
	return out
}

// watchersOf adds to names the ingestions whose quiet wakes are among
// messages; ok is false when anything else is (the person, a thread
// event), so the run is not a watcher's alone (FEN-410).
func watchersOf(names []string, messages []board.MainMessage) ([]string, bool) {
	for _, m := range messages {
		if !m.Quiet || m.Event != nil {
			return nil, false
		}
		if m.Wake != nil && m.Wake.Ingestion != "" && !slices.Contains(names, m.Wake.Ingestion) {
			names = append(names, m.Wake.Ingestion)
		}
	}
	return names, len(names) > 0
}

// inAgendaWake reports whether this run was woken by Work progress (agenda).
func (t Tools) inAgendaWake() bool {
	if t.Wakes != nil {
		for _, w := range *t.Wakes {
			if w.Kind == "agenda" || w.Ingestion == board.AgendaName {
				return true
			}
		}
	}
	return t.Watchers != nil && slices.Contains(*t.Watchers, board.AgendaName)
}

// recordAgendaAction records an action taken during a Work progress wake in
// its routine activity feed (FEN-642).
func (t Tools) recordAgendaAction(ref string, number int, verb, code, detail, text string) {
	if _, err := t.Store.AddIngestionEvent(t.Project, board.IngestionEvent{
		Ingestion: board.AgendaName, Kind: board.IngestionAction,
		Ref: ref, Number: number, Text: text, Code: code, Verb: verb, Detail: detail,
	}); err != nil {
		log.Printf("main channel %s: agenda action event: %v", t.Project, err)
	}
}

// noteAction records in the Ingestions feed what the agent did about a
// thread it was woken for, e.g. "FEN-318 stuck 12 min → nudged".
func (t Tools) noteAction(n int, ref, verb, code, detail string) {
	w, ok := t.Findings[n]
	if !ok {
		return
	}
	t.Credit.give(w.Ingestion)
	// FEN-442: what this action leads to is judged later (the patrol
	// looks at the session after it).
	if code == "follow_up" || code == "retry" || code == "answer" {
		title := ""
		if req, err := t.Store.Request(t.Project, n); err == nil {
			title = req.Title
		}
		version := w.Version
		if version == 0 {
			version = 1
		}
		if _, err := t.Store.AddWatcherOutcome(t.Project, board.WatcherOutcome{Watcher: w.Ingestion, Version: version, Ref: ref, Number: n,
			Kind: w.Kind, Verb: code, Title: title, Gap: w.Minutes, Running: w.Running}); err != nil {
			log.Printf("main channel %s: watcher outcome: %v", t.Project, err)
		}
	}
	if code == "follow_up" {
		t.Credit.trigger(board.WatcherTrigger{Kind: "thread_nudged", Watcher: w.Ingestion, Ref: ref, Text: ref + " " + w.Finding + " → nudged"})
	}
	if _, err := t.Store.AddIngestionEvent(t.Project, board.IngestionEvent{Ingestion: "owner-agent", Kind: board.IngestionAction,
		Ref: ref, Number: n, Text: w.Ref + " " + w.Finding + " → " + verb, Code: w.Kind, Minutes: w.Minutes, Count: w.Count, Other: w.Other,
		Verb: code, Detail: detail}); err != nil {
		log.Printf("main channel %s: ingestion event: %v", t.Project, err)
	}
}

func (t Tools) ingestion(raw json.RawMessage) (string, error) {
	var in struct {
		Action, Name, Text, Ref, Evidence string
		Version                           int
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", errors.New("invalid arguments")
	}
	name := strings.TrimSpace(in.Name)
	switch in.Action {
	case "status":
		var list []ingestion.Status
		if t.Ingestions != nil {
			list = t.Ingestions.Status(t.Project)
		} else if f, err := t.Store.Ingestions(t.Project); err == nil {
			list = f.Ingestions
		}
		if len(list) == 0 {
			return "This project has no ingestions.", nil
		}
		var b strings.Builder
		loc := t.zone()
		for _, st := range list {
			writeStatus(&b, st, 12, loc)
		}
		if book, err := t.Store.WatcherBook(t.Project); err == nil {
			writeLedger(&b, book, list, time.Now())
		}
		return b.String(), nil
	case "restart", "probe":
		if t.Ingestions == nil {
			return "", errors.New("the ingestion supervisor is not running here")
		}
		if name == "" {
			return "", errors.New(in.Action + " needs name")
		}
		key := t.Project + "/" + name
		t.Credit.give(name)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if in.Action == "restart" {
			if err := t.Ingestions.Restart(ctx, key); err != nil {
				return "", err
			}
			return fmt.Sprintf("Restarted %s: a new run started now. Check action=status in a moment.", name), nil
		}
		p, err := t.Ingestions.ProbeNow(ctx, key)
		if err != nil {
			return "", err
		}
		if p.OK {
			return fmt.Sprintf("%s's dependencies are reachable.", name), nil
		}
		return fmt.Sprintf("%s's probe failed: %s", name, p.Error), nil
	case "note":
		text := strings.TrimSpace(in.Text)
		if text == "" {
			return "", errors.New("note needs text")
		}
		e := board.IngestionEvent{Ingestion: "owner-agent", Kind: board.IngestionAction, Text: text, Verb: "note", Detail: text}
		if ref := strings.TrimSpace(in.Ref); ref != "" {
			_, n, err := t.find(ref)
			if err != nil {
				return "", err
			}
			e.Ref, e.Number = ref, n
		}
		if _, err := t.Store.AddIngestionEvent(t.Project, e); err != nil {
			return "", err
		}
		return "Noted in the Ingestions feed.", nil
	case "outcomes":
		if name == "" {
			return "", errors.New("outcomes needs name")
		}
		return t.outcomes(name)
	case "resume":
		// FEN-442: a paused or down-weighted watcher back on, clean slate.
		if name == "" {
			return "", errors.New("resume needs name")
		}
		if err := t.Store.ResumeWatcher(t.Project, name); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s is back on with full weight; earlier feedback no longer counts.", name), nil
	case "lesson":
		if name == "" {
			return "", errors.New("lesson needs name")
		}
		if err := t.Store.AddWatcherLesson(t.Project, board.WatcherLesson{Watcher: name, Version: in.Version, Lesson: in.Text, Evidence: in.Evidence}); err != nil {
			return "", err
		}
		return "Written to the project's knowledge (watcher-lessons).", nil
	}
	return "", errors.New("action is status, restart, probe, note, outcomes, lesson or resume")
}

// writeStatus spells out an ingestion's status, with up to logs log lines.
func writeStatus(b *strings.Builder, st ingestion.Status, logs int, loc *time.Location) {
	fmt.Fprintf(b, "## %s (%s): %s", st.Title, st.Name, st.Health)
	if st.Reason != "" {
		fmt.Fprintf(b, " — %s", st.Reason)
	}
	fmt.Fprintf(b, "\nEvery %s, at most %s a run.", st.Cadence, st.MaxRun)
	if !st.Running.IsZero() {
		fmt.Fprintf(b, " A run is in progress since %s.", stamp(st.Running, loc, "15:04:05"))
	}
	if st.Last != nil {
		if st.Last.OK {
			fmt.Fprintf(b, " Last run %s: ok, %d items.", stamp(st.Last.At, loc, "15:04"), st.Last.Items)
		} else {
			fmt.Fprintf(b, " Last run %s: failed: %s.", stamp(st.Last.At, loc, "15:04"), st.Last.Error)
		}
	}
	if st.Probe != nil {
		if st.Probe.OK {
			fmt.Fprintf(b, " Probe %s: ok.", stamp(st.Probe.At, loc, "15:04"))
		} else {
			fmt.Fprintf(b, " Probe %s: failed: %s.", stamp(st.Probe.At, loc, "15:04"), st.Probe.Error)
		}
	}
	b.WriteString("\n")
	if st.Output != "" {
		fmt.Fprintf(b, "Last output:\n```\n%s\n```\n", st.Output)
	}
	if n := len(st.Logs); n > 0 && logs > 0 {
		b.WriteString("Recent logs:\n```\n")
		for _, l := range st.Logs[max(0, n-logs):] {
			b.WriteString(l + "\n")
		}
		b.WriteString("```\n")
	}
	b.WriteString("\n")
}

// HealthBody is the quiet message that wakes the owner agent when one of
// its ingestions turns down or suspicious: the recent logs, the last output
// and the probe result; loc is the person's time zone.
func HealthBody(st ingestion.Status, loc *time.Location) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Ingestion %s is %s\n\n", st.Name, st.Health)
	writeStatus(&b, st, 20, loc)
	return b.String()
}

// writeFindings lists the quiet wakes among new messages.
func writeFindings(b *strings.Builder, messages []board.MainMessage, loc *time.Location) {
	var quiet []board.MainMessage
	for _, m := range messages {
		if m.Quiet && m.Event == nil {
			quiet = append(quiet, m)
		}
	}
	if len(quiet) == 0 {
		return
	}
	b.WriteString("\n# Ingestion findings (not shown to the person)\n\n")
	for _, m := range quiet {
		fmt.Fprintf(b, "%s\n(%s)\n", m.Body, stamp(m.At, loc, "2006-01-02 15:04"))
		if m.Wake != nil && m.Wake.Hush {
			// FEN-442: a down-weighted watcher.
			b.WriteString("The person has found this watcher's reports unhelpful lately: act on it if needed, but post nothing about it unless it needs their decision; the watcher review sums it up.\n")
		}
		b.WriteString("\n")
	}
}

// writeReview adds, for threads among messages that just went to review,
// what they were asked (for the review message's background); and when
// the project has ReviewCap or more threads in review, the whole list for
// the person, oldest in review first.
func (r Runner) writeReview(b *strings.Builder, project string, messages []board.MainMessage, record bool) {
	var entered []int
	for _, m := range messages {
		if m.Event != nil && m.Event.Status == board.Review {
			entered = append(entered, m.Event.Number)
		}
	}
	if len(entered) == 0 {
		return
	}
	key := project
	if p, err := r.Store.Project(project); err == nil {
		key = p.Key
	}
	b.WriteString("\n# What the threads that went to review were asked\n\n")
	for _, n := range entered {
		req, err := r.Store.Request(project, n)
		if err != nil {
			continue
		}
		fmt.Fprintf(b, "## %s-%d\n", key, n)
		if req.Trigger != "" {
			// #570: not the person's to accept.
			fmt.Fprintf(b, "Opened by the trigger %s, not by the person: if it did what it was for, mark it done yourself and post nothing about it; if not, follow up on it yourself as the system prompt says.\n", req.Trigger)
		}
		writeBackground(b, req, 1200)
	}
	list, err := r.Store.Requests(project)
	if err != nil {
		return
	}
	var review []board.Summary
	for _, s := range list {
		if s.Status == board.Review && s.Trigger == "" { // #570: a trigger's thread isn't theirs to accept
			review = append(review, s)
		}
	}
	if len(review) < ReviewCap {
		return
	}
	sort.SliceStable(review, func(i, j int) bool { return inReviewSince(review[i].Request).Before(inReviewSince(review[j].Request)) })
	now := time.Now()
	b.WriteString("\n# List every thread in review for the person\n\nPost ONE message with items (one per thread below, in this order) instead of a single review message; as the system prompt says, never mention a limit or how many there may be.\n\n")
	for _, s := range review {
		req, err := r.Store.Request(project, s.Number)
		if err != nil {
			continue
		}
		fmt.Fprintf(b, "## %s-%d · %s · in review for %s\n", key, s.Number, s.Title, ago(now.Sub(inReviewSince(req))))
		writeBackground(b, req, 800)
		if m, ok := board.LastAgentMessage(req); ok {
			fmt.Fprintf(b, "Its agent's last message:\n%s\n", oneLineKeep(m.Body, 2000))
			if refs := board.PreviewsJSON(m.Previews); refs != "" {
				fmt.Fprintf(b, "Its previews (pass as is to post or thread ask): %s\n", refs)
			}
		}
		b.WriteString("\n")
	}
	if record {
		if _, err := r.Store.AddIngestionEvent(project, board.IngestionEvent{Ingestion: "board-patrol", Kind: board.IngestionReview,
			Text: fmt.Sprintf("%d threads waiting for review → one list sent to the person to check them", len(review)), Code: "review_list", Count: len(review)}); err != nil {
			log.Printf("main channel %s: ingestion event: %v", project, err)
		}
	}
}

func writeBackground(b *strings.Builder, req board.Request, n int) {
	bg, images := board.Background(req)
	if bg == "" {
		b.WriteString("(no original request text)\n")
	} else {
		fmt.Fprintf(b, "Original request:\n%s\n", oneLineKeep(bg, n))
	}
	for _, a := range images {
		fmt.Fprintf(b, "[image %s, attached to the original request]\n", a.ID)
	}
}

// oneLineKeep caps s at n runes, keeping its lines.
func oneLineKeep(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// inReviewSince is when a thread went to review: the end of its last run.
func inReviewSince(r board.Request) time.Time {
	if n := len(r.Runs); n > 0 && r.Runs[n-1].Finished != nil {
		return *r.Runs[n-1].Finished
	}
	return r.Updated
}

func ago(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d/(24*time.Hour)))
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d h", int(d/time.Hour))
	}
	return fmt.Sprintf("%d min", int(d/time.Minute))
}

// reviewImages are the original requests' images of threads that went to
// review among messages, so the agent sees the screenshots it may show.
func (r Runner) reviewImages(project string, messages []board.MainMessage) []board.Attachment {
	var out []board.Attachment
	for _, m := range messages {
		if m.Event == nil || m.Event.Status != board.Review {
			continue
		}
		if req, err := r.Store.Request(project, m.Event.Number); err == nil {
			_, images := board.Background(req)
			out = append(out, images...)
		}
	}
	if len(out) > board.MaxAttachments {
		out = out[:board.MaxAttachments]
	}
	return out
}

// The ingestion tool joins the owner agent's tools (ownerTools is built
// from toolList before init runs, so it is added there too).
func init() {
	toolList = append(toolList, ingestionTool)
	ownerTools = append(ownerTools, map[string]any{"type": "function", "function": map[string]any{
		"name": ingestionTool["name"], "description": ingestionTool["description"], "parameters": ingestionTool["inputSchema"],
	}})
}

// outcomes spells out a watcher's logic versions and its outcomes, newest
// first, with everything kept about each (FEN-442).
func (t Tools) outcomes(name string) (string, error) {
	f, err := t.Store.WatcherLogic(t.Project)
	if err != nil {
		return "", err
	}
	loc := t.zone()
	var b strings.Builder
	if h := f.Logic[name]; h != nil {
		fmt.Fprintf(&b, "## %s logic (v%d in force)\n", name, h.Active)
		for _, v := range h.Versions {
			var l board.PatrolLogic
			desc := string(v.Logic)
			if json.Unmarshal(v.Logic, &l) == nil {
				desc = l.Describe() + " — " + string(v.Logic)
			}
			fmt.Fprintf(&b, "- v%d (%s, by %s): %s. %s\n", v.V, day(v.At, loc, "2006-01-02"), v.By, desc, v.Why)
		}
	} else if name == "board-patrol" {
		raw, _ := json.Marshal(board.DefaultPatrolLogic)
		fmt.Fprintf(&b, "## %s logic (v1, built in)\n- v1: %s — %s\n", name, board.DefaultPatrolLogic.Describe(), raw)
	}
	tally := f.Tally(name)
	if len(tally) == 0 {
		b.WriteString("No outcomes recorded yet.\n")
		return b.String(), nil
	}
	b.WriteString("\n## Outcomes per version\n")
	for v, c := range tally {
		fmt.Fprintf(&b, "- v%d: %d positive, %d negative, %d unclear, %d waiting\n", v, c.Positive, c.Negative, c.Unclear, c.Pending)
	}
	b.WriteString("\n## Latest outcomes\n")
	shown := 0
	for i := len(f.Outcomes) - 1; i >= 0 && shown < 30; i-- {
		o := f.Outcomes[i]
		if o.Watcher != name {
			continue
		}
		shown++
		running := "nothing running"
		if o.Running != "" {
			running = "running: " + o.Running
		}
		fmt.Fprintf(&b, "- #%d %s v%d %s %s %s: %s, %d min silent, %s, thread %q", o.ID, stamp(o.At, loc, "01-02 15:04"), o.Version, o.Ref, o.Kind, o.Verb, o.Verdict, o.Gap, running, o.Title)
		if o.Why != "" {
			fmt.Fprintf(&b, "; %s", o.Why)
		}
		if o.Reply != "" {
			fmt.Fprintf(&b, "; agent: %q", o.Reply)
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}
