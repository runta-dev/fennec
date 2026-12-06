package setup

import (
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A Claude credential that changed on both computers never fails
// preparation: a signed-out copy loses, the same grant keeps the later
// expiry, otherwise only a usable copy wins, and when neither is usable the
// cloud keeps its own copy and the conflict is deferred.
func TestPropertyNativeCredentialConflictsNeverBlockPreparation(t *testing.T) {
	expiries := []int64{
		credentialTestNow.Add(-time.Hour).UnixMilli(),
		credentialTestNow.Add(4 * time.Hour).UnixMilli(),
		credentialTestNow.Add(6 * time.Hour).UnixMilli(),
	}
	type side struct {
		signedOut bool
		access    string
		refresh   string
		expires   int64
		accepted  bool
	}
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		sameGrant := r.Intn(3) == 0
		newSide := func(name string) side {
			s := side{signedOut: r.Intn(5) == 0, access: "a-" + name + proptest.Word(r, 4), refresh: "r-" + name, expires: proptest.Pick(r, expiries...), accepted: r.Intn(3) != 0}
			if sameGrant {
				s.refresh = "r-shared"
			}
			return s
		}
		encode := func(s side) string {
			if s.signedOut {
				return signedOutClaude
			}
			return claudeCredentialWith(s.access, s.refresh, s.expires)
		}
		cloud, mac := newSide("cloud"), newSide("mac")
		var accepted []string
		for _, s := range []side{cloud, mac} {
			if s.accepted {
				accepted = append(accepted, s.access)
			}
		}
		stubCredentialChecks(t, accepted...)
		cloudFile, macFile := encode(cloud), encode(mac)
		kept, result := syncConflict(t, t.TempDir(), "claude/.credentials.json", claudeCredential("first", 1000), cloudFile, macFile)

		usable := func(s side) bool { return !s.signedOut && s.expires > credentialTestNow.UnixMilli() && s.accepted }
		want := "cloud"
		switch {
		case cloudFile == macFile:
		case cloud.signedOut && !mac.signedOut:
			want = "mac"
		case mac.signedOut && !cloud.signedOut:
		case sameGrant:
			if mac.expires > cloud.expires {
				want = "mac"
			}
		case usable(cloud) && usable(mac):
			if mac.expires > cloud.expires {
				want = "mac"
			}
		case usable(mac):
			want = "mac"
		case !usable(cloud):
			want = "deferred"
		}
		wantFile := map[string]string{"cloud": cloudFile, "mac": macFile, "deferred": cloudFile}[want]
		if string(kept) != wantFile {
			t.Fatalf("cloud %+v mac %+v: kept %s, want the %s copy", cloud, mac, kept, want)
		}
		if deferred := len(result.NativeDeferred) > 0; deferred != (want == "deferred") {
			t.Fatalf("cloud %+v mac %+v: deferred %v, want %s", cloud, mac, result.NativeDeferred, want)
		}
	})
}
