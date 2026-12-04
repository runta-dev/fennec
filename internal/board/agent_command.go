package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// closeUsage explains `thread reply … done`, which needs a reason (FEN-220).
const closeUsage = `usage: thread reply <project> <number> <agent> <run> done "<reason>" (an optional last message on stdin); the reason must not be empty. Close only requests that came in through a channel and needed no code change; the owner's own requests and work that changed code are reported with resolved`

const agentUsage = "usage: thread read <project> <number> | thread help [form|threads] | thread progress <project> <number> <agent> <run> (text on stdin) | thread reply <project> <number> <agent> <run> <you|resolved|failed> (text on stdin) | thread reply <project> <number> <agent> <run> pushed <sha> (report on stdin) | thread reply <project> <number> <agent> <run> done <reason> (optional message on stdin) | thread new <project> <number> <agent> <run> (title line, then body, on stdin) | thread link <project> <number> <agent> <run> <KEY-n> [related|duplicate|none] | thread merge <project> <number> <agent> <run> <KEY-n> | thread released <project> <number> <agent> <run> <version> | thread project <project> | thread describe <project> <number> <agent> <run> (description on stdin) | thread icon <project> <number> <agent> <run> <file.svg> [colour] | thread threads <project> | thread list <project> | thread retry <project> <number>"

// FormHelp is the inline form format for `thread form`. Run prompts point at
// `thread help form` instead of carrying it (FEN-857); it keeps every rule
// the prompt used to state.
const FormHelp = `thread form <project> <number> <agent> <run> (in a thread run with FENNEC_THREAD_RUN set, just thread form) posts a question with an inline form in the channel. Send JSON on stdin:
{"question":"...","form":{"kind":"form","fields":[{"id":"choice","label":"...","kind":"single","options":[{"id":"a","label":"..."}],"other":true}]}}
Use kind decision for approval and task for an action the person must complete (done/cannot). Field kinds: single, multi, text; options are {id,label}, other permits a custom answer, stepwise asks one field at a time. For a native waiting question preserve its exact question_id and question/option order; its reply uses the existing thread answer path automatically. Password entry is unavailable; never request credentials or payment data in forms or messages.`

// ThreadsHelp is how a run links its request to others, merges a repeat and
// files a new request (`thread help threads`). Run prompts keep only "search
// the thread mirror first; merge a repeat" (FEN-862).
const ThreadsHelp = `Commands for this run's request; with FENNEC_THREAD_RUN set (thread runs) leave out <project> <number> <agent> <run>:
thread link <project> <number> <agent> <run> <KEY-n> [related|duplicate|none]
  links this request to another request of its project (default related; none removes the link). Mentioning KEY-n in your reply also links them.
thread merge <project> <number> <agent> <run> <KEY-n>
  this request repeats KEY-n: merge it into that one instead of working on it twice.
thread new <project> <number> <agent> <run>
  files a new request in this project for the person: work they ask you to file, or a follow-up you both agreed on. Its title is the first line on stdin, its body the rest. It is theirs, starts at once, and links to this request.`

// helpTopics are what `thread help <topic>` prints, read on demand instead of
// sent in every run prompt.
var helpTopics = map[string]string{"form": FormHelp, "threads": ThreadsHelp}

// ThreadHelp is `thread help [topic]`.
func ThreadHelp(topic string) (string, bool) {
	if topic == "" {
		return "thread help form | thread help threads", true
	}
	text, ok := helpTopics[topic]
	return text, ok
}

