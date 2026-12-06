package account

import (
	"math/rand"
	"net/url"
	"testing"

	"fennec/internal/proptest"
)

// An OAuth failure Supabase sends back, its error in the query and repeated in
// a fragment, reaches the sign-in callback instead of being dropped.
func TestPropertyAuthErrorCallbackWithFragmentIsRouted(t *testing.T) {
	proptest.Run(t, 1000, func(t *testing.T, r *rand.Rand) {
		e := proptest.Pick(r, "access_denied", "server_error", "invalid_request", proptest.Word(r, 12))
		query := url.Values{"error": {e}}
		if r.Intn(2) == 0 {
			query.Set("error_code", proptest.Pick(r, "unexpected_failure", "bad_oauth_state", proptest.Word(r, 10)))
		}
		if r.Intn(2) == 0 {
			query.Set("error_description", proptest.Printable(r, 40))
		}
		fragment := url.Values{"error": {e}, "sb": {""}}
		if desc, ok := query["error_description"]; ok && r.Intn(2) == 0 {
			fragment["error_description"] = desc
		}
		link := "fennec://auth/callback?" + query.Encode() + "#" + fragment.Encode()
		if got := DeepLinkRoute(link); got != "auth/callback" {
			t.Fatalf("%s: route %q", link, got)
		}
	})
}
