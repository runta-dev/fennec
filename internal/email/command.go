package email

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fennec/internal/monitorutil"
)

const usage = "usage: fennec-terminal email <gmail-poll|gmail-send> [flags]"

// Command handles `fennec-terminal email …`.
func Command(ctx context.Context, home string, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "gmail-poll":
		return pollCommand(ctx, home, args[1:], stdout)
	case "gmail-send":
		return sendCommand(ctx, home, args[1:], stdin, stdout)
	}
	return fmt.Errorf("email: unknown subcommand %q; %s", args[0], usage)
}

func list(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// DefaultStatePath is where gmail-poll remembers handled mail.
func DefaultStatePath(home string, account int) string {
	if dir := strings.TrimSpace(os.Getenv("FENNEC_TRIGGER_STATE")); dir != "" {
		return filepath.Join(dir, "gmail-seen.json")
	}
	return filepath.Join(home, ".fen", "email", fmt.Sprintf("gmail-%d-seen.json", account))
}

func pollCommand(ctx context.Context, home string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("email gmail-poll", flag.ContinueOnError)
	account := fs.Int("account", 0, "signed-in Google account index (/mail/u/N)")
	address := fs.String("address", "", "expected mailbox address; another signed-in account is reported, not read")
	state := fs.String("state", "", "state file (default: in the monitor's state folder)")
	allow := fs.String("allow", "", "comma-separated addresses or @domains always kept")
	block := fs.String("block", "", "comma-separated addresses or @domains always dropped")
	project := fs.String("project", strings.TrimSpace(os.Getenv("FENNEC_PROJECT")), "project ID for connection updates")
	watcher := fs.String("watcher", strings.TrimSpace(os.Getenv("FENNEC_TRIGGER")), "monitor name for connection updates")
	dryRun := fs.Int("dry-run", 0, "classify the newest N inbox threads and print the verdicts; records and sends nothing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dryRun > 0 {
		g := Gmail{Home: home, Account: *account, Address: strings.TrimSpace(*address), Filter: Filter{Allow: list(*allow), Block: list(*block)}}
		ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		defer cancel()
		verdicts, err := g.DryRun(ctx, *dryRun)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(stdout)
		for _, v := range verdicts {
			_ = enc.Encode(v)
		}
		return nil
	}
	if *state == "" {
		*state = DefaultStatePath(home, *account)
	}
	g := Gmail{Home: home, Account: *account, Address: strings.TrimSpace(*address), Filter: Filter{Allow: list(*allow), Block: list(*block)}}
	dir := AttachmentDir(home)
	PruneAttachments(dir)
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	res, err := g.Poll(ctx, *state, dir, stdout)
	connect := func(state, note string) {
		if *watcher != "" {
			monitorutil.UpdateWatchersConnection(home, *project, []string{*watcher}, state, note)
		}
	}
	failures := failureStreak(*state, err == nil)
	switch {
	case errors.Is(err, ErrSignedOut):
		connect("reauth", "Google sign-in in the cloud browser has expired")
		fmt.Fprintln(os.Stderr, "gmail: signed out; waiting for sign-in")
		return nil
	case err != nil:
		fmt.Fprintf(os.Stderr, "gmail: %v\n", err)
		if failures >= 3 {
			connect("error", monitorutil.OneLine(err.Error(), 200))
		}
		return nil
	}
	connect("connected", "")
	var skipped []string
	for why, n := range res.Skipped {
		skipped = append(skipped, fmt.Sprintf("%s %d", why, n))
	}
	sort.Strings(skipped)
	switch {
	case res.Baseline:
		fmt.Fprintf(os.Stderr, "gmail %s: started; %d existing threads left as they are\n", res.Address, res.Checked)
	default:
		fmt.Fprintf(os.Stderr, "gmail %s: checked %d threads, %d new message(s)", res.Address, res.Checked, res.Emitted)
		if len(skipped) > 0 {
			fmt.Fprintf(os.Stderr, "; filtered: %s", strings.Join(skipped, ", "))
		}
		fmt.Fprintln(os.Stderr)
	}
	return nil
}

// failureStreak counts consecutive failed checks next to the state file.
func failureStreak(statePath string, ok bool) int {
	path := statePath + ".failures"
	if ok {
		os.Remove(path)
		return 0
	}
	var n int
	if data, err := os.ReadFile(path); err == nil {
		fmt.Sscan(string(data), &n)
	}
	n++
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte(fmt.Sprint(n)), 0o600)
	return n
}

func sendCommand(ctx context.Context, home string, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("email gmail-send", flag.ContinueOnError)
	account := fs.Int("account", 0, "signed-in Google account index (/mail/u/N)")
	project := fs.String("project", "", "project of the approved draft")
	draft := fs.String("draft", "", "approved outbound draft ID (ob-…)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *project == "" || *draft == "" {
		return errors.New("email gmail-send: --project and --draft are required; only a draft the person approved in the channel can be sent")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	result, err := SendApproved(ctx, home, *project, *draft, *account)
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(result)
}
