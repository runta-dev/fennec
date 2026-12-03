package board

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type ConnectionFollowup struct {
	WakeID       int       `json:"wake_id,omitempty"`
	LastReminder time.Time `json:"last_reminder,omitempty"`
	Reminders    int       `json:"reminders,omitempty"`
	Connection   string    `json:"connection,omitempty"`
	LastWake     time.Time `json:"last_wake,omitempty"`
	Attempts     int       `json:"attempts,omitempty"`
	// Requested: the person tapped the service's status in Routines and is
	// waiting for its login screen or authorization link (FEN-689).
	Requested bool `json:"requested,omitempty"`
	// Blocker says why no login entry could be offered (FEN-689): such a
	// message is not a reminder, so the backoff does not start. BlockedOn
	// are the threads that provide the missing entry; the reminder is due
	// again as soon as none of them is still being worked on.
	Blocker   string    `json:"blocker,omitempty"`
	BlockedOn []int     `json:"blocked_on,omitempty"`
	BlockedAt time.Time `json:"blocked_at,omitempty"`
}

// connectionFollowupsFile is the authoritative follow-up state (FEN-689 v3:
// adds requested and blocker fields; v2 and v1 stay for older readers).
const connectionFollowupsFile = "connection-followups-v3.json"

// BlockedRecheck is how often a login whose entry is unavailable for a
// reason no thread tracks is looked at again (FEN-689): an owner turn costs
// far more than the five-minute patrol, while a person whose service is
// down waits for it; an hour bounds both. A blocker tied to threads is
// rechecked the moment they finish, and daily in case one is forgotten.
const (
	BlockedRecheck       = time.Hour
	BlockedThreadRecheck = 24 * time.Hour
)

func (state ConnectionFollowup) blocked() bool {
	return state.Blocker != "" && !state.BlockedAt.IsZero()
}

func (state ConnectionFollowup) due(now time.Time) bool {
	if state.Attempts == 0 || state.Requested {
		return true
	}
	if state.blocked() && !state.BlockedAt.Before(state.LastWake) {
		delay := BlockedRecheck
		if len(state.BlockedOn) > 0 {
			delay = BlockedThreadRecheck
		}
		return !now.Before(state.BlockedAt.Add(delay))
	}
	if state.Reminders == 0 || state.LastReminder.Before(state.LastWake) {
		return !now.Before(state.LastWake.Add(NeedsFollowupBase))
	}
	delay := 7 * 24 * time.Hour
	if state.Reminders == 1 {
		delay = 24 * time.Hour
	} else if state.Reminders == 2 {
		delay = 48 * time.Hour
	}
	return !now.Before(state.LastReminder.Add(delay))
}

func connectionNeedsHelp(watcher Watcher) bool {
	return watcher.State == WatcherActive && (watcher.Connection == "reauth" || watcher.Connection == "disconnected" || watcher.Connection == "error")
}

func (s Store) routineConnections(project string) (WatcherFile, error) {
	watchers, err := s.Watchers(project)
	if err != nil {
		return watchers, err
	}
	var legacy struct {
		Integrations []struct {
			Status     string `json:"status"`
			StatusText string `json:"status_text"`
			Routines   []struct {
				Project string `json:"project"`
				Name    string `json:"name"`
			} `json:"routines"`
		} `json:"integrations"`
	}
	if err := readJSON(filepath.Join(s.root(), "integrations.json"), &legacy); err != nil && !errors.Is(err, ErrNotFound) {
		return watchers, err
	}
	for _, integration := range legacy.Integrations {
		for _, ref := range integration.Routines {
			if ref.Project != project {
				continue
			}
			watcher := watchers.Find(ref.Name)
			if watcher == nil || watcher.State != WatcherActive {
				continue
			}
			if integration.Status == "reauth" || (!connectionNeedsHelp(*watcher) && (integration.Status == "disconnected" || integration.Status == "error")) {
				watcher.Connection = integration.Status
				watcher.ConnectionNote = strings.TrimSpace(watcher.ConnectionNote + " " + integration.StatusText)
			}
		}
	}
	return watchers, nil
}

