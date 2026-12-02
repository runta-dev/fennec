package owner

import (
	"strings"

	"fennec/internal/board"
)

func intentInAgenda(candidate *board.DemandCandidate, agenda string) bool {
	for _, line := range strings.Split(agenda, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "- ") {
			continue
		}
		for _, evidence := range candidate.Evidence {
			if jaccard(tokens(line), tokens(evidence.Text)) >= 0.25 {
				return true
			}
		}
	}
	return false
}

func routineTriggers(triggers []board.WatcherTrigger) []board.WatcherTrigger {
	var relevant []board.WatcherTrigger
	for _, trigger := range triggers {
		switch trigger.Kind {
		case "thread_done", "thread_failed", "thread_stalled", "thread_sent_back", "repeat_question":
			if trigger.Watcher == "" {
				continue
			}
		}
		relevant = append(relevant, trigger)
	}
	return relevant
}
