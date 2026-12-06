package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"fennec/internal/runta"
	"fennec/internal/terminalstream"
	"fennec/internal/threadrunner"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

func startLocalThreadRunner(ctx context.Context, s *daemonServices, core *boardLocalCore, exe string, store board.Store, onError func(error)) context.CancelFunc {
	if core == nil {
		return func() {}
	}
	if _, ok := core.available(); !ok {
		return func() {}
	}
	life, cancel := s.boardLifetime(ctx)
	executor := threadMacExecutor{core: core, home: s.home, exe: exe, store: store}
	runner := threadrunner.Runner{Store: store, Executor: executor, Command: shellArgument(exe) + " thread --scope " + store.Namespace, OnError: onError}
	go runner.Run(life)
	return cancel
}

func startBoardReplication(ctx context.Context, s *daemonServices) {
	store := s.verifiedBoard()
	if err := publishBoardRouting(s, store); err != nil {
		log.Printf("board routing unavailable: %v", err)
		return
	}
	s.mu.Lock()
	core := s.boardCore
	if core == nil {
		core = &boardLocalCore{lifetime: ctx}
		s.boardCore = core
	}
	s.mu.Unlock()
	exe, _ := os.Executable()
	// Restart begins fenced until a fresh replication handshake, preserving runs.
	if err := store.SetPrimary(false); err != nil {
		log.Printf("board state unavailable: %v", err)
		return
	}
	localCoreProgram, hasLocalCore := core.available()
	if !hasLocalCore {
		if localCoreProgram != "" {
			log.Printf("thread execution: local hc not found at %s; skipping local runner", localCoreProgram)
		} else {
			log.Printf("thread execution: local hc not available; skipping local runner")
		}
	}
	go func() {
		startScheduler := func(store board.Store) context.CancelFunc {
			if !hasLocalCore {
				return func() {}
			}
			return startLocalThreadRunner(ctx, s, core, exe, store, func(err error) { log.Printf("thread execution: %v", err) })
		}
		stopScheduler := startScheduler(store)
		defer func() { stopScheduler() }()
		puller := newAttachmentPuller(ctx)
		defer puller.stop()
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		var peerSeen map[string]uint64
		var epoch uint64
		last := time.Time{}
		// Log only transitions: a silent 3.5-hour outage (THI-55) left the
		// Mac showing a frozen board with nothing in daemon.log to explain it.
		health := syncHealth{}
		zone := timeZoneReporter{}
		// After a good exchange with a cloud that holds idle exchanges open
		// (CapabilityBoardWait), the next one starts at once: the Mac is
		// always waiting on the cloud, which answers the moment its board
		// changes. Everything else still paces itself on the ticker (FEN-193).
		again := false
		consecutiveTimeouts := 0
		for {
			if again {
				again = false
				if ctx.Err() != nil {
					return
				}
			} else {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
			lifecycle, _, current, authorized := s.account.Session()
			next := s.verifiedBoard()
			if next.Namespace != store.Namespace || current != epoch {
				stopScheduler()
				puller.reset()
				_ = store.SetPrimary(false)
				store = next
				_ = store.SetPrimary(false)
				peerSeen, last = nil, time.Time{}
				zone = timeZoneReporter{}
				epoch = current
				stopScheduler = startScheduler(store)
			}
			s.mu.Lock()
			ready := s.channel != nil && s.brokerReady
			channel := s.channel
			s.mu.Unlock()
			if err := publishBoardRouting(s, store); err != nil {
				continue
			}
			if !ready || !authorized || store.Namespace == "local" {
				health.failed(fmt.Sprintf("channel ready=%t authorized=%t", ready, authorized))
				if last.IsZero() || time.Since(last) > 10*time.Second {
					_ = store.SetPrimary(false)
				}
				continue
			}
			stepTimeout := 12 * time.Second
			if peerSeen == nil || !store.InitialSyncDone() {
				// Initial catch-up transfers full event batches over the
				// resident link and needs more headroom than an idle poll (FEN-587).
				stepTimeout = 30 * time.Second
			}
			step, cancel := context.WithTimeout(lifecycle, stepTimeout)
			// Old peers would drop image fields and start an incomplete request.
			// Wait for the matching cloud service before publishing any new records.
			transport, transportErr := channel.get(step)
			if transportErr == nil {
				transportErr = transport.Ready(step)
			}
			if transportErr != nil || !transport.Supports(terminalstream.CapabilityBoardImages) {
				if transportErr != nil {
					health.failed("transport: " + transportErr.Error())
				} else {
					health.failed("cloud service lacks board image support")
				}
				if last.IsZero() || time.Since(last) > 10*time.Second {
					_ = store.SetPrimary(false)
				}
				cancel()
				continue
			}
			remote := boardClient{s: s, scope: store.Namespace, channel: channel}
			canWait := transport.Supports(terminalstream.CapabilityBoardWait)
			localStamp := store.ChangeStamp()
			outbound, err := store.Sync(board.Exchange{Seen: peerSeen})
			caughtUp := !outbound.More
			if peerSeen == nil {
				// Without the cloud's cursor every event qualifies, so the first
				// exchange after a daemon restart would resend the whole journal.
				// On a slow channel that never fits the step timeout and each
				// retry starts over, wedging the board. Learn the cursor first.
				outbound.Events, outbound.More = nil, false
				caughtUp = false
			}
			// Do not publish a format an older executor cannot read. It will
			// resume from the same cursor once its advertised capability updates.
			if err == nil && !transport.Supports(terminalstream.CapabilityBoardWebP) {
				for _, event := range outbound.Events {
					var messages []board.Message
					if json.Unmarshal(event.Fields["messages"], &messages) != nil {
						continue
					}
					for _, message := range messages {
						for _, image := range message.Attachments {
							if image.MediaType == "image/webp" {
								err = fmt.Errorf("cloud service needs WebP image support")
							}
						}
					}
				}
			}
			// Nothing to send and nothing pending: let the cloud hold the
			// exchange until its board changes. A write on this Mac meanwhile
			// (a reply, a new request) cancels the wait so it goes out now.
			call, interrupted := step, atomic.Bool{}
			stopWatch := func() {}
			if err == nil && canWait && peerSeen != nil && caughtUp && len(outbound.Events) == 0 && health.reason == "" {
				outbound.Wait = int(syncWait / time.Millisecond)
				call, stopWatch = context.WithCancel(step)
				go func() {
					if store.WaitChange(call, localStamp, syncWait+time.Second) != localStamp {
						interrupted.Store(true)
						stopWatch()
					}
				}()
			}
			writesBefore := s.boardCloudWrites.Load()
			if err == nil {
				timing := &boardTiming{}
				raw, e := remote.call(withBoardTiming(call, timing), "POST", "/v1/sync", outbound)
				stopWatch()
				if e != nil && errors.Is(e, context.DeadlineExceeded) && !interrupted.Load() {
					// Which step stalled, for attributing a sync timeout (FEN-1049).
					// Durations only: no board content or identifiers.
					log.Printf("board sync timing: outcome=deadline_exceeded held_ms=%d step=%s %s", outbound.Wait, stepTimeout, timing)
				}
				if e != nil && interrupted.Load() {
					cancel()
					again = true
					continue
				}
				err = e
				if err == nil {
					var incoming board.Exchange
					if json.Unmarshal(raw, &incoming) != nil {
						err = fmt.Errorf("invalid board sync reply")
					} else {
						caughtUp = caughtUp && !incoming.More
						var local board.Exchange
						local, err = store.Sync(incoming)
						if err == nil {
							peerSeen = incoming.Seen
							// Metadata may arrive before its blobs. Executors leave
							// such requests waiting until every original is present.
							last = time.Now()
							_ = store.RecordImageSync(peerSeen, len(incoming.Missing) > 0 || len(local.Missing) > 0)
							// Push attachments the cloud lacks inline (small, urgent),
							// but never block metadata/event catch-up on pulling a
							// new Mac's historical image backlog: those trickle in on
							// the background attachmentPuller once caughtUp (FEN-587).
							if len(incoming.Missing) > 0 {
								images, stopImages := context.WithTimeout(lifecycle, 30*time.Second)
								if transport.Supports(terminalstream.CapabilityBoardWebP) || !hasWebP(incoming.Missing) {
									err = syncBoardAttachments(images, remote, store, incoming.Missing, nil)
								} else {
									err = fmt.Errorf("cloud service needs WebP image support")
								}
								stopImages()
							}
							if err == nil && caughtUp && s.boardCloudWrites.Load() != writesBefore {
								// A UI write went straight to the cloud while this
								// exchange was in flight; pull it into local before
								// handing off reads to local (FEN-587).
								caughtUp = false
							}
							if err == nil && caughtUp && len(local.Missing) > 0 {
								puller.wake(lifecycle, remote, store)
							}
						}
					}
				}
			}
			if err == nil {
				consecutiveTimeouts = 0
				health.ok()
				again = canWait || !caughtUp
				_ = store.SetSyncBlocked("")
				last = time.Now()
				if caughtUp {
					if markErr := store.MarkInitialSyncDone(); markErr != nil {
						log.Printf("initial sync marker: %v", markErr)
					}
					if mayClaimBoardPrimary(s.home, store, s.config.Device) {
						err = store.SetPrimary(true)
					} else if store.LocalControl().Primary {
						// A peer that already holds routing stays non-primary so
						// it does not start local runs for another device's board.
						_ = store.SetPrimary(false)
					}
				}
				// Only once the Mac holds the whole board can it tell a board
				// without projects from one that has not arrived yet. Checked
				// on every caught-up exchange: the board always keeps one
				// project (FEN-231), even after two replicas each deleted one
				// of the last two.
				if caughtUp && !store.HasProjects() {
					name, description := starterProjectCopy(s.home)
					if added, e := store.AddStarterProject(name, description, cloudReadyAgents(step, remote)...); e != nil {
						log.Printf("starter project: %v", e)
					} else if added {
						log.Printf("starter project added to a board without projects")
					}
				}
				if caughtUp {
					zone.report(store)
				}
			} else {
				if errors.Is(err, context.DeadlineExceeded) && transport != nil && transport.Alive() && !transport.Suspended() {
					consecutiveTimeouts++
					if consecutiveTimeouts >= 2 {
						consecutiveTimeouts = 0
						probeCtx, probeCancel := context.WithTimeout(lifecycle, 3*time.Second)
						if transport.Probe(probeCtx) != nil {
							log.Printf("board sync: resident transport unresponsive after consecutive timeouts; aborting for reconnect")
							transport.Abort()
						}
						probeCancel()
					}
				} else {
					consecutiveTimeouts = 0
				}
				reason := "sync: " + err.Error()
				if cause := errors.Unwrap(err); cause != nil {
					reason += " (" + cause.Error() + ")"
				}
				health.failed(reason)
				if last.IsZero() || time.Since(last) > 10*time.Second {
					_ = store.SetPrimary(false)
				}
			}
			cancel()
		}
	}()
}

// syncWait is how long an idle exchange waits on the cloud for a change. It
// stays well inside the 8 s step so a slow link still gets its answer.
const syncWait = 4 * time.Second

// syncHealth logs board sync failures and recovery once per change.
type syncHealth struct {
	reason string
	since  time.Time
}

func (h *syncHealth) failed(reason string) {
	if reason == h.reason {
		return
	}
	if h.reason == "" {
		h.since = time.Now()
	}
	h.reason = reason
	log.Printf("board sync failing: %s", reason)
}

func (h *syncHealth) ok() {
	if h.reason != "" {
		log.Printf("board sync recovered after %s", time.Since(h.since).Round(time.Second))
	}
	h.reason = ""
}

func hasWebP(missing []board.MissingAttachment) bool {
	for _, m := range missing {
		if m.Attachment.MediaType == "image/webp" {
			return true
		}
	}
	return false
}

type attachmentCaller interface {
	call(context.Context, string, string, any) (json.RawMessage, error)
}

// attachmentPuller drains missing attachments from the cloud in the background
// after metadata/event catch-up, so historical images never stall initial sync
// or live event delivery (FEN-587).
type attachmentPuller struct {
	parent context.Context
	cancel context.CancelFunc
	done   chan struct{}
	scope  string
}

func newAttachmentPuller(parent context.Context) *attachmentPuller {
	return &attachmentPuller{parent: parent}
}

func (p *attachmentPuller) reset() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	if p.done != nil {
		<-p.done
		p.done = nil
	}
	p.scope = ""
}

