package owner

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"fennec/internal/board"
)

// The owner agent's thread lookup tools (FEN-350): search, list and read
// this project's threads, done ones included. They only read, straight from
// the board's request records (board.SearchThreads, Store.Request), and
// only this project's: a ref of another project is refused like the thread
// tool's.

const (
	threadReadLines = 400
	threadMaxPage   = 50
)

var threadLookupTools = []map[string]any{
	{
		"name": "thread_search",
		"description": "Search this project's threads, done ones too, for words in their title, the person's request and every message of the thread (the agent's reports, follow-ups). Every word must appear (case-insensitive); threads with the words in the title come first, then newest update. " +
			"Each result: ref, status, title, created/updated, and a snippet of where it matched. Use thread_read for a whole thread.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":      map[string]any{"type": "string", "description": "Words or a phrase, e.g. \"Mark done\". Try the words the thread itself would use, in English and in the person's language."},
				"status":     statusSchema,
				"since":      map[string]any{"type": "string", "description": "Only threads updated (created, with by_created) at or after this: YYYY-MM-DD (a day in the person's time zone) or an RFC 3339 time."},
				"until":      map[string]any{"type": "string", "description": "Only threads updated (created) before this: YYYY-MM-DD (that whole day is included) or an RFC 3339 time."},
				"by_created": map[string]any{"type": "boolean", "description": "since/until apply to the creation time instead of the last update."},
				"offset":     map[string]any{"type": "integer", "description": "Results to skip, for the next page."},
				"limit":      map[string]any{"type": "integer", "description": "Results per page (default 10, at most 50)."},
			},
			"required":             []string{"query"},
			"additionalProperties": false,
		},
	},
	{
		"name":        "thread_list",
		"description": "List this project's threads, newest update first, beyond the board in your prompt (which shows only open threads and the last few done): filter by status and time, page with offset/limit. Each line: ref, status, title, created/updated, and the latest message's start.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"status":     statusSchema,
				"since":      map[string]any{"type": "string", "description": "YYYY-MM-DD (a day in the person's time zone) or RFC 3339; threads updated (created, with by_created) at or after it."},
				"until":      map[string]any{"type": "string", "description": "YYYY-MM-DD (whole day included) or RFC 3339; threads updated (created) before it."},
				"by_created": map[string]any{"type": "boolean"},
				"offset":     map[string]any{"type": "integer"},
				"limit":      map[string]any{"type": "integer", "description": "Default 10, at most 50."},
			},
			"additionalProperties": false,
		},
	},
	{
		"name":        "thread_read",
		"description": "Read a project thread: metadata, original request/images, waiting question and messages. For current status/outcome use view=latest: original request, latest agent report and all subsequent messages, without earlier reports/run history. Use view=full (default) for chronology or investigation. Both paginate complete text with offset (1-based line) and limit (default 400); continue with the same view. No report text is summarized.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"ref":    map[string]any{"type": "string", "description": "The thread, e.g. FEN-312."},
				"view":   map[string]any{"type": "string", "enum": []string{"full", "latest"}},
				"offset": map[string]any{"type": "integer"},
				"limit":  map[string]any{"type": "integer"},
			},
			"required":             []string{"ref"},
			"additionalProperties": false,
		},
	},
}

var statusSchema = map[string]any{"type": "array", "items": map[string]any{"type": "string",
	"enum": []string{"open", "working", "review", "needs-you", "failed", "unknown", "done"}},
	"description": "Keep only threads in these statuses; open = every status but done. Default: all, done included."}

// isLookup tells the read-only thread tools.
func isLookup(name string) bool {
	return name == "thread_search" || name == "thread_list" || name == "thread_read"
}

