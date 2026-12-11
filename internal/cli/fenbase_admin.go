package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fennec/fenbase"
	"fennec/internal/fenbaselink"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"golang.org/x/text/width"
)

// fen fenbase admin is the command-line twin of the Fenbase dashboard at /admin/.
// Both read the same admin.status operation (Server.AdminStatus), so an agent
// using --json sees exactly what an administrator sees in the browser.
const fenbaseAdminHelp = `Fenbase server administration (administrators only)

  fen fenbase admin status [--json] [--context NAME]     sessions, resources, disk, workspaces and users
  fen fenbase admin sessions [--json] [--context NAME]   running sessions with their CPU, memory and storage
  fen fenbase admin workspaces [--json] [--context NAME] workspaces with sessions and storage
  fen fenbase admin dashboard [--context NAME]           print address; SSH contexts open a temporary local dashboard

--json prints the admin.status result (or its sessions / workspaces list)
unchanged; the dashboard reads the same data. The administrator is the account
created by fenbase init, plus any added with fenbase user-add --admin.

SSH dashboards open in your browser and stay active until Ctrl+C.
Use --no-open or --json to print the local URL without opening a browser.
`

func fenAdminCommand(arguments []string, output io.Writer) error {
	if len(arguments) == 0 || arguments[0] == "--help" || arguments[0] == "-h" || arguments[0] == "help" {
		_, err := io.WriteString(output, fenbaseAdminHelp)
		return err
	}
	command := arguments[0]
	flags := flag.NewFlagSet("fen fenbase admin "+command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	contextName := flags.String("context", "", "Fenbase context for this command")
	insecure := flags.Bool("insecure-loopback", false, "allow a loopback FENBASE_URI without TLS")
	noOpen := flags.Bool("no-open", false, "print the SSH dashboard URL without opening a browser")
	asJSON := flags.Bool("json", false, "print JSON")
	positional, err := parseInterspersed(flags, arguments[1:])
	if err != nil || len(positional) != 0 {
		return fmt.Errorf("usage: fen fenbase admin %s [--json] [--context NAME]; run fen fenbase admin --help", command)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	settings, err := fenbaselink.Resolve(home, *contextName, *insecure)
	if err != nil {
		return err
	}
	switch command {
	case "dashboard":
		target, err := settings.Target()
		if err != nil {
			return err
		}
		if target.SSH != nil {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			forward, err := fenbaselink.ForwardDashboard(ctx, settings)
			if err != nil {
				return err
			}
			defer forward.Close()
			if *asJSON {
				err = json.NewEncoder(output).Encode(map[string]string{"url": forward.URL})
			} else {
				_, err = fmt.Fprintln(output, forward.URL)
			}
			if err != nil {
				return err
			}
			if !*noOpen && !*asJSON {
				if err := openInBrowser(forward.URL); err != nil {
					fmt.Fprintf(os.Stderr, "Could not open browser: %v. Open the address above manually.\n", err)
				}
			}
			fmt.Fprintln(os.Stderr, "Dashboard SSH forwarding is active. Press Ctrl+C to close it.")
			select {
			case <-ctx.Done():
				return nil
			case err := <-forward.Done:
				return err
			}
		}
		address, err := adminDashboardURL(settings)
		if err != nil {
			return err
		}
		if *asJSON {
			return json.NewEncoder(output).Encode(map[string]string{"url": address})
		}
		_, err = fmt.Fprintln(output, address)
		return err
	case "status", "sessions", "workspaces":
	default:
		return fmt.Errorf("unknown fen fenbase admin command %q; run fen fenbase admin --help", command)
	}
	status, err := fetchAdminStatus(settings)
	if err != nil {
		return err
	}
	switch {
	case *asJSON && command == "sessions":
		return json.NewEncoder(output).Encode(status.Active)
	case *asJSON && command == "workspaces":
		return json.NewEncoder(output).Encode(status.Workspaces)
	case *asJSON:
		return json.NewEncoder(output).Encode(status)
	case command == "sessions":
		return writeAdminSessions(output, status.Active)
	case command == "workspaces":
		return writeAdminWorkspaces(output, status.Workspaces)
	}
	return writeAdminStatus(output, status)
}

func fetchAdminStatus(settings fenbaselink.Settings) (fenbase.AdminStatus, error) {
	var status fenbase.AdminStatus
	link, err := fenbaselink.New(settings)
	if err != nil {
		return status, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	link.Start(ctx)
	defer link.Close()
	if err := link.Call(ctx, "admin.status", "", map[string]any{}, &status); err != nil {
		if strings.Contains(err.Error(), "administrator required") {
			return status, errors.New("this Fenbase account is not a server administrator")
		}
		return status, err
	}
	return status, nil
}

// adminDashboardURL maps the context's protocol endpoint (wss://host:port/v1)
// to the dashboard on the same listener (https://host:port/admin/).
func adminDashboardURL(settings fenbaselink.Settings) (string, error) {
	target, err := settings.Target()
	if err != nil {
		return "", err
	}
	if target.SSH != nil {
		return "", errors.New("SSH dashboard requires an active local forward")
	}
	endpoint, err := url.Parse(target.Endpoint)
	if err != nil {
		return "", err
	}
	scheme := "https"
	if endpoint.Scheme == "ws" {
		scheme = "http"
	}
	return (&url.URL{Scheme: scheme, Host: endpoint.Host, Path: "/admin/"}).String(), nil
}

func adminBytes(value uint64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	size := float64(value)
	unit := 0
	for size >= 1024 && unit < len(units)-1 {
		size /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", value)
	}
	if size >= 100 {
		return fmt.Sprintf("%.0f %s", size, units[unit])
	}
	return fmt.Sprintf("%.1f %s", size, units[unit])
}

func adminOptionalBytes(value *uint64) string {
	if value == nil {
		return "-"
	}
	return adminBytes(*value)
}

func adminPercent(value *float64) string {
	if value == nil {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", *value)
}

func writeAdminStatus(output io.Writer, status fenbase.AdminStatus) error {
	counts := status.Counts
	table := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	fmt.Fprintf(table, "Server\t%s\tup %s, pid %d, %s/%s\n", status.Server.Listen, (time.Duration(status.Server.Uptime) * time.Second).Round(time.Second), status.Server.PID, status.Server.OS, status.Server.Arch)
	fmt.Fprintf(table, "Sessions\t%d running\t%d total (%d kept, %d deleted), %s stored\n", counts.SessionsRunning, counts.SessionsTotal, counts.SessionsStored, counts.SessionsDeleted, adminBytes(counts.SessionsBytes))
	fmt.Fprintf(table, "Workspaces\t%d\t%s of files\n", counts.Workspaces, adminBytes(status.Disk.Workspaces))
	administrators := "administrators"
	if counts.Admins == 1 {
		administrators = "administrator"
	}
	fmt.Fprintf(table, "Users\t%d\t%d %s\n", counts.Users, counts.Admins, administrators)
	fmt.Fprintf(table, "Connections\t%d\t%d workers\n", counts.Connections, counts.Workers)
	host := status.Host
	load := ""
	if host.Load1 != nil {
		load = fmt.Sprintf(", load %.2f", *host.Load1)
	}
	fmt.Fprintf(table, "CPU\thost %s\tFenbase %s of one core, %d cores%s\n", adminPercent(host.CPUPercent), adminPercent(status.Service.CPUPercent), host.CPUs, load)
	memory := "-"
	if host.MemoryTotal != nil && host.MemoryUsed != nil {
		memory = adminBytes(*host.MemoryUsed) + " / " + adminBytes(*host.MemoryTotal)
	}
	fmt.Fprintf(table, "Memory\thost %s\tFenbase %s in %d processes\n", memory, adminOptionalBytes(status.Service.RSS), status.Service.Processes)
	disk := status.Disk
	fmt.Fprintf(table, "Disk\t%s / %s\tFenbase data %s (files %s, sessions %s), %s free\n", adminBytes(disk.FilesystemUsed), adminBytes(disk.FilesystemSize), adminBytes(disk.Data), adminBytes(disk.Workspaces), adminBytes(disk.Sessions), adminBytes(disk.FilesystemFree))
	fmt.Fprintf(table, "Data\t%s\t\n", status.Server.Data)
	if err := table.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(output)
	return writeAdminSessions(output, status.Active)
}

func writeAdminSessions(output io.Writer, sessions []fenbase.AdminSession) error {
	if len(sessions) == 0 {
		_, err := fmt.Fprintln(output, "No running sessions.")
		return err
	}
	// tabwriter counts runes, so the title column (often CJK) is padded by
	// display width here and the remaining columns go through tabwriter.
	titles := []string{"TITLE"}
	var rest bytes.Buffer
	table := tabwriter.NewWriter(&rest, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "HARNESS\tWORKSPACE\tOWNER\tSTATE\tSTARTED\tCPU\tMEMORY\tSTORAGE\tSESSION")
	for _, session := range sessions {
		started := "-"
		if session.StartedAt != nil {
			started = session.StartedAt.Local().Format("2006-01-02 15:04:05")
		}
		state := session.State
		if state == "running" && !session.Ready {
			state = "starting"
		}
		titles = append(titles, adminTitle(session.Title))
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", session.Harness, session.Workspace, session.Owner, state, started, adminPercent(session.CPUPercent), adminOptionalBytes(session.RSS), adminBytes(session.StorageBytes), session.ID)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	column := 0
	for _, title := range titles {
		column = max(column, displayWidth(title))
	}
	lines := strings.Split(strings.TrimSuffix(rest.String(), "\n"), "\n")
	for index, line := range lines {
		if _, err := fmt.Fprintf(output, "%s%s  %s\n", titles[index], strings.Repeat(" ", column-displayWidth(titles[index])), line); err != nil {
			return err
		}
	}
	return nil
}

// adminTitle fits a session title into the table (40 display columns); the
// full title is in --json.
func adminTitle(title string) string {
	if title == "" {
		return "(untitled)"
	}
	if displayWidth(title) <= 40 {
		return title
	}
	var cut []rune
	used := 0
	for _, r := range title {
		if used+runeWidth(r) > 39 {
			break
		}
		cut = append(cut, r)
		used += runeWidth(r)
	}
	return strings.TrimSpace(string(cut)) + "…"
}

func runeWidth(r rune) int {
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

func displayWidth(text string) int {
	total := 0
	for _, r := range text {
		total += runeWidth(r)
	}
	return total
}

func writeAdminWorkspaces(output io.Writer, workspaces []fenbase.AdminWorkspaceUse) error {
	if len(workspaces) == 0 {
		_, err := fmt.Fprintln(output, "No workspaces.")
		return err
	}
	table := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "WORKSPACE\tOWNER\tSESSIONS\tRUNNING\tFILES\tSESSION STATE")
	for _, workspace := range workspaces {
		fmt.Fprintf(table, "%s\t%s\t%d\t%d\t%s\t%s\n", workspace.Name, workspace.Owner, workspace.Sessions, workspace.Running, adminBytes(workspace.Files), adminBytes(workspace.State))
	}
	return table.Flush()
}