func (p *attachmentPuller) stop() {
	p.reset()
}

func (p *attachmentPuller) wake(lifecycle context.Context, remote attachmentCaller, store board.Store) {
	if p.done != nil {
		select {
		case <-p.done:
			p.done = nil
			p.cancel = nil
		default:
			if p.scope == store.Namespace {
				return
			}
			p.reset()
		}
	}
	ctx, cancel := context.WithCancel(lifecycle)
	stopParent := context.AfterFunc(p.parent, cancel)
	done := make(chan struct{})
	p.cancel = func() {
		stopParent()
		cancel()
	}
	p.done = done
	p.scope = store.Namespace
	go func() {
		defer close(done)
		defer stopParent()
		defer cancel()
		for ctx.Err() == nil {
			missing := store.MissingAttachments()
			if len(missing) == 0 {
				return
			}
			pass, stopPass := context.WithTimeout(ctx, 30*time.Second)
			err := syncBoardAttachments(pass, remote, store, nil, missing)
			stopPass()
			if err != nil {
				return
			}
		}
	}()
}

func syncBoardAttachments(ctx context.Context, remote attachmentCaller, local board.Store, push, pull []board.MissingAttachment) error {
	var failures []error
	for _, missing := range push {
		chunk, err := local.ReadAttachmentChunkSize(missing.Attachment.ID, missing.Offset, 32<<10)
		if err != nil {
			continue
		}
		// The thumbnail already travelled with the request metadata. Repeating
		// its base64 payload in every chunk wastes much of a slow link.
		chunk.Attachment.Thumbnail = ""
		attempt, cancel := context.WithTimeout(ctx, 8*time.Second)
		_, err = remote.call(attempt, "POST", "/v1/attachments/"+chunk.Attachment.ID, chunk)
		cancel()
		if err != nil {
			failures = append(failures, err)
		}
	}
	pulled := 0
	for _, missing := range pull {
		raw, err := remote.call(ctx, "GET", fmt.Sprintf("/v1/attachments/%s/%d", missing.Attachment.ID, missing.Offset), nil)
		if err != nil {
			// FEN-581: a new Mac signing in to an account with many images
			// pulls them for minutes. Running out of this exchange's image
			// time after chunks landed is progress, not a broken link: the
			// rest comes with the next exchange. Counting it as a failure
			// kept the board "Offline" and new threads out of the Sessions
			// list until every image had arrived.
			if pulled > 0 && ctx.Err() != nil {
				break
			}
			return err
		}
		var chunk board.AttachmentChunk
		if json.Unmarshal(raw, &chunk) != nil {
			return fmt.Errorf("invalid attachment chunk")
		}
		if chunk.Attachment.ID != missing.Attachment.ID || chunk.Offset != missing.Offset {
			return fmt.Errorf("attachment identity mismatch")
		}
		if err = local.WriteAttachmentChunk(chunk); err != nil {
			return err
		}
		pulled++
	}
	return errors.Join(failures...)
}

