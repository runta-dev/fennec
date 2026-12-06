package plan

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"testing/quick"

	"fennec/cua/internal/actions/fakedesk"
	"fennec/cua/internal/policy"
	"fennec/cua/internal/protocol"
)

// A password set into a field or a popup never appears anywhere in the plan's
// result, whatever the control holds afterwards; a secure field is confirmed
// exactly when the length matches.
func TestPropertySecretSetNeverShowsThePassword(t *testing.T) {
	check := func(seed int64) bool {
		r := rand.New(rand.NewSource(seed))
		password := func() string {
			const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!#%&*+-=?@^_~"
			b := make([]byte, 6+r.Intn(12))
			for i := range b {
				b[i] = chars[r.Intn(len(chars))]
			}
			return string(b)
		}
		secret := password()
		protected := r.Intn(2) == 0
		shown := ""
		switch outcome := r.Intn(4); outcome {
		case 0:
			shown = strings.Repeat("*", len(secret))
		case 1:
			shown = strings.Repeat("*", len(secret)+1+r.Intn(3))
		case 2:
			shown = secret + " " + password()
		case 3:
			shown = secret[:r.Intn(len(secret))]
		}
		popup := r.Intn(3) == 0
		role := "textbox"
		if popup {
			role = "combobox"
		}
		rg := newRig(t, policy.Config{}).notes()
		rg.d.Add("cg:1", "pw", role, "Password", fakedesk.Box(10, 70, 200, 20), "cg:1")
		if popup {
			current := password()
			rg.d.Node("pw").Value = &current
			rg.d.onPerform = func(id, _ string) {
				if id == "pw" {
					rg.d.Add("cg:1", "list", "list", "", nil, "pw")
					rg.d.Add("cg:1", "o1", "option", current, fakedesk.Box(10, 90, 100, 20), "list")
				}
			}
		}
		if protected {
			rg.d.Node("pw").States = append(rg.d.Node("pw").States, "protected")
		}
		rg.d.onSet = func(string, string) string { return shown }
		value, _ := json.Marshal(secret)
		steps := []protocol.Step{{Set: sel(role + ` "Password"`), Value: raw(string(value)), Secret: true}}
		if r.Intn(2) == 0 {
			steps = append(steps, protocol.Step{Press: sel(`button "Sign in"`)})
		}
		res := rg.run(steps...)
		data, _ := json.Marshal(res)
		scenario := fmt.Sprintf("%s, protected %v, field shows %q", role, protected, shown)
		if strings.Contains(string(data), secret) {
			t.Logf("%s: the password shows: %s", scenario, data)
			return false
		}
		confirmed := len(res.Steps) > 0 && res.Steps[0].OK
		if !popup && confirmed != (len([]rune(shown)) == len(secret)) {
			t.Logf("%s: first step %s", scenario, jsonOf(res.Steps))
			return false
		}
		return true
	}
	if err := quick.Check(check, &quick.Config{MaxCount: 80, Rand: rand.New(rand.NewSource(1))}); err != nil {
		t.Fatal(err)
	}
}
