package board

import (
	"fmt"
	"strings"
	"time"
)

type ConnectionFollowup struct {
	LastWake time.Time `json:"last_wake,omitempty"`
	Attempts int       `json:"attempts,omitempty"`
}

func (state ConnectionFollowup) due(now time.Time) bool {
	if state.Attempts == 0 {
		return true
	}
	delay := 7 * 24 * time.Hour
	if state.Attempts == 1 {
		delay = 24 * time.Hour
	} else if state.Attempts == 2 {
		delay = 48 * time.Hour
	}
	return !now.Before(state.LastWake.Add(delay))
}

func connectionNeedsHelp(watcher Watcher) bool {
	return watcher.State == WatcherActive && (watcher.Connection == "reauth" || watcher.Connection == "disconnected" || watcher.Connection == "error")
}

func (s Store) FollowUpRoutineConnections(project, ingestion string, now time.Time) (bool, error) {
	watchers, err := s.Watchers(project)
	if err != nil {
		return false, err
	}
	fired := false
	_, err = s.changeMain(project, func(channel *MainChannel) error {
		states := make(map[string]ConnectionFollowup)
		for _, watcher := range watchers.Watchers {
			if connectionNeedsHelp(watcher) {
				states[watcher.Name] = channel.ConnectionFollowups[watcher.Name]
			}
		}
		channel.ConnectionFollowups = states
		if channel.Working || channel.InFlight != nil {
			return nil
		}
		for _, message := range channel.MainPending() {
			if message.Wake != nil && message.Wake.Kind == "routine-connection" {
				return nil
			}
		}
		var due []string
		for _, watcher := range watchers.Watchers {
			state, exists := states[watcher.Name]
			if !exists || !state.due(now) {
				continue
			}
			due = append(due, watcher.Name)
			state.LastWake = now
			state.Attempts++
			states[watcher.Name] = state
		}
		if len(due) == 0 {
			return nil
		}
		wake := OwnerWake{Ingestion: ingestion, Kind: "routine-connection", Finding: "Help finish service setup", Count: len(due)}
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
	watchers, err := s.Watchers(project)
	if err != nil {
		return "", err
	}
	var text strings.Builder
	text.WriteString("\n# Service setup follow-up\n\nOnly remind about due routines that still need help in the current list below. Combine all due services in one ordinary channel message. Explain each service, which capability is unavailable (using its purpose and verified evidence), and one concrete next action. First initiate the service's supported authorization flow yourself and provide its real, current authorization link or existing embedded login flow. Never invent a URL, reuse an expired login, ask for passwords/tokens in chat, or make the person run setup commands. Keep the login process alive and verify completion; mark connected only after verification. For disconnected services, finish first-time setup through this same flow. For errors, diagnose and repair autonomously first; involve the person only if their action is necessary. Re-read state before posting; skip recovered/stopped routines. Do not post internal state names or implementation terms. Use the person's language for prose and the app language for controls. Unanswered setup is followed up after one day, then two days, then weekly; do not add extra reminders between scheduled wakes.\n")
	for _, watcher := range watchers.Watchers {
		if connectionNeedsHelp(watcher) {
			fmt.Fprintf(&text, "\n- %s (%s): connection=%s; purpose=%s; connection note=%s\n", watcher.Name, watcher.Title, watcher.Connection, watcher.What, watcher.ConnectionNote)
		}
	}
	return text.String(), nil
}