func boardRouting(s *daemonServices, store board.Store) board.Routing {
	result, _, _ := planBoardRouting(s, store)
	return result
}

// planBoardRouting returns the routing to publish, the selection it reflects,
// and whether this device may publish at all.
func planBoardRouting(s *daemonServices, store board.Store) (board.Routing, map[string]bool, bool) {
	result := store.Routing()
	if boardTestIsolated(s.home) {
		return result, nil, false
	}
	if store.Namespace != "" && store.Namespace != "local" && !store.InitialSyncDone() {
		return result, nil, false
	}
	s.mu.Lock()
	known := s.config.RuntimeID != ""
	device := s.config.Device
	force := s.routingClaim
	selected := map[string]bool{}
	for agent, v := range s.selected {
		if v {
			selected[agent] = true
		}
	}
	s.mu.Unlock()
	if !known {
		var saved struct {
			Agents []string `json:"agents"`
		}
		if raw, err := os.ReadFile(runta.TakeoverPreferencesPath(s.home)); err == nil && json.Unmarshal(raw, &saved) == nil {
			known = true
			for _, agent := range saved.Agents {
				selected[agent] = true
			}
		}
	}
	if !known || device == "" {
		return result, nil, false
	}
	now := routingNow(store)
	if !mayClaimBoardRouting(result, device, now, force) {
		return result, nil, false
	}
	return applyBoardRouting(result, device, selected, now, force), selected, true
}

