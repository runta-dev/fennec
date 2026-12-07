package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/control"
	"fennec/internal/fenbaselink"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

const fenbaseHelp = `fen fenbase — connect the CLI, Fennec Desktop and the menu bar to a Fenbase server

Connection string: fennec://user:pass@host[:port]/workspace (default port 7443)
Every command reads it from, in order: --uri, FENBASE_URI, the settings file
(~/.config/fennec/fenbase.json, or FENBASE_CONFIG), which connect writes.

  fen fenbase connect [--insecure-loopback] [--password-stdin] [--offline] [URI | -]
      Verify and save the connection for the CLI, Desktop and the menu bar.
      With - (or no URI) the connection string is read from stdin. With
      --password-stdin the URI omits the password and stdin supplies it.
  fen fenbase status [--uri URI] [--json]
  fen fenbase disconnect
  fen fenbase call [--uri URI] --op OPERATION [--session ID] [--json JSON | --json-file FILE]
  fen attach --fenbase [--uri URI] [--after N] [--json] <session-id>
`

func fenbaseCommand(arguments []string, input io.Reader, output io.Writer) error {
	if len(arguments) == 0 || arguments[0] == "--help" || arguments[0] == "-h" || arguments[0] == "help" {
		_, err := io.WriteString(output, fenbaseHelp)
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	switch arguments[0] {
	case "connect":
		return fenbaseConnect(home, arguments[1:], input, output)
	case "status":
		return fenbaseStatus(home, arguments[1:], output)
	case "disconnect":
		if len(arguments) != 1 {
			return errors.New("usage: fen fenbase disconnect")
		}
		if err := fenbaselink.Clear(home); err != nil {
			return err
		}
		notifyDaemonFenbase()
		_, err := fmt.Fprintln(output, "Disconnected from Fenbase.")
		return err
	case "call":
		return fenbaseCall(home, arguments[1:], output)
	}
	return fmt.Errorf("unknown fen fenbase command %q; run fen fenbase --help", arguments[0])
}

func fenbaseConnect(home string, arguments []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet("fen fenbase connect", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	insecure := flags.Bool("insecure-loopback", false, "allow loopback without TLS")
	passwordStdin := flags.Bool("password-stdin", false, "read the password from stdin")
	offline := flags.Bool("offline", false, "save without verifying the server is reachable")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() > 1 {
		return errors.New("usage: fen fenbase connect [--insecure-loopback] [--password-stdin] [--offline] [URI | -]")
	}
	raw := flags.Arg(0)
	reader := bufio.NewReader(io.LimitReader(input, 4096))
	readLine := func() string {
		line, _ := reader.ReadString('\n')
		return strings.TrimRight(line, "\r\n")
	}
	if raw == "" || raw == "-" {
		if *passwordStdin {
			return errors.New("--password-stdin needs the URI as an argument")
		}
		raw = readLine()
	} else if *passwordStdin {
		var err error
		if raw, err = fenbaselink.WithPassword(raw, readLine()); err != nil {
			return err
		}
	}
	settings := fenbaselink.Settings{URI: raw, InsecureLoopback: *insecure, Origin: "manual"}
	if _, err := settings.Target(); err != nil {
		return err
	}
	if !*offline {
		status, err := verifyFenbase(settings, 15*time.Second)
		if err != nil {
			return fmt.Errorf("could not connect to %s: %w (use --offline to save anyway)", status.Target, err)
		}
	}
	if err := fenbaselink.Save(home, settings); err != nil {
		return err
	}
	notifyDaemonFenbase()
	_, err := fmt.Fprintf(output, "Connected to %s. The CLI, Fennec Desktop and the menu bar now use this Fenbase server.\n", fenbaselink.Redact(settings.URI))
	return err
}

// verifyFenbase completes one authenticated connection, then closes it.
func verifyFenbase(settings fenbaselink.Settings, timeout time.Duration) (fenbaselink.Status, error) {
	link, err := fenbaselink.New(settings)
	if err != nil {
		return fenbaselink.Status{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	link.Start(ctx)
	defer link.Close()
	_, err = link.Wait(ctx)
	return link.Status(), err
}

func fenbaseStatus(home string, arguments []string, output io.Writer) error {
	flags := flag.NewFlagSet("fen fenbase status", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	uri := flags.String("uri", "", "fennec connection URI")
	insecure := flags.Bool("insecure-loopback", false, "allow loopback without TLS")
	jsonOutput := flags.Bool("json", false, "print JSON")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	settings, err := fenbaselink.Resolve(home, *uri, *insecure)
	if errors.Is(err, fenbaselink.ErrNotConfigured) {
		if *jsonOutput {
			return json.NewEncoder(output).Encode(map[string]any{"configured": false})
		}
		_, err = fmt.Fprintln(output, "Not connected to Fenbase. Run fen fenbase connect.")
		return err
	}
	if err != nil {
		return err
	}
	status, verifyErr := verifyFenbase(settings, 15*time.Second)
	if status.Target == "" {
		return verifyErr
	}
	if *jsonOutput {
		return json.NewEncoder(output).Encode(map[string]any{"configured": true, "status": status})
	}
	line := fmt.Sprintf("%s (%s): %s", status.Target, settings.Source, status.State)
	if status.Error != "" {
		line += " — " + status.Error
	}
	_, err = fmt.Fprintln(output, line)
	return err
}

func fenbaseCall(home string, arguments []string, output io.Writer) error {
	flags := flag.NewFlagSet("fen fenbase call", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	uri := flags.String("uri", "", "fennec connection URI")
	insecure := flags.Bool("insecure-loopback", false, "allow loopback without TLS")
	operation := flags.String("op", "", "protocol operation")
	session := flags.String("session", "", "session ID")
	inline := flags.String("json", "{}", "operation JSON")
	file := flags.String("json-file", "", "operation JSON file")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if *operation == "" || flags.NArg() != 0 {
		return errors.New("usage: fen fenbase call [--uri URI] --op OPERATION [--session ID] [--json JSON | --json-file FILE]")
	}
	if *operation == "session.attach" {
		return errors.New("use fen attach --fenbase to follow a session")
	}
	data := []byte(*inline)
	if *file != "" {
		var err error
		if data, err = os.ReadFile(*file); err != nil {
			return err
		}
	}
	var params json.RawMessage
	if err := json.Unmarshal(data, &params); err != nil {
		return errors.New("invalid operation JSON")
	}
	settings, err := fenbaselink.Resolve(home, *uri, *insecure)
	if err != nil {
		return err
	}
	link, err := fenbaselink.New(settings)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	link.Start(ctx)
	defer link.Close()
	var result json.RawMessage
	if err := link.Call(ctx, *operation, *session, params, &result); err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(result)
}

// notifyDaemonFenbase asks a running daemon to reload the saved connection so
// Desktop and the menu bar switch at once. Without a daemon there is nothing
// to tell: it reads the settings file when it starts.
func notifyDaemonFenbase() {
	socket, err := controlSocket()
	if err != nil {
		return
	}
	if _, err := os.Stat(socket); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = (control.Client{Socket: socket}).Call(ctx, "fenbase.reload", map[string]any{}, nil)
}
