package board

import "time"

func (r Request) runningSince() *time.Time {
	if r.Status != Working && r.Status != LegacyQueued {
		return nil
	}
	at := r.Created
	if len(r.Runs) > 0 {
		if started := r.Runs[len(r.Runs)-1].Started; !started.IsZero() {
			at = started
		}
	}
	for _, message := range r.Messages {
		if message.FollowUp && message.At.After(at) {
			at = message.At
		}
	}
	if at.IsZero() {
		return nil
	}
	return &at
}
