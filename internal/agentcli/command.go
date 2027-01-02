// Package agentcli implements fennec-server agent on the cloud computer.
package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"fennec/internal/agent"
	"fennec/internal/chatlog"
	"fennec/internal/runtime"
	"fennec/internal/sessionid"
)

const help = `fennec-server agent COMMAND [options]

  create [AGENT] [--model MODEL] [--prompt TEXT|-]    Start a session (default codex)
  list                                                List live agent sessions
  status SESSION                                      Show session and turn state
  follow-up SESSION TEXT|-                            Start another turn
  steer SESSION TEXT|-                                Send during a working turn
  read SESSION                                        Read the visible screen
  stream SESSION [--offset N] [--once] [--screen]     Follow changes as JSON lines
  stop SESSION                                        End the session

Use --agent NAME or --session ID in place of a positional name or ID.
Use --prompt TEXT for a message, or --prompt - to read up to 16384 bytes from stdin.
Only codex and claude accept --model. Other agents use their configured model.
Stream starts at byte 0. Resume with the last transcript offset. --once reads
available data and exits. --screen follows the screen, the default for grok,
opencode and zcode. Ctrl+C stops the stream and leaves the session running.
`

type options struct {
	command, target, model, prompt string
	once, screen                   bool
	offset                         int64
}

// Command writes only help or JSON to stdout. The caller reports errors once.
func Command(ctx context.Context, r *runtime.LocalRuntime, args []string, in io.Reader, out io.Writer) error {
	o, err := parse(args, in)
	if errors.Is(err, flag.ErrHelp) {
		_, err = io.WriteString(out, help)
		return err
	}
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	if o.command == "create" {
		return create(ctx, r, o, enc)
	}
	sessions, err := list(ctx, r, o.target)
	if err != nil {
		return err
	}
	if o.command == "list" {
		return enc.Encode(sessions)
	}
	if len(sessions) == 0 {
		return errors.New("agent session not found")
	}
	if len(sessions) != 1 {
		return errors.New("ambiguous agent session ID")
	}
	s := sessions[0]
	switch o.command {
	case "status":
		return enc.Encode(s)
	case "follow-up", "steer":
		receipt, err := send(ctx, r, s, o.command, o.prompt)
		if err != nil {
			return err
		}
		return enc.Encode(receipt)
	case "read":
		event, err := screen(ctx, r, s)
		if err != nil {
			return err
		}
		return enc.Encode(event)
	case "stream":
		err := stream(ctx, r, s, o, chatlog.Local(), enc)
		if errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	case "stop":
		t, err := r.Stop(ctx, s.Address, s.ID)
		if err != nil {
			return err
		}
		return enc.Encode(summary(t))
	}
	return errors.New("unknown agent command")
}

func parse(args []string, in io.Reader) (options, error) {
	var o options
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" {
		return o, flag.ErrHelp
	}
	o.command, args = args[0], args[1:]
	fs := flag.NewFlagSet("agent "+o.command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	setTarget := func(value string) error {
		if value == "" || o.target != "" {
			return errors.New("provide exactly one agent or session")
		}
		o.target = value
		return nil
	}
	switch o.command {
	case "create":
		fs.Func("agent", "cloud agent name", setTarget)
		fs.StringVar(&o.model, "model", "", "session model")
	case "list":
	case "follow-up", "steer", "status", "read", "stop", "stream":
		fs.Func("session", "Fennec session ID", setTarget)
	default:
		return o, errors.New("unknown command, see fennec-server agent --help")
	}
	if o.command == "stream" {
		fs.BoolVar(&o.once, "once", false, "read available data and exit")
		fs.BoolVar(&o.screen, "screen", false, "follow the terminal screen")
		fs.Int64Var(&o.offset, "offset", 0, "transcript byte offset")
	}
	message := o.command == "create" || o.command == "follow-up" || o.command == "steer"
	var prompts []string
	if message {
		fs.Func("prompt", "message or - for stdin", func(value string) error {
			prompts = append(prompts, value)
			return nil
		})
	}
	// Also allow flags after the session ID, as in "stream ID --once".
	if o.command != "list" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		if err := setTarget(args[0]); err != nil {
			return o, err
		}
		args = args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	rest := fs.Args()
	if o.target == "" && len(rest) > 0 && o.command != "list" {
		if err := setTarget(rest[0]); err != nil {
			return o, err
		}
		rest = rest[1:]
	}
	if o.command == "create" {
		if o.target == "" {
			o.target = "codex"
		}
		if !slices.Contains(agent.CloudAgentIDs(), o.target) {
			return o, fmt.Errorf("choose an agent from %s", strings.Join(agent.CloudAgentIDs(), ", "))
		}
		if o.model != "" {
			if o.target != "codex" && o.target != "claude" {
				return o, errors.New("--model is supported only for codex and claude")
			}
			if len(o.model) > 80 || strings.ContainsAny(o.model, "\x00\r\n") || strings.HasPrefix(o.model, "-") || strings.TrimSpace(o.model) == "" {
				return o, errors.New("invalid model name")
			}
		}
	} else if o.command != "list" && !sessionid.Valid(o.target) {
		return o, errors.New("a valid Fennec session ID is required")
	}
	if o.offset < 0 || o.screen && o.offset != 0 {
		return o, errors.New("--offset must be non-negative and requires transcript mode")
	}
	prompts = append(prompts, rest...)
	if len(prompts) == 0 && (o.command == "create" || !message) {
		return o, nil
	}
	if !message || len(prompts) != 1 {
		return o, errors.New("unexpected arguments, see fennec-server agent --help")
	}
	var err error
	o.prompt, err = readPrompt(prompts[0], in)
	return o, err
}

func readPrompt(text string, in io.Reader) (string, error) {
	if text == "-" {
		data, err := io.ReadAll(io.LimitReader(in, runtime.MaxSendBytes+1))
		if err != nil {
			return "", err
		}
		text = string(data)
	}
	if !runtime.ValidSendInput(text) || !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("provide a nonblank UTF-8 message of at most %d bytes without NUL", runtime.MaxSendBytes)
	}
	return text, nil
}

func create(ctx context.Context, r *runtime.LocalRuntime, o options, enc *json.Encoder) error {
	req := runtime.LocalLaunch{Agent: o.target, Device: os.Getenv("FENNEC_MAC_DEVICE")}
	if o.model != "" {
		req.Arguments = []string{"--model", o.model}
	}
	dir, err := runtime.AllocateSessionDirectory(r.Home, req)
	if err != nil {
		return err
	}
	req.ID = filepath.Base(dir)
	t, err := r.Launch(ctx, req)
	if err != nil {
		return fmt.Errorf("session %s: %w", req.ID, err)
	}
	s := summary(t)
	s.Cwd = dir
	// Keep even the first prompt out of the launch journal and process argv.
	// A failed submission must leave the ID available for inspection.
	if o.prompt != "" {
		receipt, err := send(ctx, r, s, "create", o.prompt)
		if err != nil {
			return fmt.Errorf("created session %s, check it before retrying: %w", s.ID, err)
		}
		return enc.Encode(receipt)
	}
	return enc.Encode(s)
}
