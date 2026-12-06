package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// A steer is reported delivered only once a run whose input includes the
// follow-up was confirmed; a request given up on, or a wait that ends first,
// reports not submitted.
func TestPropertySteerDeliveredOnlyAfterConfirmedRun(t *testing.T) {
	old := steerPollEvery
	steerPollEvery = time.Millisecond
	t.Cleanup(func() { steerPollEvery = old })
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		uid := "follow-" + proptest.Word(r, 12)
		build := func(kind string) board.Request {
			request := board.Request{Number: 1 + r.Intn(50), Status: proptest.Pick(r, board.Working, board.NeedsYou, board.Review)}
			request.Messages = []board.Message{{ID: 1, Author: "me", Body: "start"}, {ID: 2, Author: "me", Body: proptest.Text(r, 20), FollowUp: true, UID: uid}}
			earlier := board.Run{ID: proptest.Word(r, 6), State: "done", InputUIDs: []string{"earlier-" + proptest.Word(r, 12)}}
			if r.Intn(2) == 0 {
				request.Runs = append(request.Runs, earlier)
			}
			switch kind {
			case "waiting":
				if r.Intn(2) == 0 {
					request.Runs = append(request.Runs, board.Run{ID: proptest.Word(r, 6), State: "starting", InputUIDs: []string{uid}})
				}
			case "delivered":
				request.Runs = append(request.Runs, board.Run{ID: proptest.Word(r, 6), State: proptest.Pick(r, "live", "idle", "done"), InputUIDs: []string{uid}})
			case "failed":
				if r.Intn(2) == 0 {
					request.Status = proptest.Pick(r, board.Unknown, board.Failed)
				} else {
					request.Runs = append(request.Runs, board.Run{ID: proptest.Word(r, 6), State: proptest.Pick(r, "unknown", "input_unknown", "not_started"), InputUIDs: []string{uid}})
				}
			}
			return request
		}
		kinds := make([]string, 1+r.Intn(5))
		outcome := "waiting"
		for i := range kinds {
			kinds[i] = proptest.Pick(r, "waiting", "waiting", "delivered", "failed")
			if outcome == "waiting" {
				outcome = kinds[i]
			}
		}
		states := make([]json.RawMessage, len(kinds))
		for i, kind := range kinds {
			states[i], _ = json.Marshal(build(kind))
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		next := 1
		call := func(ctx context.Context, method string, params map[string]any, into any) error {
			if method != "board.call" || params["method"] != "GET" || params["path"] != "/v1/projects/p/requests/1" {
				t.Errorf("unexpected call %s %v", method, params)
			}
			if next >= len(states) {
				cancel()
				return ctx.Err()
			}
			next++
			return json.Unmarshal(states[next-1], into)
		}
		var output bytes.Buffer
		err := confirmSteer(ctx, call, "/v1/projects/p/requests/1/continue", states[0], &output)
		switch outcome {
		case "delivered":
			var reply struct {
				Delivery struct {
					State string `json:"state"`
				} `json:"delivery"`
			}
			if err != nil || json.Unmarshal(output.Bytes(), &reply) != nil || reply.Delivery.State != "delivered" {
				t.Fatalf("kinds %v: %v %q, want delivered", kinds, err, output.String())
			}
		default:
			if err == nil || output.Len() != 0 || !strings.HasPrefix(err.Error(), board.NotSubmittedPrefix) && err.Error() != board.SessionFinishedFailure {
				t.Fatalf("kinds %v: %v %q, want not submitted", kinds, err, output.String())
			}
		}
	})
}