func (s Store) RoutineConnectionsStamp(project string) string {
	stamp := s.WatchersStamp(project)
	if info, err := os.Stat(filepath.Join(s.root(), "integrations.json")); err == nil {
		stamp += fmt.Sprintf("/%d-%d", info.Size(), info.ModTime().UnixNano())
	}
	// A finished blocking thread makes its login reminder due at once
	// (FEN-689), so the threads a blocker waits on are part of the stamp.
	var states map[string]ConnectionFollowup
	if readJSON(filepath.Join(s.MainDir(project), connectionFollowupsFile), &states) == nil {
		for _, name := range slices.Sorted(maps.Keys(states)) {
			for _, n := range states[name].BlockedOn {
				if info, err := os.Stat(s.requestPath(project, n)); err == nil {
					stamp += fmt.Sprintf("/%d:%d-%d", n, info.Size(), info.ModTime().UnixNano())
				}
			}
		}
	}
	return stamp
}

// threadsBlocking reports whether any of the threads is still being worked
// on, or waits for the person, so a login entry it provides is not there yet.
func (s Store) threadsBlocking(project string, numbers []int) bool {
	for _, n := range numbers {
		request, err := s.Request(project, n)
		if err == nil && (request.Status == Working || request.Status == NeedsYou || request.Status == LegacyQueued) {
			return true
		}
	}
	return false
}

func (s Store) FollowUpRoutineConnections(project, ingestion string, now time.Time) (bool, error) {
	return s.followUpRoutineConnections(project, ingestion, "", now)
}

// RequestRoutineLogin is the person tapping a service's connection status
// in Routines (FEN-689): Fennec is woken at once to put that service's login
// screen or authorization link in the channel, whatever the reminder
// backoff says. Only an active routine that needs a login can be asked.
func (s Store) RequestRoutineLogin(project, name string) error {
	watchers, err := s.routineConnections(project)
	if err != nil {
		return err
	}
	watcher := watchers.Find(name)
	if watcher == nil || !connectionNeedsHelp(*watcher) {
		return fmt.Errorf("%w: %q does not need a login", ErrInvalid, name)
	}
	_, err = s.followUpRoutineConnections(project, "board-patrol", watcher.Name, s.now())
	return err
}

