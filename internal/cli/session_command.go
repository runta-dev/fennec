package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"fennec/internal/board"
	"fennec/internal/control"
)

const sessionHelp = `Usage: fen session <command> --project <id> [--number <n>] [--json]
  create  --title <title> (--body <text|-> | --body-file <path>) [--attach <file>...] [--agent <agent>] [--cloud|--local]
  steer   --number <n> (--body <text|-> | --body-file <path>) [--attach <file>...]  (waits until the agent has submitted it, else fails with "queued, not submitted: <reason>")
  status  --number <n>  (state, waiting question, messages and reports)
  output  --number <n>  (thread plus current terminal output)
  answer  --number <n> --question <id> [--text <text|-> | --picks '[[0]]' | --allow | --deny]
  stop    --number <n>  (stop its current session; poll status for reconciliation)
  retry   --number <n>  (retry failed, unknown or needs-you threads)
  done    --number <n>  (mark a review, needs-you, failed or unknown thread done)
All commands return JSON. Use --body - or --text - to read stdin; --body-file to read a file.
--attach <file> (repeatable on create/steer) stages up to 8 regular files of 8 MiB each outside the 64 KiB body cap; each is put next to the session and named in the prompt so the agent can read it. Example: fen session create --project starter --title "Review PR" --body - --attach pr.diff < prompt.md
Optional: --author <name> (default: me), --timeout <duration> (default: 60s; steer waits up to 2m30s for the agent to confirm).
create --cloud / --local overrides automatic routing for that session only
and does not rewrite shared agent routing.
Exit codes: 0 success, 1 operation failed, 2 invalid input, 3 sign-in required,
4 not found, 5 temporarily unavailable/timeout, 6 state conflict.
Mutations are not retried after an uncertain transport result; inspect status first.
`

// stringList is a repeatable string flag (for --attach).
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

type sessionCommandError struct {
	code    string
	message string
	exit    int
	json    bool
}

func (err *sessionCommandError) Error() string {
	if err.json {
		data, _ := json.Marshal(map[string]any{"error": map[string]any{"code": err.code, "message": err.message, "exit_code": err.exit}})
		return string(data)
	}
	return err.message
}

func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var commandError *sessionCommandError
	if errors.As(err, &commandError) {
		return commandError.exit
	}
	var fault *control.Fault
	if errors.As(err, &fault) && fault.Code == "unavailable" {
		return 5
	}
	return 1
}

type sessionCaller func(context.Context, string, map[string]any, any) error

func fenSessionCommand(args []string, output io.Writer) error {
	var client *control.Client
	return runSessionCommand(args, os.Stdin, output, func(ctx context.Context, method string, params map[string]any, into any) error {
		if client == nil {
			if err := ensureControl(ctx); err != nil {
				return err
			}
			socket, err := controlSocket()
			if err != nil {
				return err
			}
			client = &control.Client{Socket: socket}
		}
		if method == "board.call" && params["method"] == "GET" {
			return callBoardWithWait(ctx, *client, method, params, into)
		}
		return client.Call(ctx, method, params, into)
	})
}

var sessionProjectID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