// publishBoardRouting writes this device's routing when it may publish and the
// content differs. Unchanged routing takes no lock and wakes no replication.
func publishBoardRouting(s *daemonServices, store board.Store) error {
	routing, _, ok := planBoardRouting(s, store)
	if !ok {
		return nil
	}
	if err := store.SetRouting(routing); err != nil {
		return err
	}
	s.mu.Lock()
	if s.routingClaim && routing.Device == s.config.Device {
		s.routingClaim = false
	}
	s.mu.Unlock()
	return nil
}

func routingNow(store board.Store) time.Time {
	if store.Now != nil {
		return store.Now().UTC()
	}
	return time.Now().UTC()
}

// routingHasLocations reports whether peers have already published where
// agents run.
func routingHasLocations(locations map[string]string) bool {
	for _, location := range locations {
		if location == "local" || location == "cloud" {
			return true
		}
	}
	return false
}

// boardTestIsolated reports whether this process or home directory is marked
// as an isolated test/QA environment that must never publish shared routing or
// claim primary execution on a user's board (FEN-697).
func boardTestIsolated(home string) bool {
	for _, key := range []string{"FENNEC_TEST_MODE", "FENNEC_ISOLATED_TEST", "FENNEC_NO_ROUTING_PUBLISH"} {
		switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
		case "1", "true", "yes":
			return true
		}
	}
	if home != "" {
		if _, err := os.Stat(filepath.Join(home, ".config", "fennec", "test-mode")); err == nil {
			return true
		}
	}
	return false
}

