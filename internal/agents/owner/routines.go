package owner

import "fennec/internal/board"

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
