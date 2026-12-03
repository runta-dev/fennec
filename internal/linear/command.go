package linear

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"

	"fennec/internal/monitorutil"
)

func Command(ctx context.Context, home string, args []string, input io.Reader, output io.Writer) (err error) {
	if len(args) == 0 {
		return errors.New("linear: expected status, targets, issue, issues, poll, setup, draft, or send")
	}
	flags := flag.NewFlagSet("linear "+args[0], flag.ContinueOnError)
	config := flags.String("config", ConfigPath(home), "private credential file")
	project := flags.String("project", os.Getenv("FENNEC_PROJECT"), "Fennec project")
	monitor := flags.String("monitor", os.Getenv("FENNEC_TRIGGER"), "Monitor name")
	team := flags.String("team", "", "Linear team UUID")
	label := flags.String("label", "", "Linear issue label")
	linearProject := flags.String("linear-project", "", "Linear project UUID")
	titleContains := flags.String("title-contains", "", "only issues whose title contains this text")
	state := flags.String("state", "", "private poll state file")
	draft := flags.String("draft", "", "approved draft ID")
	issue := flags.String("issue", "", "Linear issue identifier or UUID")
	query := flags.String("query", "", "case-insensitive issue title filter")
	limit := flags.Int("limit", 25, "maximum issues to read")
	if err = flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("linear: unexpected arguments")
	}
	defer func() {
		if *project == "" || *monitor == "" || (args[0] != "poll" && args[0] != "status" && args[0] != "setup") {
			return
		}
		status, note := "connected", ""
		if errors.Is(err, ErrAuth) {
			status, note = "reauth", "Connect Linear in the cloud browser: https://linear.app/settings/account/security"
		} else if err != nil {
			status, note = "error", "Linear check failed; retrying on the next check"
		}
		monitorutil.UpdateWatchersConnection(home, *project, []string{*monitor}, status, note)
	}()
	client, err := Load(*config)
	if err != nil {
		return err
	}
	switch args[0] {
	case "status":
		identity, err := client.Viewer(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(identity)
	case "targets":
		return client.Targets(ctx, output)
	case "issue":
		result, err := client.Issue(ctx, *issue)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(result)
	case "issues":
		result, err := client.Issues(ctx, *query, *limit)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(map[string]any{"issues": result})
	case "poll":
		return client.Poll(ctx, PollOptions{Home: home, Project: *project, Monitor: *monitor, Team: *team, Label: *label, LinearProject: *linearProject, TitleContains: *titleContains, State: *state}, output)
	case "setup":
		return client.Setup(ctx, home, *project, *monitor, *config, *team, *label, *linearProject, *titleContains, output)
	case "draft":
		return client.Draft(ctx, home, *project, input, output)
	case "send":
		return client.Send(ctx, home, *project, *draft, output)
	default:
		return errors.New("linear: unknown command")
	}
}