func runSessionCommand(args []string, input io.Reader, output io.Writer, call sessionCaller) (resultErr error) {
	jsonErrors := false
	for _, arg := range args {
		if arg == "--json" {
			jsonErrors = true
		}
	}
	defer func() {
		if resultErr == nil {
			return
		}
		var commandError *sessionCommandError
		if errors.As(resultErr, &commandError) {
			commandError.json = jsonErrors
			return
		}
		failure := &sessionCommandError{code: "operation_failed", message: "Session operation failed; inspect status before retrying", exit: 1, json: jsonErrors}
		var fault *control.Fault
		if errors.As(resultErr, &fault) {
			switch fault.Code {
			case "login_required", "unauthorized":
				failure.code, failure.message, failure.exit = "login_required", "Run fen login to sign in", 3
			case "not_found":
				failure.code, failure.message, failure.exit = "not_found", "Project, thread or session not found", 4
			case "invalid_params":
				failure.code, failure.message, failure.exit = "invalid_input", "Check the supplied values", 2
			case "conflict", "board_changed":
				failure.code, failure.message, failure.exit = "conflict", "State changed or action is unavailable; read status again", 6
			default:
				if fault.Retryable {
					failure.code, failure.message, failure.exit = "unavailable", "Service temporarily unavailable; inspect status before retrying", 5
				}
			}
		}
		if errors.Is(resultErr, context.DeadlineExceeded) || errors.Is(resultErr, context.Canceled) {
			failure.code, failure.message, failure.exit = "timeout", "Operation timed out; inspect status before retrying", 5
		}
		resultErr = failure
	}()
	invalid := func(message string) error {
		return &sessionCommandError{code: "invalid_input", message: message, exit: 2}
	}
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		_, err := io.WriteString(output, sessionHelp)
		return err
	}
	action := args[0]
	allowed := map[string]bool{"project": true, "json": true, "timeout": true}
	switch action {
	case "create":
		for _, name := range []string{"title", "body", "body-file", "attach", "agent", "author", "cloud", "local"} {
			allowed[name] = true
		}
	case "steer":
		allowed["number"], allowed["body"], allowed["body-file"], allowed["attach"], allowed["author"] = true, true, true, true, true
	case "answer":
		for _, name := range []string{"number", "question", "text", "picks", "allow", "deny", "author"} {
			allowed[name] = true
		}
	case "status", "output", "stop", "retry", "done":
		allowed["number"] = true
	default:
		return invalid("Unknown session command; run fen session --help")
	}
	flags := flag.NewFlagSet("session "+action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	project := flags.String("project", "", "")
	number := flags.Int("number", 0, "")
	title := flags.String("title", "", "")
	body := flags.String("body", "", "")
	bodyFile := flags.String("body-file", "", "")
	var attachFiles stringList
	flags.Var(&attachFiles, "attach", "")
	agent := flags.String("agent", "", "")
	author := flags.String("author", "me", "")
	question := flags.String("question", "", "")
	text := flags.String("text", "", "")
	picks := flags.String("picks", "", "")
	allow := flags.Bool("allow", false, "")
	deny := flags.Bool("deny", false, "")
	cloud := flags.Bool("cloud", false, "")
	local := flags.Bool("local", false, "")
	flags.BoolVar(&jsonErrors, "json", jsonErrors, "")
	timeout := flags.Duration("timeout", time.Minute, "")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = io.WriteString(output, sessionHelp)
			return err
		}
		return invalid("Invalid flags; run fen session --help")
	}
	if action == "create" && *cloud && *local {
		return invalid("Choose either --cloud or --local")
	}
	badFlag := false
	flags.Visit(func(value *flag.Flag) {
		if !allowed[value.Name] {
			badFlag = true
		}
	})
	if badFlag || flags.NArg() != 0 {
		return invalid("Unexpected argument for this session command; run fen session --help")
	}
	if !sessionProjectID.MatchString(*project) || *timeout <= 0 {
		return invalid("Supply --project <id> and a positive --timeout")
	}
	if action != "create" && *number <= 0 {
		return invalid("Supply --number with a positive thread number")
	}
	readText := func(value string) (string, error) {
		if value == "-" {
			data, err := io.ReadAll(io.LimitReader(input, (64<<10)+1))
			if err != nil {
				return "", invalid("Could not read stdin")
			}
			value = string(data)
		}
		if len(value) > 64<<10 || strings.TrimSpace(value) == "" {
			return "", invalid("Text must be nonempty and at most 64 KiB")
		}
		return value, nil
	}
	readBody := func() (string, error) {
		if *body != "" && *bodyFile != "" {
			return "", invalid("Use either --body or --body-file")
		}
		if *bodyFile != "" {
			file, err := os.Open(*bodyFile)
			if err != nil {
				return "", invalid("Could not read --body-file")
			}
			defer file.Close()
			data, err := io.ReadAll(io.LimitReader(file, (64<<10)+1))
			if err != nil {
				return "", invalid("Could not read --body-file")
			}
			return readText(string(data))
		}
		return readText(*body)
	}
	if action == "steer" {
		explicit := false
		flags.Visit(func(value *flag.Flag) { explicit = explicit || value.Name == "timeout" })
		if !explicit {
			*timeout = steerConfirmTimeout
		}
	}
	path := "/v1/projects/" + *project + "/requests"
	if action != "create" {
		path += fmt.Sprintf("/%d", *number)
	}
	verb := "POST"
	var payload any
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	switch action {
	case "create", "steer":
		prepared, err := prepareAttachFiles(attachFiles, invalid)
		if err != nil {
			return err
		}
		value, err := readBody()
		if err != nil {
			return err
		}
		attachments, err := importAttachFiles(ctx, call, prepared, invalid)
		if err != nil {
			return err
		}
		if action == "create" {
			if strings.TrimSpace(*title) == "" {
				return invalid("Supply --title")
			}
			if *agent != "" && !board.Agents[*agent] {
				return invalid("Unknown agent; run fen agents for available agents")
			}
			create := map[string]any{"author": *author, "title": *title, "body": value, "agent": *agent}
			location := ""
			switch {
			case *cloud:
				location = "cloud"
			case *local:
				location = "local"
			default:
				if resolved, err := resolveSessionCreateLocation(ctx, call, *agent); err != nil {
					return &sessionCommandError{code: "operation_failed", message: err.Error(), exit: 1}
				} else if resolved != "" {
					location = resolved
				}
			}
			if location != "" {
				create["run_location"] = location
			}
			if len(attachments) > 0 {
				create["attachments"] = attachments
			}
			payload = create
		} else {
			path += "/continue"
			steer := map[string]any{"author": *author, "body": value}
			if len(attachments) > 0 {
				steer["attachments"] = attachments
			}
			payload = steer
		}
	case "answer":
		if *question == "" {
			return invalid("Supply --question with the current question ID from status")
		}
		if *allow && *deny {
			return invalid("Choose either --allow or --deny")
		}
		answer := board.Answer{Author: *author, Question: *question}
		if *text != "" {
			value, err := readText(*text)
			if err != nil {
				return err
			}
			answer.Text = value
		}
		if *picks != "" && (json.Unmarshal([]byte(*picks), &answer.Picks) != nil || len(answer.Picks) == 0) {
			return invalid("--picks must be a nonempty JSON array of option-index arrays")
		}
		if *allow || *deny {
			value := *allow
			answer.Allow = &value
		}
		if answer.Allow != nil && (len(answer.Picks) != 0 || (*allow && answer.Text != "")) {
			return invalid("Permission approval cannot include picks or answer text")
		}
		if answer.Allow == nil && answer.Text == "" && len(answer.Picks) == 0 {
			return invalid("Supply --text, --picks, --allow or --deny")
		}
		path += "/answer"
		payload = answer
	case "retry":
		path += "/retry"
	case "done":
		verb, payload = "PATCH", map[string]string{"status": board.Resolved}
	default:
		verb = "GET"
	}
	var raw json.RawMessage
	if err := call(ctx, "board.call", map[string]any{"method": verb, "path": path, "body": payload}, &raw); err != nil {
		return err
	}
	if action == "steer" {
		return confirmSteer(ctx, call, path, raw, output)
	}
	if action == "stop" || action == "output" {
		var request board.Request
		if err := json.Unmarshal(raw, &request); err != nil {
			return err
		}
		sessionID := request.ExecutionSession()
		if sessionID == "" {
			if action == "stop" {
				return &sessionCommandError{code: "conflict", message: "Thread has no current session", exit: 6}
			}
			return json.NewEncoder(output).Encode(map[string]any{"request": raw, "result": nil})
		}
		method := "sessions.read"
		if action == "stop" {
			method = "sessions.stop"
		}
		var result json.RawMessage
		if err := call(ctx, method, map[string]any{"session_id": sessionID}, &result); err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(map[string]any{"request": raw, "result": result})
	}
	return json.NewEncoder(output).Encode(raw)
}

