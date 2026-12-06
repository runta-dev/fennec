package cli

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// While the cloud is away, a startup read is answered with the app-server's
// last answer to an equivalent request in the current mode, and requests
// with side effects or a credential refresh are never answered locally.
func TestPropertyChatGPTStartupReadsAnsweredFromLastAnswer(t *testing.T) {
	reads := []string{"configRequirements/read", "permissionProfile/list", "config/read", "account/read", "model/list", "skills/list"}
	methods := append(slices.Clone(reads), "thread/start", "turn/start", "account/login/start")
	proptest.Run(t, 100, func(t *testing.T, r *rand.Rand) {
		space := func() string { return strings.Repeat(" ", r.Intn(3)) + proptest.Pick(r, "", "\n", "\t") }
		bridge := &chatgptBridge{}
		mode := ""
		last := map[string]string{}
		for step := range 1 + r.Intn(30) {
			method := proptest.Pick(r, methods...)
			value := r.Intn(3)
			refresh := method == "account/read" && r.Intn(3) == 0
			params := proptest.Pick(r, "", space()+"{"+space()+`"cwd"`+space()+":"+space()+fmt.Sprintf(`"/w/%d"`, value)+space()+"}"+space())
			if refresh {
				params = "{" + space() + `"refreshToken"` + space() + ":" + space() + "true" + space() + "}"
			}
			key, ok := chatgptReadKey(method, json.RawMessage(params))
			if readable := slices.Contains(reads, method) && !refresh; ok != readable {
				t.Fatalf("%s %s: answerable locally %v, want %v", method, params, ok, readable)
			}
			identity := method
			if strings.Contains(params, "cwd") {
				identity += fmt.Sprint(value)
			}
			switch r.Intn(4) {
			case 0:
				next := proptest.Pick(r, "", "gateway", "native")
				bridge.noteReadMode(next)
				if next != "" && next != mode {
					mode, last = next, map[string]string{}
				}
			case 1, 2:
				if !ok {
					continue
				}
				answer := fmt.Sprintf(`{"answer":%d}`, r.Intn(1000))
				answerMode := proptest.Pick(r, "", mode, "gateway", "native")
				bridge.rememberRead(answerMode, key, json.RawMessage(answer))
				if answerMode != "" && answerMode != mode {
					mode, last = answerMode, map[string]string{}
				}
				last[identity] = answer
			default:
				if !ok {
					continue
				}
				if got := string(bridge.cachedRead(key)); got != last[identity] {
					t.Fatalf("step %d mode %q: %s %s answered %q, want %q", step, mode, method, params, got, last[identity])
				}
			}
		}
	})
}
