package board

import "strings"

const (
	SessionIdle    = "idle"
	SessionStopped = "stopped"
)

func SessionState(state string) string {
	switch state {
	case "", SessionStopped:
		return state
	case Working, "starting", "running", "live":
		return Working
	case Failed, Unknown, "input_unknown", "not_started":
		return Failed
	default:
		return SessionIdle
	}
}

func (r Request) SessionStatus() string {
	status := SessionState(r.Status)
	if status == SessionIdle && (r.FailureCode == FailureCodeStopped || len(r.Runs) > 0 && r.Runs[len(r.Runs)-1].State == SessionStopped) {
		return SessionStopped
	}
	return status
}

func (r Request) SessionReport() string {
	for index := len(r.Messages) - 1; index >= 0; index-- {
		message := r.Messages[index]
		if message.RunID != "" && message.RunID != r.Session {
			continue
		}
		if message.FollowUp || message.InSession || message.Permission != nil {
			continue
		}
		if message.Body != "" && (message.Agent != "" || message.Author != r.Author && Agents[message.Author]) {
			return message.Body
		}
	}
	return ""
}

func (r Request) SessionSummary() string {
	return sessionPreview(r.SessionReport())
}

func sessionPreview(text string) string {
	if len(text) <= 4096 {
		return text
	}
	return strings.ToValidUTF8(text[:4096], "")
}
