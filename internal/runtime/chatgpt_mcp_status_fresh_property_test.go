package runtime

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A thread-less MCP status request reaches the app-server only when no answer is stored for the current config, or the stored answer is at least ten minutes old and no refresh is already running; stored answers are given to ChatGPT at once.
func TestPropertyMCPStatusRefreshesOnlyStaleAnswers(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	previous := mcpStatusNow
	mcpStatusNow = func() time.Time { return now }
	t.Cleanup(func() { mcpStatusNow = previous })
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		codexHome := filepath.Join(home, "codex")
		os.MkdirAll(codexHome, 0700)
		filter := NewChatGPTPathFilter(rolloutProviderConn{codexHome: codexHome}, home, "").(*chatgptPathFilter)
		type waiting struct {
			refresh bool
			config  string
		}
		var (
			config     = ""
			stored     = false
			storedFor  string
			storedAt   time.Time
			refreshing = false
			pending    = map[string]waiting{}
			trace      []string
		)
		for step := 0; step < 14; step++ {
			switch action := r.Intn(8); {
			case action < 3:
				id := fmt.Sprint(step)
				request := []byte(`{"id":` + id + `,"method":"mcpServerStatus/list","params":{"detail":"toolsAndAuthOnly","limit":100}}`)
				forward, answer := filter.statusRequest(request)
				trace = append(trace, "ask "+id)
				switch {
				case !stored || storedFor != config:
					if !bytes.Equal(forward, request) || answer != nil {
						t.Fatalf("%v: unanswered request forwarded as %q, answered %q", trace, forward, answer)
					}
					pending[id] = waiting{false, config}
				case refreshing || now.Sub(storedAt) < mcpStatusFresh:
					if forward != nil || answer == nil {
						t.Fatalf("%v: stored answer %s old (refreshing=%v) sent %q to the app-server", trace, now.Sub(storedAt), refreshing, forward)
					}
				default:
					var refresh jsonRPCRequest
					if answer == nil || json.Unmarshal(forward, &refresh) != nil || refresh.Method != "mcpServerStatus/list" || string(refresh.ID) == id {
						t.Fatalf("%v: stale answer %s old not refreshed: forward %q answer %q", trace, now.Sub(storedAt), forward, answer)
					}
					refreshing = true
					pending[string(refresh.ID)] = waiting{true, config}
				}
				if answer != nil {
					var response jsonRPCResponse
					if json.Unmarshal(answer, &response) != nil || string(response.ID) != id || len(response.Result) == 0 {
						t.Fatalf("%v: answer %q", trace, answer)
					}
				}
			case action < 5 && len(pending) > 0:
				var ids []string
				for id := range pending {
					ids = append(ids, id)
				}
				id := ids[r.Intn(len(ids))]
				wait := pending[id]
				delete(pending, id)
				trace = append(trace, "reply "+id)
				delivered := filter.statusResponse([]byte(`{"id":` + id + `,"result":{"data":[{"name":"` + proptest.Word(r, 6) + `"}]}}`))
				if delivered == wait.refresh {
					t.Fatalf("%v: response %s delivered=%v", trace, id, delivered)
				}
				stored, storedFor, storedAt = true, wait.config, now
				if wait.refresh {
					refreshing = false
				}
			case action < 7:
				advance := proptest.Pick(r, time.Second, 3*time.Minute, mcpStatusFresh-time.Millisecond, mcpStatusFresh, 11*time.Minute)
				now = now.Add(advance)
				trace = append(trace, "wait "+advance.String())
			default:
				config = proptest.Pick(r, "", "[mcp_servers.a]\ncommand = 'a'\n", "[mcp_servers.b]\ncommand = 'b'\n")
				if config == "" {
					os.Remove(filepath.Join(codexHome, "config.toml"))
				} else {
					os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(config), 0600)
				}
				trace = append(trace, "config")
			}
		}
	})
}
