package board

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
}

func (state ConnectionFollowup) due(now time.Time) bool {
	if state.Attempts == 0 {
		return true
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
	return stamp
}

func (s Store) FollowUpRoutineConnections(project, ingestion string, now time.Time) (bool, error) {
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
		if pending != nil {
			pending.Wake.Connections = append(pending.Wake.Connections, due...)
			pending.Wake.Count += len(due)
			pending.Body += " Also due: " + strings.Join(due, ", ") + "."
			return nil
		}
		wake := OwnerWake{Ingestion: ingestion, Kind: "routine-connection", Finding: "Help finish service setup", Count: len(due), Connections: due}
		channel.Messages = append(channel.Messages, MainMessage{ID: channel.Next, Author: MainEventAuthor, System: true, Quiet: true, Wake: &wake, At: now,
			Body: "Service setup follow-up is due for: " + strings.Join(due, ", ") + ". Re-read their current connection state before acting; recovered or stopped routines need no reminder. This scheduled reminder is intentional, not a duplicate finding. Follow the service setup instructions supplied with this turn."})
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
	text.WriteString("\n# Service setup follow-up\n\nOnly remind about due routines that still need help in the current list below. Combine all due services in one ordinary channel message. Explain each service, which capability is unavailable (using its purpose and verified evidence), and one concrete next action. First initiate the service's supported authorization flow yourself and provide its real, current authorization link or existing embedded login flow. Never invent a URL, reuse an expired login, ask for passwords/tokens in chat, or make the person run setup commands. Keep the login process alive and verify completion; mark connected only after verification. For disconnected services, finish first-time setup through this same flow. For errors, diagnose and repair autonomously first; involve the person only if their action is necessary. Re-read state before posting; skip recovered/stopped routines. Do not post internal state names or implementation terms. Use the person's language for prose and the app language for controls. Unanswered setup is followed up after one day, then two days, then weekly; do not add extra reminders between scheduled wakes.\n")
	text.WriteString("This wake requires a visible login/setup message when user action is still needed; do not finish silently or bury it in unrelated review summaries. A previous 'wait for another thread' message does not complete setup: recheck the available login flow now, initiate it, and show the next step. If no flow is available, explicitly explain the blocker and the next action instead of implying setup is done. A running bot or a successful gateway connection does not complete a separate personal-account login; preserve the pending login state until that capability is verified.\n")
	text.WriteString("When posting that message, set post.setup to the routine identifiers whose login instructions it contains. This records actual reminder delivery; merely consuming this wake or posting unrelated updates does not count. If no setup message is recorded and help is still needed, the builtin retries after the existing 20-minute follow-up interval.\n")
	for _, watcher := range watchers.Watchers {
		if connectionNeedsHelp(watcher) {
			state := channel.ConnectionFollowups[watcher.Name]
			if state.Reminders > 0 && !state.LastReminder.Before(state.LastWake) && !state.due(s.now()) {
				continue
			}
			fmt.Fprintf(&text, "\n- %s (%s): connection=%s; purpose=%s; connection note=%s\n", watcher.Name, watcher.Title, watcher.Connection, watcher.What, watcher.ConnectionNote)
		}
	}
	return text.String(), nil
}
