package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fennec/internal/agents/owner"
	"fennec/internal/agylog"
	"fennec/internal/board"
	"fennec/internal/builddispatch"
	"fennec/internal/chatlog"
	"fennec/internal/clipboardbridge"
	"fennec/internal/clocksync"
	"fennec/internal/cloudarchive"
	"fennec/internal/cloudops"
	"fennec/internal/commandstream"
	"fennec/internal/computer"
	"fennec/internal/cpusched"
	"fennec/internal/discord"
	"fennec/internal/email"
	"fennec/internal/formvault"
	"fennec/internal/gateway"
	"fennec/internal/github"
	"fennec/internal/hookbridge"
	"fennec/internal/ingestion"
	"fennec/internal/linear"
	"fennec/internal/localssh"
	"fennec/internal/magpieweb"
	"fennec/internal/monitorutil"
	"fennec/internal/notion"
	"fennec/internal/placement"
	"fennec/internal/preview"
	"fennec/internal/project"
	"fennec/internal/projecticon"
	"fennec/internal/relayreport"
	cloudruntime "fennec/internal/runtime"
	"fennec/internal/sensors"
	"fennec/internal/sessiondownload"
	"fennec/internal/setup"
	"fennec/internal/stackdump"
	"fennec/internal/tailnet"
	"fennec/internal/telemetry"
	"fennec/internal/terminalstream"
	"fennec/internal/threadrunner"
	"fennec/internal/toolpath"
	"fennec/internal/trafficbroker"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

func main() {
	code, err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		code = 1
	}
	os.Exit(code)
}

var threadService threadrunner.ServiceKeeper

type prefixedInput struct {
	io.Reader
	io.Closer
}