// ThreadItem is one request in `thread list`: enough to see what is
// waiting, running or stuck, without its thread (read that with thread read).
type ThreadItem struct {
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
	// thread help [topic]: formats read on demand (FEN-857, FEN-862).
	if len(args) >= 1 && len(args) <= 2 && args[0] == "help" {
		text, ok := ThreadHelp(strings.Join(args[1:], ""))
		if !ok {
			return fmt.Errorf("no help on %q; %s", args[1], "topics: form, threads")
		}
		_, err := fmt.Fprintln(out, text)
		return err
	}
	// A thread run's short form (FEN-862): fill in the run from its handle.
	if h, ok, err := EnvRunHandle(); ok && ShortRunArgs(args) > 0 {
		if args, err = ExpandRunArgs(args, h, func() (Request, error) { return s.Request(h.Project, h.Number) }); err != nil {
			return err
		}
	} else if err != nil && ShortRunArgs(args) > 0 {
		return err
	}
	// thread threads <project>: refresh the thread mirror and print its folder.
	if len(args) == 2 && args[0] == "threads" {
		if err := s.MirrorThreads(args[1]); err != nil {
			return err
		}
		_, err := fmt.Fprintln(out, s.ThreadsPath(args[1]))
		return err
	}
	// thread list <project>: every request of the project with its status.
	if len(args) == 2 && args[0] == "list" {
		return agentList(s, args[1], out)
	}
	// thread project / describe / icon: the project's description and icon
	// (FEN-267).
	if ok, err := agentProjectCommand(s, args, in, out); ok {
		return err
	}
	// thread delivered / build-failed: the delivery lane (FEN-878).
	if ok, err := deliveryCommand(s, args, in, out); ok {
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
	// thread new; a sixth argument, the tags older prompts asked for, is ignored.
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
	if args[0] != "reply" || len(args) < 6 || (len(args) == 7) != (args[5] == Done || args[5] == Pushed) {
		if args[0] == "reply" && len(args) >= 6 && args[5] == Pushed {
			return fmt.Errorf("usage: thread reply pushed <sha> (report on stdin): the commit you pushed to main")
		}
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
	if args[5] == Pushed {
		r, err = s.CompletePushed(args[1], n, args[4], args[3], string(b), args[6])
		if errors.Is(err, ErrInvalid) && !ValidCommit(args[6]) {
			return fmt.Errorf("%q is not a commit sha: thread reply pushed <sha>, with the full or short lowercase sha you pushed to main", args[6])
		}
	} else if args[5] == Done {
		r, err = s.Close(args[1], n, args[4], args[3], string(b), args[6])
		if errors.Is(err, ErrInvalid) {
			return errors.New(closeUsage)
		}
	} else {
		r, err = s.Complete(args[1], n, args[4], args[3], string(b), args[5])
	}
	if errors.Is(err, ErrOwnerRequest) {
		return fmt.Errorf("%s %d was posted by the project's owner, not through a channel, so an agent cannot close it. Report resolved with your answer instead (or you for a question); the owner marks it done: thread reply %s %d %s %s resolved", args[1], n, args[1], n, args[3], args[4])
	}
	if errors.Is(err, ErrFeedbackPending) {
		return fmt.Errorf("%s %d is a Feedback request and still needs %s before it can go to review: publish the fix, run `thread released`, then reply to the feedback authors through their channel. If it needs no code change, close it with a reason instead: thread reply %s %d %s %s done \"<reason>\"", args[1], n, FeedbackMissing(r), args[1], n, args[3], args[4])
	}
	if errors.Is(err, ErrConflict) {
		return fmt.Errorf("%s %d is %s and this run no longer owns it: a newer run took it over, or the person decided it", args[1], n, r.Status)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(RequestForAgent(r))
}

// agentLink runs `thread link` and `thread merge` for the run working on a
// request: link it to another request of its project, or mark it a duplicate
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

// agentList prints the requests of a project in the order the project shows them.
func agentList(s Store, project string, out io.Writer) error {
	p, err := s.Project(project)
	if err != nil {
		return err
	}
	list, err := s.Requests(p.ID)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(ThreadItems(p, list))
}

// ThreadItems lists requests for `thread list` in the order given.
func ThreadItems(p Project, list []Summary) []ThreadItem {
	items := make([]ThreadItem, 0, len(list))
	for _, r := range list {
		items = append(items, ThreadItem{Ref: fmt.Sprintf("%s-%d", p.Key, r.Number), Number: r.Number, Title: r.Title, Status: r.Status, Failure: r.Failure, Agent: r.Agent, Session: r.Session, RunLocation: r.RunLocation, Updated: r.Updated, DoneAt: r.DoneAt})
	}
	return items
}

// agentRetry runs `thread retry`: the explicit retry a person asks an agent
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
