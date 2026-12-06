package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Session output and stop always address the terminal of the thread's latest
// run, falling back to the thread session only when it has no runs.
func TestPropertySessionOutputStopTargetLatestRunTerminal(t *testing.T) {
	proptest.Run(t, 80, func(t *testing.T, r *rand.Rand) {
		session := proptest.Pick(r, "", fmt.Sprintf("run-%d", r.Intn(100)))
		request := map[string]any{"number": 1, "session": session}
		var runs []map[string]any
		for i := range r.Intn(4) {
			runs = append(runs, map[string]any{"id": fmt.Sprintf("run-%d", r.Intn(100)), "session": proptest.Pick(r, "", fmt.Sprintf("term-%d-%d", i, r.Intn(100))), "state": "running"})
		}
		if runs != nil {
			request["runs"] = runs
		}
		want := session
		if len(runs) > 0 {
			want = runs[len(runs)-1]["session"].(string)
		}
		raw, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		action := proptest.Pick(r, "output", "stop")
		var targeted []any
		var output bytes.Buffer
		err = runSessionCommand([]string{action, "--project", "p", "--number", "1"}, strings.NewReader(""), &output, func(_ context.Context, method string, params map[string]any, into any) error {
			if method == "board.call" {
				return json.Unmarshal(raw, into)
			}
			targeted = append(targeted, params["session_id"])
			return json.Unmarshal([]byte(`{}`), into)
		})
		if want == "" {
			if len(targeted) != 0 || action == "stop" && ExitCode(err) != 6 || action == "output" && err != nil {
				t.Fatalf("%s on %s without a terminal: targeted %v, err %v", action, raw, targeted, err)
			}
			return
		}
		if err != nil || len(targeted) != 1 || targeted[0] != want {
			t.Fatalf("%s on %s targeted %v (err %v), want %q", action, raw, targeted, err, want)
		}
	})
}