// canPublishBoardRouting reports whether this device may write shared
// routing.json. Cloud-backed boards wait for initial sync so a newly attached
// device never claims an empty local copy before learning the cloud's owner.
// Non-owners publish only after the holder's lease is stale (COD-91) unless
// fen takeover routing forced a claim.
func canPublishBoardRouting(home string, store board.Store, device string) bool {
	if boardTestIsolated(home) {
		return false
	}
	if store.Namespace != "" && store.Namespace != "local" && !store.InitialSyncDone() {
		return false
	}
	return mayClaimBoardRouting(store.Routing(), device, routingNow(store), false)
}

// ownsBoardRouting reports whether this device may rewrite the full agent
// location map and Device right now (no forced takeover).
func ownsBoardRouting(existing board.Routing, device string) bool {
	return mayClaimBoardRouting(existing, device, time.Now().UTC(), false)
}

func mayClaimBoardRouting(existing board.Routing, device string, now time.Time, force bool) bool {
	if boardTestIsolated("") || device == "" {
		return false
	}
	if force {
		return true
	}
	if existing.Device == "" {
		return !routingHasLocations(existing.Locations)
	}
	if existing.Device == device {
		return true
	}
	return board.RoutingLeaseExpired(existing, now)
}

func refreshRoutingLease(lease string, now time.Time) string {
	if lease != "" {
		if at, err := time.Parse(time.RFC3339, lease); err == nil && now.Sub(at) < board.RoutingLeaseRefresh {
			return lease
		}
	}
	return now.UTC().Format(time.RFC3339)
}

