package cli

import (
	"context"
	"encoding/json"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// For session create and steer, --body-file <path> is the same as piping the
// file to --body -: the same text is posted, or both are refused as invalid
// input before the daemon is called.
func TestPropertySessionBodyFileMatchesBodyFromStdin(t *testing.T) {
	dir := t.TempDir()
	proptest.Run(t, 120, func(t *testing.T, r *rand.Rand) {
		content := proptest.Pick(r, proptest.Text(r, 200), "  \n\t", strings.Repeat(proptest.Pick(r, "x", proptest.Multibyte(r)), r.Intn(70<<10/4))+proptest.Text(r, 8))
		if r.Intn(10) == 0 {
			content = strings.Repeat("y", 64<<10-r.Intn(2)) + proptest.Pick(r, "", "z")
		}
		path := filepath.Join(dir, "body.txt")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		args := proptest.Pick(r,
			[]string{"create", "--project", "p", "--title", "Title", "--agent", "codex", "--local", "--json"},
			[]string{"steer", "--project", "p", "--number", "1", "--json"})
		post := func(extra []string, stdin string) (string, int, error) {
			posted, calls := "", 0
			err := runSessionCommand(slices.Concat(args, extra), strings.NewReader(stdin), io.Discard, func(_ context.Context, method string, params map[string]any, into any) error {
				calls++
				if body, ok := params["body"].(map[string]any); ok {
					posted, _ = body["body"].(string)
				}
				resp := `{}`
				if args[0] == "steer" {
					data, _ := json.Marshal(posted)
					resp = `{"status":"working","messages":[{"uid":"follow-1","id":2,"author":"me","body":` + string(data) + `,"follow_up":true}],"runs":[{"id":"run-1","state":"running","input_uids":["follow-1"]}]}`
				}
				return json.Unmarshal([]byte(resp), into)
			})
			return posted, calls, err
		}
		fromFile, fileCalls, fileErr := post([]string{"--body-file", path}, "")
		fromStdin, stdinCalls, stdinErr := post([]string{"--body", "-"}, content)
		if (fileErr == nil) != (stdinErr == nil) || fromFile != fromStdin || fileCalls != stdinCalls {
			t.Fatalf("%s with %d bytes: file posted %d bytes (%d calls, %v), stdin posted %d bytes (%d calls, %v)",
				args[0], len(content), len(fromFile), fileCalls, fileErr, len(fromStdin), stdinCalls, stdinErr)
		}
		if fileErr != nil && (ExitCode(fileErr) != 2 || fileCalls != 0) {
			t.Fatalf("%s with %d bytes: refused with exit %d after %d calls: %v", args[0], len(content), ExitCode(fileErr), fileCalls, fileErr)
		}
	})
}
