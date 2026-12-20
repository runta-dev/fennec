package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"fennec/internal/board"
	"fennec/internal/control"
)

const cloudBoardWaitTimeout = 20 * time.Second

// Exponential backoff bounds for callBoardWaiting retries on not_ready (FEN-1029).
var (
	boardWaitBackoffBase   = 500 * time.Millisecond
	boardWaitBackoffMax    = 30 * time.Second
	boardWaitBackoffJitter = equalReconnectJitter
)

func boardWaitBackoffDelay(failures int) time.Duration {
	if failures <= 0 {
		return boardWaitBackoffBase
	}
	d := boardWaitBackoffBase
	for i := 1; i < failures && d < boardWaitBackoffMax; i++ {
		d *= 2
		if d > boardWaitBackoffMax {
			d = boardWaitBackoffMax
		}
	}
	if boardWaitBackoffJitter != nil {
		d = boardWaitBackoffJitter(d)
	}
	return d
}

// callBoardCloudWait is callBoardWithWait for the project and thread lists,
// which still give up on a cloud computer that is not ready after
// cloudBoardWaitTimeout.
func callBoardCloudWait(ctx context.Context, client control.Client, method string, params map[string]any, into any) error {
	if method == "board.call" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cloudBoardWaitTimeout)
		defer cancel()
	}
	return callBoardWithWait(ctx, client, method, params, into)
}

// callBoardWithWait is callBoardWaiting for callers that report any deadline
// as a cloud connection problem (fen projects, fen threads).
func callBoardWithWait(ctx context.Context, client control.Client, method string, params map[string]any, into any) error {
	err := callBoardWaiting(ctx, client, method, params, into)
	var fault *control.Fault
	if errors.As(err, &fault) && fault.Code == boardReadTimeoutCode {
		return cloudBoardTimeout()
	}
	return err
}

// callBoardWaiting calls the daemon, retrying not_ready until ctx ends. It
// never shortens the caller's deadline (a large session read follows --timeout);
// without one it waits at most control.BoardDefaultTimeout. A deadline that
// ends a read in flight returns a boardReadTimeoutCode fault; one that ends the
// not_ready wait returns cloudBoardTimeout.
func callBoardWaiting(ctx context.Context, client control.Client, method string, params map[string]any, into any) error {
	if method == "board.call" {
		if _, ok := ctx.Deadline(); !ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, control.BoardDefaultTimeout)
			defer cancel()
		}
	}
	failures := 0
	for {
		attempt := params
		if deadline, ok := ctx.Deadline(); ok && strings.HasPrefix(method, "board.") && params != nil {
			// Tell the daemon how long this call may run (it caps at 10 minutes).
			attempt = make(map[string]any, len(params)+1)
			for key, value := range params {
				attempt[key] = value
			}
			attempt["timeout_ms"] = max(time.Until(deadline).Milliseconds(), 1)
		}
		err := client.Call(ctx, method, attempt, into)
		if err == nil {
			failures = 0
			return nil
		}
		var fault *control.Fault
		notReady := errors.As(err, &fault) && fault.Code == "not_ready" && fault.Retryable
		if method == "board.call" && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			if notReady {
				return cloudBoardTimeout()
			}
			return &control.Fault{Code: boardReadTimeoutCode, Message: "Board read timed out"}
		}
		if method != "board.call" || !notReady {
			return err
		}
		failures++
		timer := time.NewTimer(boardWaitBackoffDelay(failures))
		select {
		case <-ctx.Done():
			timer.Stop()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return cloudBoardTimeout()
			}
			return ctx.Err()
		case <-timer.C:
		}
	}
}

const boardReadTimeoutCode = "timeout"

func cloudBoardTimeout() error {
	return &control.Fault{Code: "unavailable", Message: "Could not connect to the cloud computer within the requested timeout. Run 'fen status' to check preparation and sign-in. If SSH is blocked, run 'fen daemon stop', then 'FEN_SSH_TRANSPORT=https fen projects' to use HTTPS. First-time setup may still be running; retry after it is ready.", Retryable: true}
}

func fenProjectsCommand(args []string, output io.Writer) error {
	active := false
	method := "board.call"
	for _, arg := range args {
		switch arg {
		case "--active":
			active = true
		case "--help", "-h":
			_, err := fmt.Fprintln(output, "Usage: fen workspaces [--active] [--local] [--json] (alias projects, includes archived workspaces by default)")
			return err
		case "--local":
			method = "board.local.call"
		case "--cloud", "--json":
		default:
			return fmt.Errorf("usage: fen workspaces [--active] [--local] [--json]")
		}
	}
	return fenThreadProjects(method, "", active, output)
}

