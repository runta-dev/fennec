package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"
)

// closeUsage explains `queue reply … done`, which needs a reason (FEN-220).
const closeUsage = `usage: queue reply <queue> <number> <agent> <run> done "<reason>" (an optional last message on stdin); the reason must not be empty. Close only requests that came in through a channel and needed no code change; the owner's own requests and work that changed code are reported with resolved`

const agentUsage = "usage: queue read <queue> <number> | queue help form | queue progress <queue> <number> <agent> <run> (text on stdin) | queue reply <queue> <number> <agent> <run> <you|resolved|failed> (text on stdin) | queue reply <queue> <number> <agent> <run> done <reason> (optional message on stdin) | queue new <queue> <number> <agent> <run> (title line, then body, on stdin) | queue link <queue> <number> <agent> <run> <KEY-n> [related|duplicate|none] | queue merge <queue> <number> <agent> <run> <KEY-n> | queue released <queue> <number> <agent> <run> <version> | queue project <queue> | queue describe <queue> <number> <agent> <run> (description on stdin) | queue icon <queue> <number> <agent> <run> <file.svg> [colour] | queue threads <queue> | queue list <queue> | queue retry <queue> <number>"

// FormHelp is the inline form format for `queue form`. Run prompts point at
// `queue help form` instead of carrying it (FEN-857); it keeps every rule
// the prompt used to state.
const FormHelp = `queue form <queue> <number> <agent> <run> posts a question with an inline form in the channel. Send JSON on stdin:
{"question":"...","form":{"kind":"form","fields":[{"id":"choice","label":"...","kind":"single","options":[{"id":"a","label":"..."}],"other":true}]}}
Use kind decision for approval and task for an action the person must complete (done/cannot). Field kinds: single, multi, text; options are {id,label}, other permits a custom answer, stepwise asks one field at a time. For a native waiting question preserve its exact question_id and question/option order; its reply uses the existing thread answer path automatically. Password entry is unavailable; never request credentials or payment data in forms or messages.`

// QueueItem is one request in `queue list`: enough to see what is
// waiting, running or stuck, without its thread (read that with queue read).
type QueueItem struct {
	Ref         string     `json:"ref"`
	Number      int        `json:"number"`
	Title       string     `json:"title"`
	Status      string     `json:"status"`
	Failure     string     `json:"failure,omitempty"`
	Agent       string     `json:"agent,omitempty"`
	Session     string     `json:"session,omitempty"`
	RunLocation string     `json:"run_location,omitempty"`
	Updated     time.Time  `json:"updated"`
	DoneAt      *time.Time `json:"done_at,omitempty"`
}

