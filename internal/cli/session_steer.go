package cli

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	"fennec/internal/board"
)

// steerConfirmTimeout is how long `fen session steer` waits for the agent to
// submit the follow-up when --timeout is not given: the scheduler's own
// confirmation window plus the time it needs to type and upload.
const steerConfirmTimeout = 150 * time.Second

// steerPollEvery is how often the board is read while waiting.
var steerPollEvery = 500 * time.Millisecond

func notSubmitted(reason string) error {
	reason = strings.Join(strings.Fields(reason), " ")
	if !strings.HasPrefix(reason, board.NotSubmittedPrefix) {
		reason = board.NotSubmittedPrefix + reason
	}
	if strings.Contains(reason, board.SessionFinishedFailure) {
		return &sessionCommandError{code: "session_finished", message: board.SessionFinishedFailure, exit: 6}
	}
	return &sessionCommandError{code: "not_submitted", message: reason, exit: 1}
}

// confirmSteer holds the result of `fen session steer` until the agent has
// submitted the follow-up. POST /continue only writes it to the board; the
// scheduler then types it into the session and confirms Cursor took it (it
// can otherwise sit in the follow-ups box or as "[Pasted text]"). Delivered
// means the message belongs to a run whose input was confirmed. A request the
// scheduler gave up on (unknown or failed) or a wait that ends first reports
// "queued, not submitted: <reason>" and exits non-zero.
func confirmSteer(ctx context.Context, call sessionCaller, path string, posted json.RawMessage, output io.Writer) error {
	var request board.Request
	if err := json.Unmarshal(posted, &request); err != nil {
		return err
	}
	uid := ""
	for i := len(request.Messages) - 1; i >= 0; i-- {
		if request.Messages[i].FollowUp {
			uid = request.Messages[i].UID
			break
		}
	}
	if uid == "" {
		return notSubmitted("the follow-up was not recorded")
	}
	path = strings.TrimSuffix(path, "/continue")
	for {
		verdict, reason := steerVerdict(request, uid)
		switch verdict {
		case "delivered":
			return json.NewEncoder(output).Encode(withDelivery(posted, "delivered"))
		case "failed":
			return notSubmitted(reason)
		}
		select {
		case <-ctx.Done():
			return notSubmitted("not confirmed before the wait ended (" + reason + "); inspect status before sending it again")
		case <-time.After(steerPollEvery):
		}
		var raw json.RawMessage
		if err := call(ctx, "board.call", map[string]any{"method": "GET", "path": path, "body": nil}, &raw); err != nil {
			if ctx.Err() != nil {
				continue
			}
			return err
		}
		var latest board.Request
		if err := json.Unmarshal(raw, &latest); err != nil {
			return err
		}
		request, posted = latest, raw
	}
}

// steerVerdict classifies the follow-up with the given UID: "delivered",
// "failed" (with the reason) or "waiting" (with what it waits for).
func steerVerdict(request board.Request, uid string) (string, string) {
	failure := request.Failure
	switch request.Status {
	case board.Unknown, board.Failed:
		if failure == "" {
			failure = board.UnconfirmedFailure
		}
		return "failed", failure
	}
	for i := len(request.Runs) - 1; i >= 0; i-- {
		run := request.Runs[i]
		for _, id := range run.InputUIDs {
			if id != uid {
				continue
			}
			switch run.State {
			case "starting":
				return "waiting", "the agent session is still starting"
			case "unknown", "input_unknown", "not_started":
				return "failed", failure
			}
			return "delivered", ""
		}
	}
	switch request.Status {
	case board.Working:
		return "waiting", "the agent has not confirmed it yet"
	}
	return "waiting", "the request is " + request.Status + " and has not started a run for it yet"
}

// withDelivery adds the confirmed delivery to the request JSON.
func withDelivery(raw json.RawMessage, state string) json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return raw
	}
	fields["delivery"], _ = json.Marshal(map[string]string{"state": state})
	out, err := json.Marshal(fields)
	if err != nil {
		return raw
	}
	return out
}