func fenThreadsCommand(args []string, output io.Writer) error {
	method := "board.call"
	project := ""
	for _, arg := range args {
		switch arg {
		case "--local":
			method = "board.local.call"
		case "--cloud", "--json":
		default:
			if strings.HasPrefix(arg, "-") || project != "" {
				return fmt.Errorf("usage: fen threads <workspace> [--local] [--json]")
			}
			project = arg
		}
	}
	if project == "" {
		return fmt.Errorf("usage: fen threads <workspace> [--local] [--json]")
	}
	return fenThreadList(method, "", project, output)
}

func fenThreadProjects(method, scope string, active bool, output io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), cloudBoardWaitTimeout+15*time.Second)
	defer cancel()
	if err := ensureControl(ctx); err != nil {
		return err
	}
	socket, err := controlSocket()
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := callBoardCloudWait(ctx, control.Client{Socket: socket}, method, map[string]any{"method": "GET", "path": "/v1/projects", "scope": scope}, &raw); err != nil {
		return err
	}
	return encodeProjects(raw, active, output)
}

func encodeProjects(raw json.RawMessage, active bool, output io.Writer) error {
	var projects []json.RawMessage
	if json.Unmarshal(raw, &projects) != nil {
		return fmt.Errorf("invalid projects reply")
	}
	if active {
		filtered := make([]json.RawMessage, 0, len(projects))
		for _, item := range projects {
			var project struct {
				Archived bool `json:"archived"`
			}
			if err := json.Unmarshal(item, &project); err != nil {
				return err
			}
			if !project.Archived {
				filtered = append(filtered, item)
			}
		}
		projects = filtered
	}
	return json.NewEncoder(output).Encode(projects)
}