type preparedAttach struct {
	path string
	name string
}

// prepareAttachFiles validates --attach values locally before any daemon call.
func prepareAttachFiles(values []string, invalid func(string) error) ([]preparedAttach, error) {
	if len(values) == 0 {
		return nil, nil
	}
	if len(values) > board.MaxAttachments {
		return nil, invalid(fmt.Sprintf("Attach at most %d files", board.MaxAttachments))
	}
	out := make([]preparedAttach, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		if value == "" || !utf8.ValidString(value) || strings.IndexFunc(value, func(r rune) bool {
			return r < 0x20 || r == 0x7f
		}) >= 0 {
			return nil, invalid("Supply a nonempty --attach path without control characters")
		}
		name := filepath.Base(strings.ReplaceAll(value, `\`, "/"))
		if name == "" || name == "." || name == ".." || filepath.Base(name) != name || strings.ContainsAny(name, `/\`) ||
			strings.IndexFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
			return nil, invalid("Attachment name must be a plain file name, not . or ..")
		}
		info, err := os.Stat(value)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, invalid("Attachment file not found")
			}
			return nil, invalid("Could not read --attach file")
		}
		if info.IsDir() || !info.Mode().IsRegular() {
			return nil, invalid("--attach must be a regular file")
		}
		if info.Size() == 0 {
			return nil, invalid("Attachment file is empty")
		}
		if info.Size() > board.MaxFileBytes {
			return nil, invalid("Attachment file must be at most 8 MiB")
		}
		abs, err := filepath.Abs(value)
		if err != nil {
			return nil, invalid("Could not resolve --attach path")
		}
		if seen[abs] {
			return nil, invalid("Duplicate --attach path")
		}
		seen[abs] = true
		out = append(out, preparedAttach{path: abs, name: name})
	}
	return out, nil
}

func importAttachFiles(ctx context.Context, call sessionCaller, files []preparedAttach, invalid func(string) error) ([]board.Attachment, error) {
	if len(files) == 0 {
		return nil, nil
	}
	out := make([]board.Attachment, 0, len(files))
	for _, file := range files {
		var attachment board.Attachment
		err := call(ctx, "board.attachment.import", map[string]any{
			"path": file.path,
			"kind": "file",
			"name": file.name,
		}, &attachment)
		if err != nil {
			var fault *control.Fault
			if errors.As(err, &fault) {
				switch fault.Code {
				case "too_large":
					return nil, invalid("Attachment file must be at most 8 MiB")
				case "empty_file":
					return nil, invalid("Attachment file is empty")
				case "not_found":
					return nil, invalid("Attachment file not found")
				case "permission_denied":
					return nil, invalid("No permission to read this attachment")
				case "invalid_params":
					return nil, invalid("Could not attach file")
				}
			}
			return nil, err
		}
		out = append(out, attachment)
	}
	return out, nil
}
