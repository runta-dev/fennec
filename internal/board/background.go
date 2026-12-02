package board

import "strings"

// Background is what a thread was asked for, for the owner agent's review
// message and patrol findings (FEN-334): the person's own words and their
// screenshots: the thread's Origin when the owner agent kept it (FEN-330),
// else its first message (the request as filed) and its images.
func Background(r Request) (string, []Attachment) {
	if r.Origin != nil && (strings.TrimSpace(r.Origin.Body) != "" || len(r.Origin.Attachments) > 0) {
		return strings.TrimSpace(r.Origin.Body), r.Origin.Attachments
	}
	if len(r.Messages) == 0 {
		return "", nil
	}
	first := r.Messages[0]
	return strings.TrimSpace(first.Body), first.Attachments
}

// LastAgentMessage is the newest message a thread's agent wrote: its own
// summary of what it did. No format is imposed on it (FEN-330).
func LastAgentMessage(r Request) (Message, bool) {
	for i := len(r.Messages) - 1; i >= 0; i-- {
		if r.Messages[i].Agent != "" {
			return r.Messages[i], true
		}
	}
	return Message{}, false
}