// Lookup runs one thread lookup tool.
func (t Tools) Lookup(name string, raw json.RawMessage) (string, error) {
	p, err := t.Store.Project(t.Project)
	if err != nil {
		return "", fmt.Errorf("no project %q", t.Project)
	}
	switch name {
	case "thread_search", "thread_list":
		var in struct {
			Query, Since, Until string
			Status              []string
			ByCreated           bool `json:"by_created"`
			Offset, Limit       int
		}
		if json.Unmarshal(raw, &in) != nil {
			return "", errors.New("invalid arguments")
		}
		if name == "thread_search" && strings.TrimSpace(in.Query) == "" {
			return "", errors.New("thread_search needs a query; thread_list lists threads")
		}
		if name == "thread_list" {
			in.Query = ""
		}
		loc := p.Location()
		q := board.ThreadQuery{Text: in.Query, ByCreated: in.ByCreated, Offset: max(in.Offset, 0), Limit: in.Limit}
		if q.Limit <= 0 {
			q.Limit = 10
		}
		q.Limit = min(q.Limit, threadMaxPage)
		if q.Statuses, err = board.ThreadStatuses(in.Status); err != nil {
			return "", err
		}
		if q.Since, err = parseWhen(in.Since, false, loc); err != nil {
			return "", fmt.Errorf("since: %v", err)
		}
		if q.Until, err = parseWhen(in.Until, true, loc); err != nil {
			return "", fmt.Errorf("until: %v", err)
		}
		hits, total, err := t.Store.SearchThreads(p.ID, q)
		if err != nil {
			return "", err
		}
		if total == 0 {
			if name == "thread_search" {
				return "(no threads match; try other words, fewer words, or the other language)", nil
			}
			return "(no threads)", nil
		}
		var b strings.Builder
		for _, h := range hits {
			fmt.Fprintf(&b, "%s-%d [%s] %s (created %s, updated %s)\n", p.Key, h.Number, statusName(h.Status), oneLine(h.Title, 120), when(h.Created, loc), when(h.Updated, loc))
			if h.Status == board.Resolved {
				fmt.Fprintf(&b, "  %s\n", completionText(h.DoneAt, loc))
			}
			if h.Snippet != "" {
				fmt.Fprintf(&b, "  %s: %s\n", h.Field, oneLine(h.Snippet, 200))
			}
		}
		shown := q.Offset + len(hits)
		if q.Offset >= total {
			fmt.Fprintf(&b, "(%d threads in all; offset %d is past them)\n", total, q.Offset)
		} else if shown < total || q.Offset > 0 {
			fmt.Fprintf(&b, "(%d–%d of %d", q.Offset+1, shown, total)
			if shown < total {
				fmt.Fprintf(&b, "; next page with offset %d", shown)
			}
			b.WriteString(")\n")
		}
		return b.String(), nil
	case "thread_read":
		var in struct {
			Ref, View     string
			Offset, Limit int
		}
		if json.Unmarshal(raw, &in) != nil || strings.TrimSpace(in.Ref) == "" {
			return "", errors.New("thread_read needs a ref, e.g. " + p.Key + "-12")
		}
		if in.View != "" && in.View != "full" && in.View != "latest" {
			return "", errors.New("view must be full or latest")
		}
		_, n, err := t.find(in.Ref)
		if err != nil {
			return "", err
		}
		r, err := t.Store.Request(p.ID, n)
		if err != nil {
			return "", fmt.Errorf("no thread %q", in.Ref)
		}
		lines := threadLines(p, r)
		if in.View == "latest" {
			lines = threadLatestLines(p, r)
		}
		in.Offset = max(in.Offset, 1)
		if in.Limit <= 0 || in.Limit > 2000 {
			in.Limit = threadReadLines
		}
		if in.Offset > len(lines) {
			return fmt.Sprintf("(%s-%d has %d lines)", p.Key, n, len(lines)), nil
		}
		end := min(len(lines), in.Offset-1+in.Limit)
		var b strings.Builder
		i := in.Offset - 1
		for ; i < end && b.Len() < historyMaxOutput; i++ {
			fmt.Fprintf(&b, "%d: %s\n", i+1, lines[i])
		}
		if i < len(lines) {
			view := ""
			if in.View == "latest" {
				view = ", view=latest"
			}
			fmt.Fprintf(&b, "(%d of %d lines; read on with offset %d%s)\n", i, len(lines), i+1, view)
		}
		return b.String(), nil
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

// threadLines renders a thread for thread_read: a header, the person's
// request, the messages, and the status history.
func threadLines(p board.Project, r board.Request) []string {
	return renderThreadLines(p, r, true)
}

func threadLatestLines(project board.Project, request board.Request) []string {
	for index := len(request.Messages) - 1; index > 0; index-- {
		if request.Messages[index].Agent != "" {
			messages := request.Messages[:1:1]
			request.Messages = append(messages, request.Messages[index:]...)
			break
		}
	}
	return renderThreadLines(project, request, false)
}

func renderThreadLines(p board.Project, r board.Request, full bool) []string {
	loc := p.Location()
	var out []string
	add := func(format string, a ...any) { out = append(out, fmt.Sprintf(format, a...)) }
	text := func(s string) {
		for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
			out = append(out, "  "+l)
		}
	}
	add("%s-%d: %s", p.Key, r.Number, r.Title)
	add("Status: %s (updated %s)", statusName(r.Status), when(r.Updated, loc))
	if r.Status == board.Resolved {
		add("%s", completionText(r.CompletionTime(), loc))
	}
	add("Created %s by %s", when(r.Created, loc), r.Author)
	if r.Trigger != "" {
		add("Opened by the trigger %s, not by the person (#570): mark it done yourself when it did its job", r.Trigger)
	}
	if r.Agent != "" {
		agent := r.Agent
		if r.Model != "" {
			agent += ", model " + r.Model
		}
		add("Agent: %s", agent)
	}
	if r.Failure != "" {
		add("Failure: %s", oneLine(r.Failure, 500))
	}
	if r.Closed != nil {
		add("Closed by %s at %s: %s", r.Closed.By, when(r.Closed.At, loc), oneLine(r.Closed.Reason, 500))
	}
	if len(r.Links) > 0 {
		var links []string
		for _, l := range r.Links {
			links = append(links, fmt.Sprintf("%s-%d (%s)", p.Key, l.Number, l.Kind))
		}
		add("Links: %s", strings.Join(links, ", "))
	}
	if q := r.Question; q != nil && r.Asking() {
		add("Waiting on a %s in its session (since %s): %s", nonEmpty(q.Kind, "question"), when(q.At, loc), oneLine(q.Text, 300))
		for _, item := range q.Items {
			add("  %s", oneLine(item.Question, 300))
			for _, o := range item.Options {
				add("    - %s: %s", o.Label, oneLine(o.Description, 200))
			}
		}
	}
	headerEnd, newest := len(out), -1
	if o := r.Origin; o != nil {
		out = append(out, "")
		add("## The person's request (%s, %s)", nonEmpty(o.Author, r.Author), when(o.At, loc))
		text(o.Body)
		for _, a := range o.Attachments {
			if a.IsImage() {
				add("  [image %s, %d×%d]", a.ID, a.Width, a.Height)
			} else {
				add("  [file %s, %s, %d bytes]", a.ID, a.Name, a.Size)
			}
		}
	}
	out = append(out, "", "## Messages")
	for i, m := range r.Messages {
		who := m.Author
		switch {
		case i == 0 && r.Origin != nil:
			who += ", the request written for the agent"
		case i == 0:
			who += ", the request"
		case m.Agent != "":
			who += ", the agent's report"
		case m.FollowUp:
			who += ", follow-up"
		case m.InSession:
			who += ", typed in the session"
		}
		if m.External != nil {
			who += ", external"
		}
		newest = len(out)
		add("### #%d %s (%s)", m.ID, who, when(m.At, loc))
		text(m.Body)
		for _, a := range m.Attachments {
			if a.IsImage() {
				add("  [image %s, %d×%d]", a.ID, a.Width, a.Height)
			} else {
				add("  [file %s, %s, %d bytes]", a.ID, a.Name, a.Size)
			}
		}
		if refs := board.PreviewsJSON(m.Previews); refs != "" {
			add("  [previews, pass as is to post or thread ask: %s]", refs)
		}
	}
	if !full {
		return append(out, "", "(view=latest: earlier messages and run history omitted; use view=full for chronology)")
	}
	out = append(out, "", "## Status history")
	add("%s filed (working)", when(r.Created, loc))
	for _, run := range r.Runs {
		line := fmt.Sprintf("%s run %s by %s started", when(run.Started, loc), short(run.ID), nonEmpty(run.Agent, r.Agent))
		if run.Finished != nil {
			line += fmt.Sprintf("; ended %s: %s", when(*run.Finished, loc), runOutcome(run.State))
		} else {
			line += "; " + runOutcome(run.State)
		}
		out = append(out, line)
	}
	if r.Closed != nil {
		add("%s closed by %s", when(r.Closed.At, loc), r.Closed.By)
	}
	if r.Status == board.Resolved {
		add("%s", completionText(r.CompletionTime(), loc))
	} else {
		add("%s updated, now %s", when(r.Updated, loc), statusName(r.Status))
	}
	if len(out) > threadReadLines/4 && newest >= 0 {
		// A long thread: say in the header where the newest message
		// starts, so it needn't be paged through from the top. The line
		// goes in at headerEnd, which moves what follows down by one.
		note := fmt.Sprintf("(%d lines; the newest message, #%d, starts at line %d; the status history is at the end)",
			len(out)+1, r.Messages[len(r.Messages)-1].ID, newest+2)
		out = append(out[:headerEnd], append([]string{note}, out[headerEnd:]...)...)
	}
	return out
}

// statusName is a status as the person says it.
func statusName(s string) string {
	switch s {
	case board.NeedsYou:
		return "needs you"
	case board.Resolved:
		return "done"
	}
	return s
}

// runOutcome is how a run ended, in the thread's statuses.
func runOutcome(state string) string {
	switch state {
	case "running", "":
		return "running"
	case "resolved":
		return "reported finished (review)"
	case "you":
		return "needs you"
	case "asking":
		return "asking in its session"
	case "done":
		return "closed (done)"
	}
	return state
}

func when(t time.Time, loc *time.Location) string {
	if t.IsZero() {
		return "?"
	}
	return stamp(t, loc, "2006-01-02 15:04")
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func nonEmpty(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// parseWhen reads YYYY-MM-DD (a day in loc, the person's time zone; as an
// end, the day after, so the day is included) or RFC 3339.
func parseWhen(s string, end bool, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", s, loc); err == nil {
		if end {
			t = t.AddDate(0, 0, 1)
		}
		return t, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is neither YYYY-MM-DD nor an RFC 3339 time", s)
	}
	return t, nil
}
