package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/control"
	"fennec/internal/launcher"
	"fennec/internal/sessionid"
	"fennec/internal/setup"
	"fmt"
	"io"
	"os"
	"time"
)

// Agent account/login hooks are replaced in tests so they never talk to a real
// daemon or credential store.
var (
	agentEnsureControl = ensureControl
	agentControlSocket = controlSocket
	agentControlCall   = func(ctx context.Context, socket, method string, params any, into any) error {
		return (control.Client{Socket: socket}).Call(ctx, method, params, into)
	}
)

func fenAgentLogin(args []string, output io.Writer) error {
	jsonOutput := len(args) > 0 && args[len(args)-1] == "--json"
	if jsonOutput {
		args = args[:len(args)-1]
	}
	if len(args) >= 2 && args[0] == "account" {
		if len(args) > 3 {
			return fmt.Errorf("usage: fen agent account <agent> [local|cloud]")
		}
		location := "local"
		if len(args) == 3 {
			location = args[2]
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := agentEnsureControl(ctx); err != nil {
			return err
		}
		socket, err := agentControlSocket()
		if err != nil {
			return err
		}
		var view setup.NativeAccountView
		if err = agentControlCall(ctx, socket, "agent.account.get", map[string]any{"agent": args[1], "location": location, "refresh": true}, &view); err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(view)
	}
	if len(args) >= 2 && args[0] == "logout" {
		if len(args) > 3 {
			return fmt.Errorf("usage: fen agent logout <agent> [local|cloud] [--json]")
		}
		location := "local"
		if len(args) == 3 {
			location = args[2]
		}
		if location != "local" && location != "cloud" {
			return fmt.Errorf("usage: fen agent logout <agent> [local|cloud] [--json]")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := agentEnsureControl(ctx); err != nil {
			return err
		}
		socket, err := agentControlSocket()
		if err != nil {
			return err
		}
		var view setup.NativeAccountView
		if err = agentControlCall(ctx, socket, "agent.account.logout", map[string]any{"agent": args[1], "location": location}, &view); err != nil {
			return err
		}
		if jsonOutput {
			return json.NewEncoder(output).Encode(view)
		}
		place := "This Mac"
		if location == "cloud" {
			place = "the cloud computer"
		}
		_, err = fmt.Fprintf(output, "Signed out of %s on %s.\n", args[1], place)
		return err
	}
	if len(args) < 2 || len(args) > 3 || !map[string]bool{"login": true, "finish": true, "cancel": true}[args[0]] {
		return fmt.Errorf("usage: fen agent login <agent> [session-id] [--json] | fen agent logout <agent> [local|cloud] [--json] | fen agent account <agent> [local|cloud] | fen agent finish|cancel <agent> <session-id>")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	id := ""
	if len(args) == 3 {
		id = args[2]
	} else if args[0] == "login" {
		id, err = sessionid.Allocate(home)
		if err != nil {
			return err
		}
	}
	if err = (setup.NativeLogin{Agent: args[1], ID: id}).Validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err = agentEnsureControl(ctx); err != nil {
		return err
	}
	socket, err := agentControlSocket()
	if err != nil {
		return err
	}
	params := map[string]string{"agent": args[1], "session_id": id}
	operation := args[0]
	if operation == "login" {
		operation = "start"
	}
	if operation != "start" {
		var state any
		if err = agentControlCall(ctx, socket, "agent.login."+operation, params, &state); err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(state)
	}
	// Explicit cloud sign-in: copy a Mac login when one exists; otherwise use
	// the device-code / cloud login session below.
	if len(args) == 2 {
		var copied setup.NativeAccountView
		if err = agentControlCall(ctx, socket, "agent.account.cloud_sign_in", map[string]any{"agent": args[1]}, &copied); err == nil {
			if jsonOutput {
				return json.NewEncoder(output).Encode(copied)
			}
			account := args[1]
			if len(copied.Accounts) > 0 && copied.Accounts[0].Email != "" {
				account = copied.Accounts[0].Email
			}
			_, err = fmt.Fprintf(output, "Using %s on the cloud computer.\n", account)
			return err
		}
		var fault *control.Fault
		if !errors.As(err, &fault) || fault.Code != "device_code_required" {
			return err
		}
	}
	var receipt launcher.LaunchReceipt
	if err = agentControlCall(ctx, socket, "agent.login.start", params, &receipt); err != nil {
		return fmt.Errorf("login %s was not confirmed: %w", id, err)
	}
	if jsonOutput || !isTerminal(os.Stdin) {
		return json.NewEncoder(output).Encode(receipt)
	}
	attachErr := fenCommand([]string{"attach", receipt.SessionID}, output)
	finish, done := context.WithTimeout(context.Background(), 30*time.Second)
	defer done()
	var state struct {
		SignedIn bool `json:"signed_in"`
	}
	if err = agentControlCall(finish, socket, "agent.login.finish", params, &state); err != nil {
		return err
	}
	if state.SignedIn {
		return nil
	}
	// Ctrl+C detaches a regular session; leaving this explicit login workflow
	// cancels its pending authorization so a late callback cannot change identity.
	var result any
	if err = agentControlCall(finish, socket, "agent.login.cancel", params, &result); err != nil {
		return err
	}
	if attachErr != nil {
		return attachErr
	}
	return fmt.Errorf("sign-in was not completed")
}