// applyBoardRouting updates shared routing only for a device that may claim it
// (owner, empty board, stale lease, or explicit fen takeover routing).
// Non-primary peers leave shared routing unchanged (FEN-697).
func applyBoardRouting(existing board.Routing, device string, selected map[string]bool, now time.Time, force bool) board.Routing {
	result := board.Routing{
		Device:    existing.Device,
		LeaseAt:   existing.LeaseAt,
		Locations: map[string]string{},
	}
	for agent, location := range existing.Locations {
		result.Locations[agent] = location
	}
	if !mayClaimBoardRouting(existing, device, now, force) {
		return result
	}
	for agent := range board.Agents {
		result.Locations[agent] = "cloud"
	}
	result.Device = device
	result.LeaseAt = refreshRoutingLease(result.LeaseAt, now)
	result.Takeover = force
	return result
}

// mayClaimBoardPrimary is true when this Mac may become the board's local
// runner primary. A newly joined device or isolated test environment must
// not claim primary once the board already has routing or another device owns
// it; the first non-test device on an empty board still may. A stale lease
// lets a peer claim primary.
func mayClaimBoardPrimary(home string, store board.Store, device string) bool {
	if boardTestIsolated(home) {
		return false
	}
	return mayClaimBoardRouting(store.Routing(), device, routingNow(store), false)
}

func shellArgument(value string) string {
	out := "'"
	for _, r := range value {
		if r == '\'' {
			out += "'\\''"
		} else {
			out += string(r)
		}
	}
	return out + "'"
}

type threadMacExecutor struct {
	core      *boardLocalCore
	home, exe string
	store     board.Store
}

func (e threadMacExecutor) board() board.Store {
	if e.store.Home != "" {
		return e.store
	}
	return board.Store{Home: e.home, Role: "local"}
}

func (e threadMacExecutor) List(ctx context.Context) ([]threadrunner.Session, error) {
	raw, err := e.core.call(ctx, "terminal.list", threadrunner.ListAll)
	if err != nil {
		return nil, err
	}
	var list struct {
		Terminals []struct {
			Address  string            `json:"address"`
			State    string            `json:"state"`
			Cwd      string            `json:"cwd"`
			Title    string            `json:"title"`
			Labels   map[string]string `json:"labels"`
			Status   json.RawMessage   `json:"status"`
			Records  json.RawMessage   `json:"records"`
			StatusMS int64             `json:"status_ms"`
		} `json:"terminals"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return nil, fmt.Errorf("invalid local terminal listing")
	}
	out := []threadrunner.Session{}
	for _, t := range list.Terminals {
		s := threadrunner.NewSession(t.Labels["fennec.session"], t.Address, t.State, t.Title, t.Status, t.Records, t.StatusMS)
		s.Cwd = t.Cwd
		s.Project = board.LabelProject(t.Labels)
		s.Request, _ = strconv.Atoi(t.Labels["fennec.request"])
		out = append(out, s)
	}
	return out, nil
}

// Query calls this Mac's herdr-core (types answers, THI-176).
func (e threadMacExecutor) Query(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return e.core.call(ctx, method, params)
}
func (e threadMacExecutor) End(ctx context.Context, address string) error {
	_, err := e.core.call(ctx, "terminal.kill", map[string]any{"terminal": address})
	return err
}
func (e threadMacExecutor) Start(ctx context.Context, p board.Project, request board.Request, prompt board.Prompt) error {
	terminal, continued, err := e.continueThread(ctx, p.ID, request.Number)
	if err != nil {
		return err
	}
	return threadrunner.SendRequest(ctx, e.board(), e.core.call, terminal.Address, request, prompt.For(continued))
}

// cloudReadyAgents is the agents ready on the cloud computer (its
// /v1/agents), for the starter project's agents (FEN-603). Nil when the cloud
// can't say in time; the starter then keeps the old default.
func cloudReadyAgents(ctx context.Context, remote boardClient) []string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := remote.call(ctx, "GET", agentsPath, nil)
	if err != nil {
		log.Printf("starter project: cloud agents: %v", err)
		return nil
	}
	return parseReadyAgents(raw)
}

func parseReadyAgents(raw json.RawMessage) []string {
	var list struct {
		Agents []struct {
			Agent string `json:"agent"`
		} `json:"agents"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	var out []string
	for _, a := range list.Agents {
		out = append(out, a.Agent)
	}
	return out
}
