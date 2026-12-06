package runtime

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fennec/internal/proptest"
	"fennec/internal/sessionid"
)

// Every string "cwd" field is mapped whether it is a plain path or a file:// URI, keeping its form, and nothing else in the message changes.
func TestPropertyChatGPTCwdRewriteMapsPathsAndFileURIsAlike(t *testing.T) {
	mapping := func(path string) (string, bool) {
		rest, ok := strings.CutPrefix(path, "/Users/dev/")
		if !ok {
			return "", false
		}
		return "/home/cloud/.fen/" + rest, true
	}
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		cwdValue := func() (string, string) {
			path := proptest.Pick(r, "/Users/dev/", "/opt/", "relative/") + proptest.Word(r, 8)
			mapped, ok := mapping(path)
			if !ok {
				mapped = path
			}
			if r.Intn(2) == 0 {
				return "file://" + path, "file://" + mapped
			}
			return path, mapped
		}
		var generate func(depth int) (any, any)
		generate = func(depth int) (any, any) {
			switch kind := r.Intn(4); {
			case depth > 2 || kind == 0:
				if r.Intn(3) == 0 {
					value := r.Intn(2) == 0
					return value, value
				}
				text := proptest.Pick(r, "cwd is /Users/dev/x", "file:///Users/dev/y", proptest.Word(r, 6))
				return text, text
			case kind == 1:
				var input, want []any
				for count := r.Intn(3); count > 0; count-- {
					in, out := generate(depth + 1)
					input, want = append(input, in), append(want, out)
				}
				return input, want
			default:
				input, want := map[string]any{}, map[string]any{}
				for count := 1 + r.Intn(3); count > 0; count-- {
					key := proptest.Pick(r, "cwd", "path", "params", "items", "thread", "uri")
					if key == "cwd" && r.Intn(4) != 0 {
						input[key], want[key] = cwdValue()
						continue
					}
					in, out := generate(depth + 1)
					if text, ok := in.(string); ok && key == "cwd" {
						uri, isURI := strings.CutPrefix(text, "file://")
						if mapped, ok := mapping(uri); ok && isURI {
							out = "file://" + mapped
						} else if ok {
							out = mapped
						}
					}
					input[key], want[key] = in, out
				}
				return input, want
			}
		}
		input, want := generate(0)
		message, err := json.Marshal(map[string]any{"id": "1", "params": input})
		if err != nil {
			t.Fatal(err)
		}
		output := rewriteCwd(message, mapping)
		var got any
		if err := json.Unmarshal(output, &got); err != nil {
			t.Fatalf("rewritten message is not JSON: %q", output)
		}
		normalized, _ := json.Marshal(map[string]any{"id": "1", "params": want})
		var expected any
		json.Unmarshal(normalized, &expected)
		if !reflect.DeepEqual(got, expected) {
			t.Fatalf("message %s\nrewritten %s\nwant %s", message, output, normalized)
		}
	})
}

// Each Mac directory gets one word-pair ~/.fen workspace with Fennec instructions naming it, shared by every connection, and any connection shows the Mac directory again.
func TestPropertyChatGPTThreadsRunInNamedFennecWorkspaces(t *testing.T) {
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		open := func() *chatgptPathFilter {
			return NewChatGPTPathFilter(nil, home, "").(*chatgptPathFilter)
		}
		connections := []*chatgptPathFilter{open(), open()}
		macs := []string{"/Users/dev/" + proptest.Word(r, 6), "/Users/dev/" + proptest.Word(r, 6) + "/app", "/Volumes/work/" + proptest.Word(r, 6)}
		clouds := map[string]string{}
		cwdOf := func(message []byte) string {
			var decoded struct {
				Params struct {
					Cwd string `json:"cwd"`
				} `json:"params"`
				Result struct {
					Cwd string `json:"cwd"`
				} `json:"result"`
			}
			if err := json.Unmarshal(message, &decoded); err != nil {
				t.Fatalf("not JSON: %q", message)
			}
			return decoded.Params.Cwd + decoded.Result.Cwd
		}
		for step := 0; step < 8; step++ {
			if r.Intn(4) == 0 {
				connections[r.Intn(len(connections))] = open()
			}
			sender := connections[r.Intn(len(connections))]
			mac := proptest.Pick(r, macs...)
			request := fmt.Sprintf(`{"id":%d,"method":"thread/start","params":{"cwd":%q}}`, step, mac)
			cloud := cwdOf(sender.toCloud([]byte(request)))
			if previous, ok := clouds[mac]; ok && cloud != previous {
				t.Fatalf("step %d: %s moved from %s to %s", step, mac, previous, cloud)
			}
			for other, known := range clouds {
				if other != mac && known == cloud {
					t.Fatalf("step %d: %s and %s share %s", step, mac, other, cloud)
				}
			}
			clouds[mac] = cloud
			if filepath.Dir(cloud) != filepath.Join(home, ".fen") || !sessionid.Memorable(filepath.Base(cloud)) {
				t.Fatalf("step %d: %s runs in %q, not ~/.fen/<word>-<word>", step, mac, cloud)
			}
			instructions, err := os.ReadFile(filepath.Join(cloud, "AGENTS.md"))
			if err != nil || !strings.Contains(string(instructions), mac) {
				t.Fatalf("step %d: instructions for %s missing: %v", step, mac, err)
			}
			for _, kept := range []string{cloud + "/sub", "relative/" + proptest.Word(r, 4)} {
				if got := cwdOf(sender.toCloud([]byte(fmt.Sprintf(`{"id":1,"params":{"cwd":%q}}`, kept)))); got != kept {
					t.Fatalf("step %d: cwd %q rewritten to %q", step, kept, got)
				}
			}
			receiver := connections[r.Intn(len(connections))]
			if got := cwdOf(receiver.toMac([]byte(fmt.Sprintf(`{"id":%d,"result":{"cwd":%q}}`, step, cloud)))); got != mac {
				t.Fatalf("step %d: response cwd %s shown as %q, want %s", step, cloud, got, mac)
			}
		}
	})
}