// Agent results use the same authenticated daemon API as the desktop. Text
// stays on stdin and a session fence prevents a late run completing a new run.
func fenThreadCommand(args []string, output io.Writer) error {
	method := "board.local.call"
	scope := ""
	if len(args) > 0 && args[0] == "--cloud" {
		method = "board.call"
		args = args[1:]
	}
	if len(args) >= 2 && args[0] == "--scope" {
		scope, args = args[1], args[2:]
		if method != "board.local.call" || !boardScopeID.MatchString(scope) {
			return board.ErrInvalid
		}
		method = "board.agent.call"
	}
	// fen thread help [topic]: formats read on demand (FEN-857, FEN-862).
	if len(args) >= 1 && len(args) <= 2 && args[0] == "help" {
		text, ok := board.ThreadHelp(strings.Join(args[1:], ""))
		if !ok {
			return fmt.Errorf("no help on %q; topics: form, threads", args[1])
		}
		_, err := fmt.Fprintln(output, text)
		return err
	}
	// A thread run's short form (FEN-862): `fennec-terminal thread reply
	// resolved` from an agent the Mac scheduler started with a run handle.
	if board.ShortRunArgs(args) > 0 {
		h, ok, err := board.EnvRunHandle()
		if err != nil {
			return err
		}
		if ok {
			if scope == "" && h.Scope != "" && method == "board.local.call" {
				if !boardScopeID.MatchString(h.Scope) {
					return board.ErrInvalid
				}
				scope, method = h.Scope, "board.agent.call"
			}
			args, err = board.ExpandRunArgs(args, h, func() (board.Request, error) {
				return fenThreadRequest(method, scope, h.Project, h.Number)
			})
			if err != nil {
				return err
			}
		}
	}
	// fen thread threads <project>: the folder this computer mirrors the project's
	// threads into (THI-103); the board refreshes it on every change.
	if len(args) == 2 && args[0] == "threads" {
		socket, err := controlSocket()
		if err != nil {
			return err
		}
		var result struct {
			Path string `json:"path"`
		}
		if err := (control.Client{Socket: socket}).Call(context.Background(), "board.threads", map[string]string{"project": args[1], "scope": scope}, &result); err != nil {
			return err
		}
		_, err = fmt.Fprintln(output, result.Path)
		return err
	}
	// fen thread workspaces (alias: projects): list all workspaces.
	if len(args) == 1 && (args[0] == "workspaces" || args[0] == "projects") {
		return fenThreadProjects(method, scope, false, output)
	}
	// fen thread list <workspace>: every request of the workspace with its status.
	if len(args) == 2 && args[0] == "list" {
		return fenThreadList(method, scope, args[1], output)
	}
	// fen thread workspace|project|describe|icon: the workspace's description and icon (FEN-267, FEN-1133).
	if len(args) == 2 && (args[0] == "workspace" || args[0] == "project") || len(args) == 5 && args[0] == "describe" || (len(args) == 6 || len(args) == 7) && args[0] == "icon" {
		if args[0] == "workspace" {
			args = append([]string{"project"}, args[1:]...)
		}
		return fenThreadProject(method, scope, args, output)
	}
	if len(args) != 3 && len(args) != 6 && len(args) != 7 && !(len(args) == 5 && (args[0] == "form" || args[0] == "secret-use" || args[0] == "progress" || args[0] == "new")) {
		return fmt.Errorf("usage: fen thread [--cloud] read <workspace> <number> | help [form|threads] | progress <workspace> <number> <agent> <session> (text on stdin) | reply <workspace> <number> <agent> <session> <you|resolved|failed> (text on stdin) | reply <workspace> <number> <agent> <session> done <reason> (optional message on stdin) | new <workspace> <number> <agent> <session> (title line, then body, on stdin) | link <workspace> <number> <agent> <session> <KEY-n> [related|duplicate|none] | merge <workspace> <number> <agent> <session> <KEY-n> | released <workspace> <number> <agent> <session> <version> | workspace <workspace> | describe <workspace> <number> <agent> <session> (description on stdin) | icon <workspace> <number> <agent> <session> <file.svg> [colour] | threads <workspace> | list <workspace> | retry <workspace> <number>")
	}
	n, err := strconv.Atoi(args[2])
	if err != nil || n < 1 {
		return fmt.Errorf("invalid request number")
	}
	path := fmt.Sprintf("/v1/projects/%s/requests/%d", args[1], n)
	verb := "GET"
	var body any
	if (args[0] == "form" || args[0] == "secret-use") && len(args) == 5 {
		var input map[string]any
		if json.NewDecoder(io.LimitReader(os.Stdin, 64<<10)).Decode(&input) != nil {
			return board.ErrInvalid
		}
		input["agent"], input["session"] = args[3], args[4]
		body, verb, path = input, "POST", path+"/"+args[0]
	} else if args[0] == "progress" && len(args) == 5 {
		if !board.Agents[args[3]] {
			return fmt.Errorf("invalid agent")
		}
		text, err := io.ReadAll(io.LimitReader(os.Stdin, (64<<10)+1))
		if err != nil {
			return err
		}
		body = map[string]string{"agent": args[3], "session": args[4], "body": string(text), "key": board.IdempotencyKey()}
		verb = "POST"
		path += "/progress"
	} else if args[0] == "reply" && (len(args) == 6 && args[5] != board.Done || len(args) == 7 && args[5] == board.Done) {
		if !board.Agents[args[3]] {
			return fmt.Errorf("invalid agent")
		}
		text, err := io.ReadAll(io.LimitReader(os.Stdin, (64<<10)+1))
		if err != nil {
			return err
		}
		reply := map[string]string{"agent": args[3], "author": args[3], "session": args[4], "outcome": args[5], "body": string(text), "key": board.IdempotencyKey()}
		if args[5] == board.Done {
			// Closing needs a reason (FEN-220).
			if strings.TrimSpace(args[6]) == "" {
				return fmt.Errorf("thread reply ... done needs a reason")
			}
			reply["reason"] = args[6]
		}
		body = reply
		verb = "POST"
		path += "/complete"
	} else if args[0] == "new" && (len(args) == 5 || len(args) == 6) { // a sixth (tags, FEN-326) is ignored
		if !board.Agents[args[3]] {
			return fmt.Errorf("invalid agent")
		}
		text, err := io.ReadAll(io.LimitReader(os.Stdin, (64<<10)+1))
		if err != nil {
			return err
		}
		body = map[string]string{"agent": args[3], "session": args[4], "text": string(text)}
		verb = "POST"
		path += "/file"
	} else if (args[0] == "link" && len(args) >= 6) || (args[0] == "merge" && len(args) == 6) {
		link, err := fenThreadLink(args)
		if err != nil {
			return err
		}
		body = link
		verb = "POST"
		path += "/links"
	} else if args[0] == "released" && len(args) == 6 {
		if !board.Agents[args[3]] {
			return fmt.Errorf("invalid agent")
		}
		body = map[string]string{"agent": args[3], "session": args[4], "version": args[5]}
		verb = "POST"
		path += "/released"
	} else if args[0] == "retry" && len(args) == 3 {
		verb = "POST"
		path += "/retry"
	} else if args[0] != "read" || len(args) != 3 {
		return fmt.Errorf("invalid thread command")
	}
	socket, err := controlSocket()
	if err != nil {
		return err
	}
	client := control.Client{Socket: socket}
	var raw json.RawMessage
	err = client.Call(context.Background(), method, map[string]any{"method": verb, "path": path, "body": body, "scope": scope}, &raw)
	if err != nil {
		return err
	}
	if args[0] == "form" || args[0] == "secret-use" {
		return json.NewEncoder(output).Encode(raw)
	}
	var request board.Request
	if json.Unmarshal(raw, &request) != nil || request.Number < 1 {
		return fmt.Errorf("invalid request reply")
	}
	return json.NewEncoder(output).Encode(board.RequestForAgent(request))
}