func AgentCommand(home string, args []string, in io.Reader, out io.Writer) error {
	s := Store{Home: home, Role: "cloud", FormSecrets: ConfiguredFormSecrets()}
	// queue threads <queue>: refresh the thread mirror and print its folder.
	if len(args) == 2 && args[0] == "threads" {
		if err := s.MirrorThreads(args[1]); err != nil {
			return err
		}
		_, err := fmt.Fprintln(out, s.ThreadsPath(args[1]))
		return err
	}
	// queue list <queue>: every request of the queue with its status.
	if len(args) == 2 && args[0] == "list" {
		return agentList(s, args[1], out)
	}
	// queue project / describe / icon: the project's description and icon
	// (FEN-267).
	if ok, err := agentProjectCommand(s, args, in, out); ok {
		return err
	}
	// queue help form: the inline form format, read on demand instead of
	// sent in every run prompt (FEN-857).
	if len(args) == 2 && args[0] == "help" && args[1] == "form" {
		_, err := fmt.Fprintln(out, FormHelp)
		return err
	}
	if len(args) != 3 && len(args) != 5 && len(args) != 6 && len(args) != 7 {
		return errors.New(agentUsage)
	}
	n, err := strconv.Atoi(args[2])
	if err != nil || n < 1 {
		return ErrInvalid
	}
	if args[0] == "retry" && len(args) == 3 {
		return agentRetry(s, args[1], n, out)
	}
	if args[0] == "read" && len(args) == 3 {
		r, err := s.Request(args[1], n)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(RequestForAgent(r))
	}
	if args[0] == "form" && len(args) == 5 {
		var input struct {
			Question string
			Form     MessageForm
			Previews []PreviewReference
		}
		if json.NewDecoder(io.LimitReader(in, maxBody+1)).Decode(&input) != nil {
			return fmt.Errorf("%w: stdin is not a form.\n%s", ErrInvalid, FormHelp)
		}
		origin, err := s.Request(args[1], n)
		if err != nil {
			return err
		}
		if args[4] == "" || origin.Session != args[4] || origin.Agent != args[3] {
			return ErrConflict
		}
		input.Form.Number, input.Form.Session = n, args[4]
		input.Form.Previews = append(input.Form.Previews, input.Previews...)
		message, err := s.PostForm(args[1], input.Question, input.Form)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(message)
	}
	if args[0] == "secret-use" && len(args) == 5 {
		var input struct {
			Message          int
			Field, Reference string
		}
		if json.NewDecoder(io.LimitReader(in, 4096)).Decode(&input) != nil {
			return ErrInvalid
		}
		origin, err := s.Request(args[1], n)
		if err != nil {
			return err
		}
		if args[4] == "" || origin.Session != args[4] || origin.Agent != args[3] {
			return ErrConflict
		}
		status, err := s.UseFormSecret(args[1], input.Message, input.Field, input.Reference, n, args[4])
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(map[string]int{"status": status})
	}
	// Tags are gone (FEN-326). Runs started before then were told to set
	// them; say so instead of failing them.
	if args[0] == "tag" && len(args) == 6 {
		_, err := fmt.Fprintln(out, "Fennec has no tags any more; nothing to set.")
		return err
	}
	// queue new; a sixth argument, the tags older prompts asked for, is ignored.
	if args[0] == "new" && (len(args) == 5 || len(args) == 6) {
		b, err := io.ReadAll(io.LimitReader(in, maxBody+1))
		if err != nil {
			return err
		}
		r, err := s.FileRequest(args[1], n, args[4], args[3], string(b))
		if errors.Is(err, ErrConflict) {
			return fmt.Errorf("this run no longer owns %s %d", args[1], n)
		} else if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(RequestForAgent(r))
	}
	if (args[0] == "link" && (len(args) == 6 || len(args) == 7)) || (args[0] == "merge" && len(args) == 6) {
		return agentLink(s, args, n, out)
	}
	if args[0] == "released" && len(args) == 6 {
		r, err := s.RecordRelease(args[1], n, args[4], args[3], args[5])
		if errors.Is(err, ErrInvalid) {
			return fmt.Errorf("%q is not a version (e.g. 1.4.2)", args[5])
		} else if errors.Is(err, ErrConflict) {
			return fmt.Errorf("this run no longer owns %s %d", args[1], n)
		} else if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(RequestForAgent(r))
	}
	// Progress is a working update, not an outcome: it keeps the run and its
	// native wakeup alive instead of releasing the execution slot.
	if args[0] == "progress" && len(args) == 5 {
		b, err := io.ReadAll(io.LimitReader(in, maxBody+1))
		if err != nil {
			return err
		}
		r, err := s.Progress(args[1], n, args[4], args[3], string(b))
		if errors.Is(err, ErrConflict) {
			return fmt.Errorf("%s %d is %s and this run no longer owns it", args[1], n, r.Status)
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(RequestForAgent(r))
	}
	// `reply` takes an outcome; only done also takes a reason (FEN-220).
	if args[0] != "reply" || len(args) < 6 || (len(args) == 7) != (args[5] == Done) {
		if args[0] == "reply" && len(args) >= 6 && args[5] == Done {
			return errors.New(closeUsage)
		}
		return errors.New(agentUsage)
	}
	b, err := io.ReadAll(io.LimitReader(in, maxBody+1))
	if err != nil {
		return err
	}
	var r Request
	if args[5] == Done {
		r, err = s.Close(args[1], n, args[4], args[3], string(b), args[6])
		if errors.Is(err, ErrInvalid) {
			return errors.New(closeUsage)
		}
	} else {
		r, err = s.Complete(args[1], n, args[4], args[3], string(b), args[5])
	}
	if errors.Is(err, ErrOwnerRequest) {
		return fmt.Errorf("%s %d was posted by the project's owner, not through a channel, so an agent cannot close it. Report resolved with your answer instead (or you for a question); the owner marks it done: queue reply %s %d %s %s resolved", args[1], n, args[1], n, args[3], args[4])
	}
	if errors.Is(err, ErrFeedbackPending) {
		return fmt.Errorf("%s %d is a Feedback request and still needs %s before it can go to review: publish the fix, run `queue released`, then reply to the feedback authors through their channel. If it needs no code change, close it with a reason instead: queue reply %s %d %s %s done \"<reason>\"", args[1], n, FeedbackMissing(r), args[1], n, args[3], args[4])
	}
	if errors.Is(err, ErrConflict) {
		return fmt.Errorf("%s %d is %s and this run no longer owns it: a newer run took it over, or the person decided it", args[1], n, r.Status)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(RequestForAgent(r))
}

// agentLink runs `queue link` and `queue merge` for the run working on a
// request: link it to another request of its queue, or mark it a duplicate
// of one (merge). Both threads then show the link.
func agentLink(s Store, args []string, n int, out io.Writer) error {
	p, err := s.Project(args[1])
	if err != nil {
		return err
	}
	to, ok := RefNumber(p, args[5])
	if !ok {
		return fmt.Errorf("%q is not a request of %s (use %s-<n>)", args[5], p.Name, p.Key)
	}
	kind := LinkRelated
	if args[0] == "merge" {
		kind = LinkDuplicate
	} else if len(args) == 7 {
		switch args[6] {
		case LinkRelated, LinkDuplicate:
			kind = args[6]
		case "none", "remove":
			kind = ""
		default:
			return fmt.Errorf("unknown link kind %q (related, duplicate or none)", args[6])
		}
	}
	_, err = s.SetLink(p.ID, n, to, kind, args[3], args[4], args[3])
	switch {
	case errors.Is(err, ErrNotFound):
		return fmt.Errorf("no request %s-%d", p.Key, to)
	case errors.Is(err, ErrConflict):
		return fmt.Errorf("this run no longer owns %s-%d", p.Key, n)
	case errors.Is(err, ErrInvalid):
		return fmt.Errorf("%s-%d can't link to itself", p.Key, n)
	case err != nil:
		return err
	}
	related, err := s.Related(p.ID, n)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(related)
}

// agentList prints the requests of a queue in the order the queue shows them.
func agentList(s Store, project string, out io.Writer) error {
	p, err := s.Project(project)
	if err != nil {
		return err
	}
	list, err := s.Requests(p.ID)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(QueueItems(p, list))
}

// QueueItems lists requests for `queue list` in the order given.
func QueueItems(p Project, list []Summary) []QueueItem {
	items := make([]QueueItem, 0, len(list))
	for _, r := range list {
		items = append(items, QueueItem{Ref: fmt.Sprintf("%s-%d", p.Key, r.Number), Number: r.Number, Title: r.Title, Status: r.Status, Failure: r.Failure, Agent: r.Agent, Session: r.Session, RunLocation: r.RunLocation, Updated: r.Updated, DoneAt: r.DoneAt})
	}
	return items
}

// agentRetry runs `queue retry`: the explicit retry a person asks an agent
// for when a request could not be confirmed, failed or stopped (Store.Retry).
func agentRetry(s Store, project string, n int, out io.Writer) error {
	p, err := s.Project(project)
	if err != nil {
		return err
	}
	r, err := s.Retry(p.ID, n)
	switch {
	case errors.Is(err, ErrNotFound):
		return fmt.Errorf("no request %s-%d", p.Key, n)
	case errors.Is(err, ErrConflict):
		return fmt.Errorf("%s-%d is %s; only unknown, failed or needs-you requests can be retried", p.Key, n, r.Status)
	case err != nil:
		return err
	}
	return json.NewEncoder(out).Encode(RequestForAgent(r))
}
