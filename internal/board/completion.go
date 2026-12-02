package board

import "time"

func (r Request) CompletionTime() time.Time {
	if r.Status != Resolved {
		return time.Time{}
	}
	if r.DoneAt != nil {
		return *r.DoneAt
	}
	if r.Closed != nil {
		return r.Closed.At
	}
	return time.Time{}
}

func (r Request) OutcomeTime() time.Time {
	if r.Status == Resolved {
		return r.CompletionTime()
	}
	return r.Updated
}