func (s Store) followUpRoutineConnections(project, ingestion, requested string, now time.Time) (bool, error) {
	fired := false
	_, err := s.changeMain(project, func(channel *MainChannel) error {
		watchers, err := s.routineConnections(project)
		if err != nil {
			return err
		}
		states := make(map[string]ConnectionFollowup)
		for _, watcher := range watchers.Watchers {
			if connectionNeedsHelp(watcher) {
				state := channel.ConnectionFollowups[watcher.Name]
				if watcher.Connection == "reauth" && state.Connection != "" && state.Connection != "reauth" {
					state = ConnectionFollowup{}
				}
				state.Connection = watcher.Connection
				if state.blocked() && len(state.BlockedOn) > 0 && !s.threadsBlocking(project, state.BlockedOn) {
					// The entry it waited for may be there now: due at once.
					state.Blocker, state.BlockedOn, state.BlockedAt, state.Attempts = "", nil, time.Time{}, 0
				}
				if watcher.Name == requested {
					state.Requested = true
				}
				states[watcher.Name] = state
			}
		}
		channel.ConnectionFollowups = states
		var pending *MainMessage
		for _, message := range channel.MainPending() {
			if message.Wake != nil && message.Wake.Kind == "routine-connection" {
				for index := range channel.Messages {
					if channel.Messages[index].ID == message.ID {
						pending = &channel.Messages[index]
						break
					}
				}
				break
			}
		}
		var due []string
		for _, watcher := range watchers.Watchers {
			state, exists := states[watcher.Name]
			if !exists || !state.due(now) {
				continue
			}
			if pending != nil && (state.WakeID == pending.ID || slices.Contains(pending.Wake.Connections, watcher.Name) || state.LastWake.Equal(pending.At)) {
				if state.Attempts == 0 {
					state.LastWake = pending.At
					state.WakeID = pending.ID
					state.Attempts = 1
					states[watcher.Name] = state
				}
				continue
			}
			if state.Requested && state.Attempts > 0 && state.WakeID > 0 && !state.LastWake.IsZero() && watcher.Name != requested {
				// Asked earlier and the wake was taken: the owner is on it
				// (or retries after the usual interval).
				if now.Before(state.LastWake.Add(NeedsFollowupBase)) {
					continue
				}
			}
			due = append(due, watcher.Name)
			state.LastWake = now
			state.WakeID = channel.Next
			if pending != nil {
				state.WakeID = pending.ID
			}
			state.Attempts++
			states[watcher.Name] = state
		}
		if len(due) == 0 {
			return nil
		}
		asked := ""
		if requested != "" && slices.Contains(due, requested) {
			asked = " The person just tapped the status of " + requested + " in Routines and is waiting in the channel for its login screen or authorization link: post it now."
		}
		if pending != nil {
			pending.Wake.Connections = append(pending.Wake.Connections, due...)
			pending.Wake.Count += len(due)
			pending.Body += " Also due: " + strings.Join(due, ", ") + "." + asked
			return nil
		}
		wake := OwnerWake{Ingestion: ingestion, Kind: "routine-connection", Finding: "Help finish service setup", Count: len(due), Connections: due}
		channel.Messages = append(channel.Messages, MainMessage{ID: channel.Next, Author: MainEventAuthor, System: true, Quiet: true, Wake: &wake, At: now,
			Body: "Service setup follow-up is due for: " + strings.Join(due, ", ") + ". Re-read their current connection state before acting; recovered or stopped routines need no reminder. This scheduled reminder is intentional, not a duplicate finding. Follow the service setup instructions supplied with this turn." + asked})
		channel.Next++
		fired = true
		return nil
	})
	if err == nil && fired {
		err = s.LedgerFired(project, ingestion)
	}
	return fired, err
}

func (s Store) RoutineConnectionContext(project string) (string, error) {
	watchers, err := s.routineConnections(project)
	if err != nil {
		return "", err
	}
	channel, err := s.Main(project)
	if err != nil {
		return "", err
	}
	var text strings.Builder
	text.WriteString("\n# Service setup follow-up\n\nOnly remind about due routines that still need help in the current list below. Combine all due services in one ordinary channel message. Explain each service, which part works and which is unavailable (using its purpose and verified evidence), and one concrete next action. Never invent a URL, reuse an expired login, ask for passwords/tokens in chat, or make the person run setup commands. Keep the login process alive and verify completion; mark connected only after verification. For disconnected services, finish first-time setup through this same flow. For errors, diagnose and repair autonomously first; involve the person only if their action is necessary. Re-read state before posting; skip recovered/stopped routines. Do not post internal state names or implementation terms. Use the person's language for prose and the app language for controls. Unanswered setup is followed up after one day, then two days, then weekly; do not add extra reminders between scheduled wakes.\n")
	text.WriteString("Every reminder must carry a step the person can take right away: either the service's real, current authorization link (start its supported login flow yourself), or a login screen in the channel: `fen computer start PROJECT URL MESSAGE` opens the sign-in page on the cloud computer's persistent browser and posts it as a message the person signs in through. If a login screen for the service is already open in the channel and still works, point to it instead of opening another. A message without a link or an open login screen is not a reminder: it does not start the follow-up interval. This wake requires a visible login message when user action is still needed; do not finish silently or bury it in unrelated review summaries.\n")
	text.WriteString("If no login entry can be offered yet (the flow itself is broken or another thread is still building it), do not tell the person to wait: a previous 'wait for another thread' message does not complete setup, so recheck the available login flow now and try to fix or work around it first. If it is still unavailable, record the blocker with watcher action=login_blocked (name, text: what blocks it, blocked_on: the thread numbers providing the entry). You are woken again as soon as those threads finish (else within an hour), and then send the reminder with its link or screen. Post about the blocker only if the person asked (requested below) or has not been told yet; never repeat the same blocker message.\n")
	text.WriteString("A running bot or a successful gateway connection does not complete a separate personal-account login; keep connection_parts accurate (e.g. bot connected, personal messages reauth) so the person sees which part works, and preserve the pending login until that part is verified.\n")
	text.WriteString("When posting the reminder, set post.setup to the routine identifiers it covers. This records actual reminder delivery; merely consuming this wake or posting unrelated updates does not count. If no reminder is recorded and help is still needed, the builtin retries after the existing 20-minute follow-up interval.\n")
	for _, watcher := range watchers.Watchers {
		if connectionNeedsHelp(watcher) {
			state := channel.ConnectionFollowups[watcher.Name]
			if !state.Requested && state.Reminders > 0 && !state.LastReminder.Before(state.LastWake) && !state.due(s.now()) {
				continue
			}
			fmt.Fprintf(&text, "\n- %s (%s): connection=%s; purpose=%s; connection note=%s", watcher.Name, watcher.Title, watcher.Connection, watcher.What, watcher.ConnectionNote)
			for _, part := range watcher.ConnectionParts {
				fmt.Fprintf(&text, "; part %q=%s", part.Name, part.State)
			}
			if state.Requested {
				text.WriteString("; requested: the person tapped its status and waits in the channel for the login entry, answer now")
			}
			if state.Blocker != "" {
				fmt.Fprintf(&text, "; last blocker: %s", state.Blocker)
				if len(state.BlockedOn) > 0 {
					fmt.Fprintf(&text, " (waiting on threads %v; recheck whether they now provide the entry)", state.BlockedOn)
				}
			}
			text.WriteString("\n")
		}
	}
	return text.String(), nil
}