// fenThreadRequest reads one request through the daemon, as `thread read`.
func fenThreadRequest(method, scope, project string, number int) (board.Request, error) {
	socket, err := controlSocket()
	if err != nil {
		return board.Request{}, err
	}
	var raw json.RawMessage
	path := fmt.Sprintf("/v1/projects/%s/requests/%d", project, number)
	if err := (control.Client{Socket: socket}).Call(context.Background(), method, map[string]any{"method": "GET", "path": path, "scope": scope}, &raw); err != nil {
		return board.Request{}, err
	}
	var request board.Request
	if json.Unmarshal(raw, &request) != nil || request.Number < 1 {
		return board.Request{}, fmt.Errorf("invalid request reply")
	}
	return request, nil
}

// fenThreadLink is the body of `fen thread link|merge`|merge`: the run working on a
// request links it to another request of its project, or merges it into one.
func fenThreadLink(args []string) (map[string]any, error) {
	if !board.Agents[args[3]] {
		return nil, fmt.Errorf("invalid agent")
	}
	ref := strings.TrimPrefix(args[5], "#")
	if dash := strings.LastIndexByte(ref, '-'); dash >= 0 {
		ref = ref[dash+1:]
	}
	to, err := strconv.Atoi(ref)
	if err != nil || to < 1 {
		return nil, fmt.Errorf("%q is not a request reference (use KEY-n)", args[5])
	}
	kind := board.LinkRelated
	if args[0] == "merge" {
		kind = board.LinkDuplicate
	} else if len(args) == 7 {
		switch args[6] {
		case board.LinkRelated, board.LinkDuplicate:
			kind = args[6]
		case "none", "remove":
			kind = ""
		default:
			return nil, fmt.Errorf("unknown link kind %q (related, duplicate or none)", args[6])
		}
	}
	return map[string]any{"number": to, "kind": kind, "author": args[3], "agent": args[3], "session": args[4]}, nil
}

// fenThreadList prints `fen thread list`: the project's requests with their
// status, through the same daemon call as the other thread commands.
func fenThreadList(method, scope, project string, output io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), cloudBoardWaitTimeout+15*time.Second)
	defer cancel()
	if err := ensureControl(ctx); err != nil {
		return err
	}
	socket, err := controlSocket()
	if err != nil {
		return err
	}
	client := control.Client{Socket: socket}
	get := func(path string, into any) error {
		var raw json.RawMessage
		if err := callBoardCloudWait(ctx, client, method, map[string]any{"method": "GET", "path": path, "scope": scope}, &raw); err != nil {
			return err
		}
		if json.Unmarshal(raw, into) != nil {
			return fmt.Errorf("invalid thread reply")
		}
		return nil
	}
	var p board.Project
	if err := get("/v1/projects/"+project, &p); err != nil {
		return err
	}
	var list []board.Summary
	if err := get("/v1/projects/"+project+"/requests", &list); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(board.ThreadItems(p, list))
}

// fenThreadProject runs `fen thread project|// fen thread project|describe|icon:|icon` through the daemon:
// the SVG is rendered here, and the board checks that the run owns the
// request.
func fenThreadProject(method, scope string, args []string, output io.Writer) error {
	verb, path := "GET", "/v1/projects/"+args[1]
	var body map[string]any
	if args[0] != "project" {
		n, err := strconv.Atoi(args[2])
		if err != nil || n < 1 {
			return fmt.Errorf("invalid request number")
		}
		if !board.Agents[args[3]] {
			return fmt.Errorf("invalid agent")
		}
		verb, path = "POST", fmt.Sprintf("%s/requests/%d/project", path, n)
		body = map[string]any{"agent": args[3], "session": args[4]}
		if args[0] == "// fen thread project|describe|icon:" {
			text, err := io.ReadAll(io.LimitReader(os.Stdin, (64<<10)+1))
			if err != nil {
				return err
			}
			body["description"] = string(text)
		} else {
			color := board.DefaultIconColor(args[1])
			if len(args) == 7 {
				color = args[6]
			}
			light, dark, err := board.IconFromFile(args[5], color)
			if err != nil {
				return err
			}
			body["icon"], body["icon_dark"] = light, dark
		}
	}
	socket, err := controlSocket()
	if err != nil {
		return err
	}
	var p board.Project
	if err := (control.Client{Socket: socket}).Call(context.Background(), method, map[string]any{"method": verb, "path": path, "body": body, "scope": scope}, &p); err != nil {
		return err
	}
	if p.ID == "" {
		return fmt.Errorf("invalid project reply")
	}
	return json.NewEncoder(output).Encode(board.ProjectInfoFor(p))
}
