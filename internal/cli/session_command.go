package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/sessiondownload"
	"fennec/internal/sessionid"
	"flag"
	"fmt"
	"io"
	"slices"

	"fennec/internal/control"
)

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

const sessionHelp = "Usage: fen session download [-o <file>] [--max-bytes N] [--force] <session-id> <remote-path>"

func fenSessionCommand(args []string, output io.Writer) error {
	return runSessionCommand(args, output, newSessionCaller())
}

func runSessionCommand(args []string, output io.Writer, call sessionCaller) (err error) {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		_, err = fmt.Fprintln(output, sessionHelp)
		return err
	}
	asJSON := slices.Contains(args, "--json")
	defer func() {
		var e *sessionCommandError
		if errors.As(err, &e) {
			e.json = asJSON
		}
	}()
	invalid := func() error { return &sessionCommandError{code: "invalid_input", message: sessionHelp, exit: 2} }
	if args[0] != "download" {
		return invalid()
	}
	flags := flag.NewFlagSet("download", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var r sessionDownloadRequest
	flags.StringVar(&r.output, "o", "", "destination")
	flags.StringVar(&r.output, "output", "", "destination")
	flags.Int64Var(&r.maxBytes, "max-bytes", sessiondownload.DefaultMaxBytes, "maximum file size")
	flags.BoolVar(&r.force, "force", false, "replace existing file")
	flags.Bool("json", false, "JSON output")
	var inputs []string
	for rest := args[1:]; len(rest) > 0; {
		if e := flags.Parse(rest); e != nil {
			return invalid()
		}
		parsed := len(rest) - flags.NArg()
		if parsed > 0 && rest[parsed-1] == "--" {
			inputs = append(inputs, flags.Args()...)
			break
		}
		if flags.NArg() == 0 {
			break
		}
		inputs = append(inputs, flags.Arg(0))
		rest = flags.Args()[1:]
	}
	if len(inputs) != 2 || !sessionid.Valid(inputs[0]) || r.maxBytes <= 0 {
		return invalid()
	}
	r.session, r.path = inputs[0], inputs[1]
	ctx, cancel := context.WithTimeout(context.Background(), downloadTimeoutFor(r.maxBytes))
	defer cancel()
	return runSessionDownload(ctx, call, r, output)
}

func newSessionCaller() sessionCaller {
	var client *control.Client
	return func(ctx context.Context, method string, params map[string]any, into any) error {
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
		return callSessionControl(ctx, *client, method, params, into)
	}
}

func callSessionControl(ctx context.Context, client control.Client, method string, params map[string]any, into any) error {
	return client.Call(ctx, method, params, into)
}
