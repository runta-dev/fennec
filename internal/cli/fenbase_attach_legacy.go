// Legacy attach protocol retained from origin/main for CLI compatibility.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fennec/fenbase"
	"fennec/internal/agentservice"
	"fennec/internal/control"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/google/uuid"
)

func legacyFenbaseAttach(arguments []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet("fen attach --fenbase", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	after := flags.Uint64("after", 0, "last applied durable event sequence")
	jsonOutput := flags.Bool("json", false, "emit durable events as JSON")
	insecure := flags.Bool("insecure-loopback", false, "allow loopback without TLS")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return errors.New("usage: fen attach --fenbase [--after sequence] [--json] <session-id>; set FENBASE_URI")
	}
	session := flags.Arg(0)
	identity, err := uuid.Parse(session)
	if err != nil {
		return errors.New("invalid Fenbase session ID")
	}
	session = identity.String()
	uri, err := fenbase.ParseURI(os.Getenv("FENBASE_URI"), *insecure)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	lines := make(chan string)
	inputErrors := make(chan error, 1)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-ctx.Done():
				return
			}
		}
		inputErrors <- scanner.Err()
	}()
	cursor := *after
	displayed := map[string]string{}
	delay := time.Second
	for {
		client, err := fenbase.Dial(ctx, uri)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, fenbase.ErrAuthentication) || strings.Contains(err.Error(), "does not support") || strings.Contains(err.Error(), "invalid challenge") {
				return err
			}
		} else {
			callCtx, stop := context.WithTimeout(ctx, 20*time.Second)
			var attached agentservice.AttachResult
			err = client.Call(callCtx, "session.attach", session, agentservice.AttachParams{After: cursor}, &attached)
			stop()
			if err != nil {
				client.Close()
				var fault *control.Fault
				if errors.As(err, &fault) && !fault.Retryable {
					return err
				}
				if ctx.Err() != nil {
					return nil
				}
			} else {
				if !*jsonOutput {
					fmt.Fprintf(output, "Attached at sequence %d. /approve <request> <decision>, /interrupt <turn>, /operation <id>, /quit\n", attached.Cursor)
					for _, request := range attached.Pending {
						legacyPrintFenbaseApproval(output, request)
					}
				}
				delay = time.Second
				finished, failure := legacyFollowFenbase(ctx, client, session, lines, inputErrors, output, *jsonOutput, &cursor, displayed, attached.Cursor)
				client.Close()
				if failure != nil {
					return failure
				}
				if finished {
					return nil
				}
			}
		}
		if !*jsonOutput {
			fmt.Fprintf(output, "Reconnecting after sequence %d…\n", cursor)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		delay = min(2*delay, 10*time.Second)
	}
}

func legacyFollowFenbase(ctx context.Context, client *fenbase.Client, session string, lines <-chan string, inputErrors <-chan error, output io.Writer, jsonOutput bool, cursor *uint64, displayed map[string]string, boundary uint64) (bool, error) {
	diagnostics := output
	if jsonOutput {
		diagnostics = os.Stderr
	}
	for {
		select {
		case <-ctx.Done():
			return true, nil
		case line, open := <-lines:
			if !open {
				return true, <-inputErrors
			}
			if line == "/quit" {
				return true, nil
			}
			method, params, err := legacyFenbaseInput(line)
			if err != nil {
				fmt.Fprintln(diagnostics, err)
				continue
			}
			callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			var response json.RawMessage
			err = client.Call(callCtx, method, session, params, &response)
			cancel()
			if err != nil {
				fmt.Fprintln(diagnostics, err)
			} else if !jsonOutput {
				fmt.Fprintln(output, string(response))
			}
		case message, open := <-client.Events():
			if !open {
				return false, nil
			}
			if message.Session != session || message.Type != "session.output" {
				continue
			}
			var event agentservice.SessionEvent
			if err := json.Unmarshal(message.Data, &event); err != nil {
				return true, err
			}
			if event.Sequence <= *cursor {
				continue
			}
			if event.Sequence != *cursor+1 {
				return true, errors.New("session event sequence gap")
			}
			if !jsonOutput && event.Sequence <= boundary && strings.HasPrefix(event.Kind, "request.") {
				*cursor = event.Sequence
				continue
			}
			if err := legacyPrintFenbaseEvent(output, event, jsonOutput, displayed); err != nil {
				return true, err
			}
			*cursor = event.Sequence
		}
	}
}

func legacyFenbaseInput(line string) (string, map[string]string, error) {
	parts := strings.Fields(line)
	if len(parts) > 0 {
		switch parts[0] {
		case "/approve":
			if len(parts) != 3 {
				return "", nil, errors.New("usage: /approve <request-id> <reject|allow_once>")
			}
			return "session.respond", map[string]string{"request_id": parts[1], "decision": parts[2]}, nil
		case "/interrupt":
			if len(parts) != 2 {
				return "", nil, errors.New("usage: /interrupt <turn-id> (from /runtime)")
			}
			return "session.interrupt", map[string]string{"turn": parts[1]}, nil
		case "/operation":
			if len(parts) != 2 {
				return "", nil, errors.New("usage: /operation <operation-id>")
			}
			return "session.operation", map[string]string{"operation_id": parts[1]}, nil
		case "/request":
			if len(parts) != 2 {
				return "", nil, errors.New("usage: /request <request-id>")
			}
			return "session.request", map[string]string{"request_id": parts[1]}, nil
		case "/runtime":
			return "session.runtime", nil, nil
		}
	}
	return "session.send", map[string]string{"text": line, "operation_id": uuid.NewString()}, nil
}

func legacyPrintFenbaseApproval(output io.Writer, request agentservice.PendingRequest) {
	fmt.Fprintf(output, "Approval %s (%s): %s\n", request.ID, request.Method, strings.Join(request.Choices, ", "))
}

func legacyPrintFenbaseEvent(output io.Writer, event agentservice.SessionEvent, jsonOutput bool, displayed map[string]string) error {
	if jsonOutput {
		return json.NewEncoder(output).Encode(event)
	}
	switch event.Kind {
	case "turn.started", "turn.completed", "item.updated":
		var value agentservice.TurnItem
		if err := json.Unmarshal(event.Data, &value); err != nil {
			return err
		}
		if event.Kind == "turn.completed" {
			clear(displayed)
			_, err := fmt.Fprintf(output, "\nTurn %s completed\n", value.Turn)
			return err
		}
		if value.Item != nil && value.Item.Kind != "user" && value.Item.Text != "" {
			key := value.Turn + "/" + value.ItemID
			text := value.Item.Text
			if value.Delta {
				displayed[key] += text
			} else {
				text = strings.TrimPrefix(text, displayed[key])
				displayed[key] = value.Item.Text
			}
			text = strings.Map(func(character rune) rune {
				if unicode.IsControl(character) && character != '\n' && character != '\t' {
					return -1
				}
				return character
			}, text)
			_, err := fmt.Fprint(output, text)
			return err
		}
	case "request.pending":
		var request agentservice.PendingRequest
		if err := json.Unmarshal(event.Data, &request); err != nil {
			return err
		}
		legacyPrintFenbaseApproval(output, request)
	case "request.resolved", "request.expired":
		var request agentservice.PendingRequest
		if err := json.Unmarshal(event.Data, &request); err != nil {
			return err
		}
		_, err := fmt.Fprintf(output, "Approval %s: %s\n", request.ID, request.State)
		return err
	}
	return nil
}