func run() (int, error) {
	if len(os.Args) >= 2 && os.Args[1] == "mac-relay-report" {
		return 0, relayreport.Command(os.Args[2:], os.Stdout)
	}
	if len(os.Args) >= 2 && os.Args[1] == "build-exec" {
		home, err := os.UserHomeDir()
		if err != nil {
			return 1, err
		}
		ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer cancel()
		code, err := builddispatch.Command(ctx, home, os.Args[2:], os.Stdout, os.Stderr)
		return builddispatch.ExitCode(code, err, os.Stderr), nil
	}
	if len(os.Args) >= 2 && os.Args[1] == "placement-stats" {
		home, err := os.UserHomeDir()
		if err != nil {
			return 1, err
		}
		if err = placement.StatsCommand(home, os.Args[2:], os.Stdout); err != nil {
			return 1, err
		}
		return 0, nil
	}
	if len(os.Args) == 2 && os.Args[1] == "form-seal" {
		var input struct {
			Project          string
			Message          int
			Form, Submission json.RawMessage
		}
		if json.NewDecoder(io.LimitReader(os.Stdin, 512<<10)).Decode(&input) != nil {
			return 1, formvault.ErrInvalid
		}
		result, err := formvault.SealSubmission(formvault.ClientPublicKey, input.Project, input.Message, string(input.Form), string(input.Submission))
		if err != nil {
			return 1, formvault.ErrUnavailable
		}
		fmt.Fprintln(os.Stdout, result)
		return 0, nil
	}
	board.SpendUsageReset = func(ctx context.Context, home, account, credit string) (string, error) {
		panel := &magpieweb.Cloud{}
		defer panel.Close()
		return panel.ResetCodex(ctx, home, account, credit)
	}
	if len(os.Args) >= 3 && os.Args[1] == "workload-exec" {
		return 1, cpusched.ExecWorkload(os.Args[2:])
	}
	if name := filepath.Base(os.Args[0]); name == "wl-paste" || name == "xclip" {
		home, err := os.UserHomeDir()
		if err != nil {
			return 1, err
		}
		args := os.Args[1:]
		if name == "xclip" {
			args = clipboardbridge.XclipArgs(args)
		}
		if err := clipboardbridge.Read(home, os.Getenv(clipboardbridge.SessionEnv), args, os.Stdout); err != nil {
			return 1, nil
		}
		return 0, nil
	}
	// ~/.local/bin/fennec-escalate links here; agents run it on the cloud computer.
	if filepath.Base(os.Args[0]) == "fennec-escalate" {
		return localssh.RunCloudEscalate(os.Args[1:])
	}
	serving, err := serveMode(os.Args[1:])
	if err != nil {
		return 1, err
	}
	if len(os.Args) == 2 && os.Args[1] == "version" {
		return 0, json.NewEncoder(os.Stdout).Encode(terminalstream.ExecutableBuild())
	}
	if len(os.Args) == 2 && os.Args[1] == "protocol-version" {
		fmt.Fprintln(os.Stdout, terminalstream.ProtocolVersion)
		return 0, nil
	}
	// Upgrades arrive as a patch against this binary; the installer verifies
	// the result's SHA-256 before using it.
	if len(os.Args) == 3 && os.Args[1] == "apply-patch" {
		return 0, setup.ApplyTerminalPatch(os.Args[2], os.Stdin, os.Stdout)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return 1, err
	}
	// Requests start their agent in the write that files them (FEN-332):
	// any command here that writes the board starts the session itself.
	threadCommand := filepath.Join(home, ".local/fennec/bin/fennec-terminal") + " thread"
	board.Launcher = threadrunner.CloudLauncher(home, threadCommand)
	if len(os.Args) == 2 && os.Args[1] == "sftp-stdio" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
		defer stop()
		input, err := streamPipe(os.Stdin)
		if err != nil {
			return 1, err
		}
		defer input.Close()
		output, err := streamPipe(os.Stdout)
		if err != nil {
			return 1, err
		}
		defer output.Close()
		return 0, serveSFTP(ctx, home, input, output)
	}
	// The phone finds an Antigravity CLI session's log through this (mobile/transcript.go).
	if (len(os.Args) == 3 || len(os.Args) == 5) && os.Args[1] == "agy-transcript" {
		path, err := agylog.Transcript(home, os.Args[2], os.Args[3:]...)
		if err != nil {
			return 1, err
		}
		if path != "" {
			fmt.Println(path)
		}
		return 0, nil
	}
	// The phone reads a chat through this: the log is found, read and parsed
	// here, so one round trip carries items, not raw log lines (THI-201).
	// With --lazy-images, pasted images come as references that
	// transcript-image fetches when the phone shows them.
	if (len(os.Args) == 5 || len(os.Args) == 6 && os.Args[5] == "--lazy-images") && os.Args[1] == "transcript" {
		offset, err := strconv.ParseInt(os.Args[4], 10, 64)
		if err != nil {
			return 1, fmt.Errorf("invalid offset")
		}
		reader := chatlog.Local()
		reader.LazyImages = len(os.Args) == 6
		out, err := reader.Read(os.Args[2], os.Args[3], offset)
		if err != nil {
			return 1, err
		}
		fmt.Println(out)
		return 0, nil
	}
	if len(os.Args) == 3 && os.Args[1] == "transcript-image" {
		path, id, index, err := chatlog.ParseImageRef(os.Args[2])
		if err != nil {
			return 1, err
		}
		url, err := chatlog.Image(path, id, index)
		if err != nil {
			return 1, err
		}
		fmt.Println(url)
		return 0, nil
	}
	// Ready-made checks for watchers (#546), e.g. `sense ci --repo o/n`.
	if len(os.Args) >= 2 && os.Args[1] == "sense" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		return 0, sensors.Command(ctx, os.Args[2:], os.Stdout)
	}
	if len(os.Args) >= 2 && os.Args[1] == "linear" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		return 0, linear.Command(ctx, home, os.Args[2:], os.Stdin, os.Stdout)
	}
	// Discord Routine listener and reply CLI (FEN-554).
	if len(os.Args) >= 2 && os.Args[1] == "discord" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		return 0, discord.Command(ctx, home, os.Args[2:], os.Stdin, os.Stdout)
	}
	// Notion Monitor poll, auth, and reply CLI (FEN-714).
	if len(os.Args) >= 2 && os.Args[1] == "notion" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		return 0, notion.Command(ctx, home, os.Args[2:], os.Stdin, os.Stdout)
	}
	if len(os.Args) >= 2 && os.Args[1] == "github" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		return 0, github.Command(ctx, os.Args[2:], os.Stdout)
	}
	// Email Monitor and approved-reply sender (FEN-715).
	if len(os.Args) >= 2 && os.Args[1] == "email" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		return 0, email.Command(ctx, home, os.Args[2:], os.Stdin, os.Stdout)
	}
	if len(os.Args) >= 2 && os.Args[1] == "preview" {
		return 0, preview.Command(home, os.Args[2:], os.Stdout)
	}
	if len(os.Args) >= 2 && os.Args[1] == "computer" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		return 0, computer.Command(ctx, home, os.Args[2:], os.Stdout)
	}
	if len(os.Args) == 4 && os.Args[1] == "board-call" {
		err := board.Call(home, os.Args[2], os.Args[3], os.Stdin, os.Stdout)
		board.WaitLaunches()
		return 0, err
	}
	if len(os.Args) == 2 && os.Args[1] == "board-watch" {
		// Pushes board changes to Fennec for iPhone (FEN-60); ends when the
		// phone closes the channel.
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP, syscall.SIGPIPE)
		defer stop()
		return 0, board.Watch(ctx, home, os.Stdin, os.Stdout)
	}
	// A file out of a session workspace for `fen session download`: the Mac's
	// daemon runs this over the resident command socket and verifies the stream.
	if len(os.Args) >= 2 && os.Args[1] == sessiondownload.Subcommand {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
		defer stop()
		return sessiondownload.Command(ctx, home, os.Args[2:], os.Stdout, os.Stderr), nil
	}
	if len(os.Args) >= 2 && os.Args[1] == "archive" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
		defer stop()
		output := bufio.NewWriterSize(os.Stdout, 1<<20)
		if err := cloudarchive.Command(ctx, home, os.Args[2:], os.Stdin, output, os.Stderr); err != nil {
			return 1, err
		}
		return 0, output.Flush()
	}
	if len(os.Args) >= 2 && os.Args[1] == "thread" {
		board.RenderIcon = projecticon.FromSVG // `thread icon` (FEN-267)
		// FEN-862: an agent started before run handles still gets the short form.
		threadrunner.SetRunHandleFromTerminal(cloudruntime.NewLocalRuntime(home).Query, os.Args[2:])
		err := board.AgentCommand(home, os.Args[2:], os.Stdin, os.Stdout)
		board.WaitLaunches()
		return 0, err
	}
	// Tailscale on the cloud computer (FEN-104): "up" is the detached sign-in
	// worker tailnet.StartLogin starts; "status" prints the tailnet for agents.
	if len(os.Args) == 3 && os.Args[1] == "tailnet" && (os.Args[2] == "up" || os.Args[2] == "status") {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		if os.Args[2] == "up" {
			if err := tailnet.RunUp(ctx, home); err != nil {
				return 1, err
			}
			return 0, nil
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return 0, encoder.Encode(tailnet.ReadStatusProbed(ctx, home))
	}
	if len(os.Args) > 1 && os.Args[1] == "owner-usage" {
		return 0, ownerUsageCommand(os.Args[2:])
	}
	if len(os.Args) == 3 && os.Args[1] == "thread-service" {
		// Like signal.NotifyContext, but keeps which signal ended the run
		// for thread_service_stopped (FEN-1254).
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
		defer signal.Stop(signals)
		var received atomic.Value
		go func() {
			select {
			case got := <-signals:
				received.Store(got)
				cancel()
			case <-ctx.Done():
			}
		}()
		if os.Args[2] == "install" {
			return 0, threadrunner.EnsureServiceFor(ctx, home, "install_command")
		}
		if os.Args[2] != "run" {
			return 1, fmt.Errorf("invalid thread service command")
		}
		release, err := threadrunner.LockService(home)
		if errors.Is(err, threadrunner.ErrServiceRunning) {
			log.Printf("thread runner: already running")
			return 0, nil
		}
		if err != nil {
			return 1, err
		}
		defer release()
		telemetry.Configure(telemetry.Options{Home: home, Client: "cloud", Version: terminalstream.ExecutableBuild().Version, Cloud: true})
		defer func() {
			flush, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			telemetry.Flush(flush)
		}()
		defer telemetry.Service(ctx)()
		serviceRun := threadrunner.StartServiceRun(home)
		defer func() {
			ended := "returned"
			switch received.Load() {
			case syscall.SIGTERM:
				ended = "sigterm"
			case syscall.SIGINT:
				ended = "sigint"
			}
			serviceRun.Stop(ended)
		}()
		// FEN-1115: agent sessions that run on this cloud computer.
		go cloudruntime.WatchSessionTelemetry(ctx, home)
		if err := setup.PruneTerminalBinaries(home); err != nil {
			log.Printf("terminal build cleanup: %v", err)
		}
		// The always-on, single resident: it confines every session's
		// compilers, also while no Mac is connected.
		go cpusched.ContainBuilds(ctx, time.Second)
		// Keep KVM cloud VMs synchronized via chrony + /dev/ptp_kvm even when
		// outbound UDP 123 (NTP) is blocked (FEN-955).
		go func() {
			if err := clocksync.Ensure(ctx); err != nil {
				log.Printf("clock sync: %v", err)
			}
		}()
		// Upgrade an already-running idle computer serve after terminal upgrades (FEN-993)
		// and ensure the shared browser stays available when a persistent profile exists (FEN-1004).
		go func() {
			computer.EnsureFreshService(ctx, home)
			computer.EnsureSharedBrowser(ctx, home)
		}()
		store := board.Store{Home: home, Role: "cloud", FormSecrets: board.ConfiguredFormSecrets()}
		go store.RunWebhooks(ctx)
		executor := threadrunner.CloudExecutor{Runtime: cloudruntime.NewLocalRuntime(home), Store: store}
		runner := threadrunner.Runner{Store: store, Executor: executor, Command: threadCommand, OnError: func(err error) { log.Printf("thread runner: %v", err) }}
		// Prompts typed straight into a request's session join its thread (FEN-279).
		runner.Typed = threadrunner.NewTypedMirror(chatlog.Local(), filepath.Join(home, ".fen/board/typed"))
		runner.Waits = chatlog.Local()
		// Fennec's node and agent CLIs, for what the service starts.
		os.Setenv("PATH", toolpath.Join(home, os.Getenv("PATH")))
		// Ingestions (FEN-334): a supervisor runs each project's board
		// patrol and judges its health; findings wake the owner agent.
		supervisor := &ingestion.Supervisor{Sink: threadrunner.BoardSink{Store: store, Body: func(st ingestion.Status) string {
			p, _ := store.Project(st.Project)
			return owner.HealthBody(st, p.Location())
		}}}
		patrolsDone := make(chan struct{})
		go func() {
			defer close(patrolsDone)
			threadrunner.RunPatrols(ctx, supervisor, store, executor.List, chatlog.Local())
		}()
		// The main channel's owner agents (FEN-291) run beside the runner.
		// They are their own module (internal/agents/owner, FEN-443): they
		// get the board and the supervisor, nothing else, and call the
		// model through Magpie only (FEN-314).
		outbound := monitorutil.OutboundRegistry{Home: home, Board: store, Senders: map[string]monitorutil.OutboundSender{
			"email":  {Draft: email.DraftFromFields, Send: email.SendDraft},
			"linear": linear.Sender(home),
		}}
		ownerDone := owner.Start(ctx, owner.Deps{
			Board:      store,
			Ingestions: supervisor,
			Outbound:   &owner.Outbound{Draft: outbound.Draft, Send: outbound.Send},
			DiscordReply: func(ctx context.Context, channelID, mentionUserID, replyToMessageID, text string) error {
				return discord.ReplyWithConfig(ctx, home, channelID, mentionUserID, replyToMessageID, text)
			},
			DiscordWebSend: func(ctx context.Context, channelID, guildID, replyToMessageID, text string) (string, string, error) {
				res, err := discord.WebSend(ctx, discord.WebSendOptions{
					Home:          home,
					SharedBrowser: true,
					ChannelID:     channelID,
					GuildID:       guildID,
					ReplyTo:       replyToMessageID,
					Text:          text,
				}, nil)
				if err != nil {
					return "", "", err
				}
				return res.MessageID, res.Link, nil
			},
		})
		runner.Run(ctx)
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for _, ch := range []<-chan struct{}{ownerDone, patrolsDone} {
			select {
			case <-ch:
			case <-deadline.C:
				return 0, nil
			}
		}
		return 0, nil
	}
	if len(os.Args) >= 2 && (os.Args[1] == "reply" || os.Args[1] == "request") {
		err := board.Command(home, os.Args[1], os.Args[2:], os.Stdin, os.Stdout)
		board.WaitLaunches()
		return 0, err
	}
	if len(os.Args) == 3 && os.Args[1] == "receive-project" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		result, err := project.Receive(ctx, home, os.Args[2], os.Stdin)
		if err != nil {
			return 1, err
		}
		return 0, json.NewEncoder(os.Stdout).Encode(result)
	}
	if len(os.Args) == 2 && os.Args[1] == "traffic-broker" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		cpusched.Interactive(home)
		go cpusched.KeepPruned(ctx, 30*time.Second)
		return 0, trafficbroker.Run(ctx, home)
	}
	if (len(os.Args) == 3 && os.Args[1] == "relay-ensure") || ((len(os.Args) == 3 || len(os.Args) == 4) && os.Args[1] == "relay-serve") {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		if os.Args[1] == "relay-serve" {
			revision := "go-relay-v1"
			if len(os.Args) == 4 {
				revision = os.Args[3]
			}
			stackdump.Install(ctx, filepath.Join(home, ".local/fennec/diagnostics"))
			return 0, localssh.ServeRelay(ctx, home, os.Args[2], revision)
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		revision := os.Getenv("FENNEC_RELAY_REVISION")
		if revision == "" {
			revision = "go-relay-v1"
		}
		result, err := localssh.EnsureRelayProtocol(ctx, home, os.Args[2], revision)
		if err != nil {
			return 1, err
		}
		return 0, json.NewEncoder(os.Stdout).Encode(result)
	}
	// ProxyCommand of the Mac device alias; see localssh.ServeMacRelay. It
	// serves a ControlMaster that outlives the terminal and the client that
	// started it, so only the end of its stdio or SIGTERM stops it.
	if len(os.Args) == 4 && os.Args[1] == localssh.MacRelayCommand {
		signal.Ignore(syscall.SIGHUP, syscall.SIGINT, syscall.SIGPIPE)
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
		defer stop()
		// The request that needs a sleeping Mac shows it is waiting (FEN-830).
		localssh.MacWaitHook = func(home, session, device, name string, waiting bool) error {
			_, err := board.Store{Home: home, Role: "cloud"}.SetMacWait(session, device, name, waiting)
			return err
		}
		return 0, localssh.ServeMacRelay(ctx, home, os.Args[2], os.Args[3], os.Stdin, os.Stdout)
	}
	if len(os.Args) == 4 && os.Args[1] == "hook" {
		response := hookbridge.Invoke(context.Background(), home, os.Args[2], os.Args[3], os.Stdin)
		binding, _ := hookbridge.Lookup(home, os.Args[2], os.Args[3])
		if _, err := os.Stdout.Write(response.Stdout); err != nil {
			return 2, err
		}
		if _, err := os.Stderr.Write(response.Stderr); err != nil {
			return 2, err
		}
		return hookbridge.CodexExit(binding, response), nil
	}
	os.Setenv("PATH", toolpath.Join(home, os.Getenv("PATH")))
	if id := os.Getenv(clipboardbridge.SessionEnv); id != "" {
		bin, err := clipboardbridge.Bin(home, id)
		if err != nil {
			return 1, err
		}
		os.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	}
	ctx, cancel, receivedSignal := signalContext(os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	if len(os.Args) == 3 && os.Args[1] == "magpie-service" {
		switch os.Args[2] {
		case "install":
			return 0, gateway.Install(ctx, home)
		case "check":
			return 0, gateway.Check(ctx, home)
		case "restart":
			return 0, gateway.Restart(ctx, home)
		case "status":
			return 0, json.NewEncoder(os.Stdout).Encode(gateway.ReadState(home))
		default:
			return 1, fmt.Errorf("unknown gateway operation")
		}
	}
	runtime := cloudruntime.NewLocalRuntime(home)
	if len(os.Args) == 2 && os.Args[1] == "refresh-magpie" {
		return 0, setup.RefreshMagpieProcess(ctx, home)
	}
	if len(os.Args) == 3 && os.Args[1] == "verify-gateway-model" {
		return 0, setup.VerifyGatewayModel(ctx, os.Args[2])
	}
	if len(os.Args) == 3 && os.Args[1] == "configure-zcode-magpie" {
		return 0, setup.ConfigureZCodeMagpie(ctx, home, os.Args[2])
	}
	if len(os.Args) == 3 && os.Args[1] == "reconcile-routes" {
		if len(os.Args[2]) > 65536 {
			return 1, fmt.Errorf("oversized route request")
		}
		data, err := base64.StdEncoding.DecodeString(os.Args[2])
		if err != nil {
			return 1, fmt.Errorf("invalid route request")
		}
		var routes []setup.AgentRoute
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&routes) != nil || decoder.Decode(new(any)) != io.EOF {
			return 1, fmt.Errorf("invalid route request")
		}
		results, err := setup.ReconcileLocalRoutes(ctx, home, routes)
		if err != nil {
			return 1, err
		}
		return 0, json.NewEncoder(os.Stdout).Encode(results)
	}
	if len(os.Args) == 6 && os.Args[1] == "import-session" && os.Args[2] == "--check" {
		return 0, json.NewEncoder(os.Stdout).Encode(map[string]bool{"present": cloudruntime.HasCloudSession(home, os.Args[3], os.Args[4], os.Args[5])})
	}
	if len(os.Args) == 2 && os.Args[1] == "import-session" {
		written, err := cloudruntime.ReceiveSessionImport(home, os.Stdin)
		if err != nil {
			return 1, err
		}
		return 0, json.NewEncoder(os.Stdout).Encode(map[string]int{"written": written})
	}
	if len(os.Args) == 2 && os.Args[1] == "sync-model-accounts" {
		result, err := setup.ReceiveModelAccounts(ctx, home, os.Stdin)
		if err != nil {
			return 1, err
		}
		return 0, json.NewEncoder(os.Stdout).Encode(result)
	}
	if len(os.Args) >= 3 && os.Args[1] == "native-agent" {
		return 1, setup.ExecNativeAgent(home, os.Args[2], os.Args[3:])
	}
	if len(os.Args) == 4 && os.Args[1] == "native-login" {
		return 0, setup.RunNativeLogin(ctx, home, setup.NativeLogin{Agent: os.Args[2], ID: os.Args[3]}, os.Stdin, os.Stdout, os.Stderr)
	}
	if len(os.Args) == 2 && os.Args[1] == "restore-model-identity" {
		return 0, setup.RestoreLocalCodexIdentity(ctx, home)
	}
	if len(os.Args) == 3 && os.Args[1] == "reconcile-plugins" {
		if len(os.Args[2]) > 65536 {
			return 1, fmt.Errorf("oversized plugin request")
		}
		data, err := base64.StdEncoding.DecodeString(os.Args[2])
		var plugins []setup.ModelPlugin
		if err != nil || json.Unmarshal(data, &plugins) != nil {
			return 1, fmt.Errorf("invalid plugin request")
		}
		return 0, setup.ReconcileLocalModelPlugins(ctx, home, plugins)
	}
	if len(os.Args) == 2 && os.Args[1] == "register-alias" {
		var request localssh.AliasRegistration
		if err := json.NewDecoder(io.LimitReader(os.Stdin, 65536)).Decode(&request); err != nil {
			return 1, err
		}
		alias, err := localssh.RegisterAlias(home, request)
		if err != nil {
			return 1, err
		}
		// Agents request Mac escalation with this command; pairing does not depend on it.
		if err := localssh.InstallEscalateEntry(home); err != nil {
			fmt.Fprintln(os.Stderr, "fennec-escalate entry unavailable:", err)
		}
		return 0, json.NewEncoder(os.Stdout).Encode(alias)
	}
	if len(os.Args) == 2 && os.Args[1] == "migrate-credentials" {
		report, err := setup.ReceiveCredentials(home, os.Stdin)
		if err != nil {
			return 1, err
		}
		return 0, json.NewEncoder(os.Stdout).Encode(report)
	}
	if len(os.Args) == 2 && os.Args[1] == "list" {
		result, err := cloudops.List(ctx, runtime)
		if err != nil {
			return 1, err
		}
		return 0, json.NewEncoder(os.Stdout).Encode(result)
	}
	if len(os.Args) == 3 && os.Args[1] == "operation" {
		data, err := base64.StdEncoding.DecodeString(os.Args[2])
		if err != nil || len(data) > 65536 {
			return 1, fmt.Errorf("invalid operation")
		}
		var request cloudops.Operation
		if json.Unmarshal(data, &request) != nil {
			return 1, fmt.Errorf("invalid operation")
		}
		result, err := cloudops.Operate(ctx, runtime, request)
		if err != nil {
			return 1, err
		}
		return 0, json.NewEncoder(os.Stdout).Encode(result)
	}
	if len(os.Args) == 4 && os.Args[1] == "stop" {
		terminal, err := runtime.Stop(ctx, os.Args[2], os.Args[3])
		if err != nil {
			return 1, err
		}
		return 0, json.NewEncoder(os.Stdout).Encode(terminal)
	}
	if len(os.Args) == 3 && os.Args[1] == "start" {
		data, err := base64.StdEncoding.DecodeString(os.Args[2])
		if err != nil || len(data) > 65536 {
			return 1, fmt.Errorf("invalid launch payload")
		}
		var request cloudruntime.LocalLaunch
		if err := json.Unmarshal(data, &request); err != nil {
			return 1, err
		}
		terminal, err := runtime.Launch(ctx, request)
		if err != nil {
			return 1, err
		}
		receipt, err := json.Marshal(terminal)
		if err != nil {
			return 1, err
		}
		fmt.Fprintf(os.Stdout, "\x1eFENNEC_RECEIPT %s\n", receipt)
		return runtime.Attach(ctx, terminal.Address, request.ID, os.Stdin, os.Stdout, os.Stderr)
	}
	if serving {
		// SIGUSR1 writes every goroutine's stack for hangs that log nothing.
		stackdump.Install(ctx, filepath.Join(home, ".local/fennec/diagnostics"))
		cpusched.Interactive(home)
		terminalstream.FocusSession = cpusched.Focus
		// Also here: an upgrade keeps the running traffic broker, so only a
		// current serve is sure to prune destroyed sessions' groups.
		go cpusched.KeepPruned(ctx, 30*time.Second)
		streamInput, err := streamPipe(os.Stdin)
		if err != nil {
			return 1, err
		}
		defer streamInput.Close()
		streamOutput, err := streamPipe(os.Stdout)
		if err != nil {
			return 1, err
		}
		defer streamOutput.Close()
		cloudruntime.StartMetricsSampler(ctx)
		var input io.Reader = streamInput
		if os.Args[1] == "serve-initial" {
			data, err := base64.StdEncoding.DecodeString(os.Args[2])
			if err != nil || len(data) > 262144 {
				return 1, fmt.Errorf("invalid initial terminal frame")
			}
			var frame terminalstream.Frame
			if json.Unmarshal(data, &frame) != nil || frame.Type != "launch" || frame.Launch == nil || frame.ID != frame.Launch.ID || frame.Launch.Validate() != nil {
				return 1, fmt.Errorf("invalid initial launch")
			}
			input = prefixedInput{Reader: io.MultiReader(bytes.NewReader(append(data, '\n')), streamInput), Closer: streamInput}
		}
		executable, err := os.Executable()
		if err != nil {
			return 1, err
		}
		sharedOutput, err := trafficbroker.Ensure(ctx, home, executable, streamOutput)
		if err != nil {
			return 1, fmt.Errorf("terminal output scheduler: %w", err)
		}
		defer sharedOutput.Close()
		panel := &magpieweb.Cloud{}
		defer panel.Close()
		serveLogPath := filepath.Join(home, ".local/fennec/diagnostics/terminal-serve.log")
		peer := servePeerFromEnv()
		pid := os.Getpid()
		build := terminalstream.ExecutableBuild()
		terminalstream.AppendServeLog(serveLogPath, fmt.Sprintf("terminal-serve started: pid=%d peer=%s build=%s", pid, peer, build.Version))
		serveCtx := terminalstream.WithServeObserver(ctx, func(info terminalstream.ServeCloseInfo) {
			closer, reason := info.Closer, info.Reason
			if closer == "signal" {
				switch receivedSignal() {
				case syscall.SIGHUP:
					closer, reason = "peer_or_gateway", "sighup"
				case syscall.SIGTERM:
					closer, reason = "server", "signal_sigterm"
				case os.Interrupt:
					closer, reason = "server", "signal_sigint"
				}
			}
			device := info.Device
			if device == "" {
				device = "-"
			}
			terminalstream.AppendServeLog(serveLogPath, fmt.Sprintf(
				"terminal-serve ended: pid=%d peer=%s device=%s duration=%s closer=%s reason=%s last_recv=%s last_send=%s rx_frames=%d tx_frames=%d active_sessions=%d relay_sessions=%d err=%v",
				pid, peer, device, info.Duration, closer, reason,
				terminalstream.FormatDiagnosticTime(info.LastRecvAt, info.EndedAt),
				terminalstream.FormatDiagnosticTime(info.LastSendAt, info.EndedAt),
				info.RxFrames, info.TxFrames, info.ActiveSessions, info.RelaySessions, info.Err,
			))
		})
		// One line per device relay bridge that ends unexpectedly, with the
		// bridge= ID the Mac logs for the same stream (FEN-1049).
		serveCtx = terminalstream.WithBridgeObserver(serveCtx, func(info terminalstream.BridgeCloseInfo) {
			device := info.Device
			if device == "" {
				device = "-"
			}
			terminalstream.AppendServeLog(serveLogPath, fmt.Sprintf("device-relay bridge closed: pid=%d device=%s %s", pid, device, info))
		})
		return 0, terminalstream.ServeWithSockets(serveCtx, input, sharedOutput, func(ctx context.Context, request cloudruntime.LocalLaunch) (cloudruntime.LocalTerminal, *exec.Cmd, error) {
			terminal, err := runtime.Launch(ctx, request)
			if err != nil {
				return terminal, nil, err
			}
			cmd := exec.Command(executable, "attach", terminal.Address, request.ID)
			cmd.Env = append(os.Environ(), "FENNEC_STREAM_MANAGED=1")
			return terminal, cmd, nil
		}, func(ctx context.Context, reference cloudruntime.LocalTerminal) (cloudruntime.LocalTerminal, *exec.Cmd, error) {
			started := time.Now()
			terminal, err := runtime.Terminal(ctx, reference.Address, reference.ID)
			if err != nil {
				return terminal, nil, err
			}
			terminal.Timings = map[string]float64{"attach_lookup": float64(time.Since(started).Microseconds()) / 1000}
			cmd := exec.Command(executable, "attach", terminal.Address, terminal.ID)
			cmd.Env = append(os.Environ(), "FENNEC_STREAM_MANAGED=1")
			return terminal, cmd, nil
		}, func(ctx context.Context, reference cloudruntime.LocalTerminal) (cloudruntime.LocalTerminal, error) {
			return runtime.Stop(ctx, reference.Address, reference.ID)
		}, cloudops.Operator(runtime), func(ctx context.Context, target string) (net.Conn, error) {
			if target == terminalstream.SocketPreview {
				return (preview.Store{Home: home}).Dial(ctx)
			}
			if target == terminalstream.SocketComputer {
				return computer.DialService(ctx, home)
			}
			if target == terminalstream.SocketBoard {
				// Without systemd nothing restarts an exited runner, so
				// check its run lock on every board connection.
				// Under systemd, re-ensure only when the binary link moved.
				var err error
				if threadrunner.Systemd() {
					err = threadService.Ensure(ctx, home)
				} else {
					err = threadrunner.EnsureService(ctx, home)
				}
				if err != nil {
					return nil, fmt.Errorf("thread runner startup failed: %w", err)
				}
				return (board.Store{Home: home, Role: "cloud"}).Dial(ctx)
			}
			if target == terminalstream.SocketMagpieWeb {
				return panel.Dial(ctx, home)
			}
			if target == terminalstream.SocketCommand {
				return commandstream.Dial(ctx), nil
			}
			if target == terminalstream.SocketDeviceRelay {
				return localssh.DialExistingRelay(ctx, home, terminalstream.SocketDevice(ctx))
			}
			if target == terminalstream.SocketSessionImport {
				return cloudruntime.DialSessionImport(ctx, home), nil
			}
			if target != terminalstream.SocketCodexAppServer {
				return nil, fmt.Errorf("unsupported socket target")
			}
			conn, err := cloudruntime.DialCodexAppServer(ctx, home)
			if err != nil {
				return nil, err
			}
			return cloudruntime.NewChatGPTPathFilter(conn, home, terminalstream.SocketDevice(ctx)), nil
		})
	}
	if len(os.Args) == 4 && os.Args[1] == "attach" {
		return runtime.Attach(ctx, os.Args[2], os.Args[3], os.Stdin, os.Stdout, os.Stderr)
	}
	if len(os.Args) != 2 || os.Args[1] != "launch" {
		return 1, fmt.Errorf("expected launch or attach")
	}
	var request cloudruntime.LocalLaunch
	decoder := json.NewDecoder(io.LimitReader(os.Stdin, 65536))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return 1, err
	}
	terminal, err := runtime.Launch(ctx, request)
	if err != nil {
		return 1, err
	}
	return 0, json.NewEncoder(os.Stdout).Encode(terminal)
}

func serveMode(arguments []string) (bool, error) {
	if len(arguments) == 0 {
		return false, nil
	}
	if arguments[0] == "serve" {
		if len(arguments) == 1 {
			return true, nil
		}
		if len(arguments) == 2 && arguments[1] == "--protocol="+strconv.Itoa(terminalstream.ProtocolVersion) {
			return true, nil
		}
		return false, fmt.Errorf("terminal protocol incompatible")
	}
	return len(arguments) == 2 && arguments[0] == "serve-initial", nil
}

func signalContext(signals ...os.Signal) (context.Context, context.CancelFunc, func() os.Signal) {
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, signals...)
	var caught atomic.Value
	go func() {
		select {
		case sig := <-ch:
			caught.Store(sig)
			cancel()
		case <-ctx.Done():
		}
	}()
	stop := func() {
		signal.Stop(ch)
		cancel()
	}
	return ctx, stop, func() os.Signal {
		sig, _ := caught.Load().(os.Signal)
		return sig
	}
}

func servePeerFromEnv() string {
	fields := strings.Fields(os.Getenv("SSH_CONNECTION"))
	if len(fields) >= 2 {
		return net.JoinHostPort(fields[0], fields[1])
	}
	return "-"
}