// authLink finds a link the person can open to sign in: any web address but
// the local previews Fennec serves itself.
var authLink = regexp.MustCompile(`https?://([^\s/<>()\[\]"'` + "`" + `]+)`)

// loginEntryOffered reports whether message m, delivering a setup reminder
// for state's service, gives the person a step they can take right away
// (FEN-689): an authorization link in it, or a login screen (an embedded
// cloud computer) posted since the reminder's wake and still open.
func loginEntryOffered(c MainChannel, m MainMessage, state ConnectionFollowup) bool {
	for _, match := range authLink.FindAllStringSubmatch(m.Body, -1) {
		host := strings.ToLower(match[1])
		if i := strings.LastIndex(host, ":"); i >= 0 && !strings.Contains(host[i:], "]") {
			host = host[:i]
		}
		if host != "localhost" && host != "127.0.0.1" && host != "[::1]" && !strings.HasSuffix(host, ".localhost") {
			return true
		}
	}
	if m.Computer != nil && m.Computer.State == "active" {
		return true
	}
	for _, message := range c.Messages {
		if message.Computer != nil && message.Computer.State == "active" && message.ID >= state.WakeID && message.ID <= m.ID {
			return true
		}
	}
	return false
}

// blockerSummary keeps the start of a message that explained why no login
// entry could be offered, for the next reminder's context.
func blockerSummary(body string) string {
	body = strings.Join(strings.Fields(body), " ")
	if runes := []rune(body); len(runes) > 200 {
		body = string(runes[:200]) + "…"
	}
	if body == "" {
		body = "no login entry available"
	}
	return body
}

// BlockRoutineLogin records, without a message, that a service's login
// entry is still unavailable (FEN-689): the reminder stays undelivered and
// is due again when the blocking threads finish, else after BlockedRecheck.
func (s Store) BlockRoutineLogin(project, name, blocker string, on []int) error {
	blocker = strings.TrimSpace(blocker)
	if blocker == "" {
		return fmt.Errorf("%w: say what blocks the login", ErrInvalid)
	}
	_, err := s.changeMain(project, func(c *MainChannel) error {
		state, exists := c.ConnectionFollowups[name]
		if !exists {
			return fmt.Errorf("%w: %q has no pending login", ErrInvalid, name)
		}
		state.Blocker, state.BlockedOn, state.BlockedAt, state.Requested = blockerSummary(blocker), slices.Clone(on), s.now(), false
		c.ConnectionFollowups[name] = state
		return nil
	})
	return err
}
