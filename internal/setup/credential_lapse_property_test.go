package setup

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// When the Mac sends the same credential again, a cloud sign-out mark goes
// exactly when neither side has a vendor refusal and the Mac has no mark.
func TestPropertyCloudSignOutMarkYieldsToMacCredential(t *testing.T) {
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		auth := map[string]any{"claudeAiOauth": map[string]any{"refreshToken": "r" + proptest.Word(r, 6), "expiresAt": 1}}
		mac := map[string]any{"agent": "claude", "id": "team", "user": "a", "auth": auth, "on": true}
		if _, err := migrateFixture(home, "logins.json", loginsJSON(mac)); err != nil {
			t.Fatal(err)
		}
		cloudRefused := r.Intn(2) == 0
		cloud := readLogins(t, home)
		cloud[0]["lapsed"] = "no longer signed in"
		if cloudRefused {
			cloud[0]["refused"] = "v1"
		}
		writeLogins(t, home, cloud)
		macLapsed, macRefused := r.Intn(3) == 0, r.Intn(3) == 0
		if macLapsed {
			mac["lapsed"] = "no longer signed in"
		}
		if macRefused {
			mac["refused"] = "v1"
		}
		if _, err := migrateFixture(home, "logins.json", loginsJSON(mac)); err != nil {
			t.Fatal(err)
		}
		cleared := readLogins(t, home)[0]["lapsed"] == nil
		if want := !cloudRefused && !macLapsed && !macRefused; cleared != want {
			t.Fatalf("cloud refused %v, Mac lapsed %v, Mac refused %v: mark cleared %v, want %v", cloudRefused, macLapsed, macRefused, cleared, want)
		}
	})
}
