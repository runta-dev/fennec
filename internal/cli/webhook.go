package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"flag"
	"io"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
)

const webhookHelp = `Usage: fen webhook add --url <https-url> [--workspace <id>] [--events <csv>]
                [--auth hmac|bearer] [--secret-file <path> | --secret <value>]
       fen webhook list
       fen webhook test <id>
       fen webhook rm <id>
Events default to idle,failed,stopped. Include working to receive starts too.
Each change sends one session.<state> event. An idle session may have a report or a question.
All commands return JSON. Omit --workspace for the whole account. A secret defaults to HMAC.
Use --secret-file to keep secrets out of shell history and process arguments.
`

type webhookFlags struct {
	url, secret, file, auth, events string
}

func (w *webhookFlags) bind(f *flag.FlagSet, prefix string) {
	f.StringVar(&w.url, prefix+"url", "", "")
	f.StringVar(&w.secret, prefix+"secret", "", "")
	f.StringVar(&w.file, prefix+"secret-file", "", "")
	f.StringVar(&w.auth, prefix+"auth", "", "")
	f.StringVar(&w.events, prefix+"events", "", "")
}

func (w webhookFlags) config(workspace string) (board.WebhookConfig, error) {
	c := board.WebhookConfig{URL: w.url, Secret: w.secret, Auth: w.auth, Workspace: workspace}
	if w.file != "" {
		if w.secret != "" {
			return c, errors.New("choose one webhook secret source")
		}
		file, err := os.Open(w.file)
		if err != nil {
			return c, errors.New("cannot open webhook secret file")
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, 4099))
		c.Secret = strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
		if err != nil || c.Secret == "" {
			return c, errors.New("cannot read a nonempty webhook secret")
		}
	}
	if w.events != "" {
		for _, event := range strings.Split(w.events, ",") {
			c.Events = append(c.Events, strings.TrimSpace(event))
		}
	}
	if c.Validate() != nil {
		return c, errors.New("invalid webhook URL, workspace, authentication or event filter")
	}
	return c, nil
}

func runWebhookCommand(args []string, out io.Writer, call sessionCaller) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		_, err := io.WriteString(out, webhookHelp)
		return err
	}
	action, args := args[0], args[1:]
	jsonErrors := len(args) > 0 && args[len(args)-1] == "--json"
	if jsonErrors {
		args = args[:len(args)-1]
	}
	invalid := func(msg string) error {
		return &sessionCommandError{code: "invalid_input", exit: 2, message: msg, json: jsonErrors}
	}
	params := map[string]any{"method": "GET", "path": "/v1/webhooks"}
	switch action {
	case "add":
		f := flag.NewFlagSet(action, flag.ContinueOnError)
		f.SetOutput(io.Discard)
		var w webhookFlags
		w.bind(f, "")
		workspace := f.String("workspace", "", "")
		if f.Parse(args) != nil || f.NArg() != 0 {
			return invalid("run fen webhook --help")
		}
		empty := false
		f.Visit(func(v *flag.Flag) {
			if v.Value.String() == "" {
				empty = true
			}
		})
		if empty {
			return invalid("webhook flags need nonempty values")
		}
		c, err := w.config(*workspace)
		if err != nil {
			return invalid(err.Error())
		}
		params["method"], params["body"] = "POST", c
	case "list":
		if len(args) != 0 {
			return invalid("run fen webhook --help")
		}
	case "test", "rm":
		if len(args) != 1 || uuid.Validate(args[0]) != nil {
			return invalid("supply a webhook ID from fen webhook list")
		}
		path := "/v1/webhooks/" + args[0]
		if action == "test" {
			params["method"], params["path"] = "POST", path+"/test"
		} else {
			params["method"], params["path"] = "DELETE", path
		}
	default:
		return invalid("run fen webhook --help")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var raw json.RawMessage
	if err := call(ctx, "board.call", params, &raw); err != nil {
		return &sessionCommandError{code: "operation_failed", exit: 1, message: "Webhook operation failed. Check the ID, connection and board version.", json: jsonErrors}
	}
	return json.NewEncoder(out).Encode(raw)
}
