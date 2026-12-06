package account

import (
	"math/rand"
	"net/url"
	"testing"

	"fennec/internal/proptest"
)

// A sign-in return with one code is accepted whatever other parameters or
// fragment Supabase adds, and refused once any of them names a token.
func TestPropertyAuthCallbackIgnoresExtrasButRefusesTokens(t *testing.T) {
	proptest.Run(t, 1000, func(t *testing.T, r *rand.Rand) {
		query := url.Values{"code": {proptest.Word(r, 20)}}
		fragment := url.Values{}
		token := false
		for range r.Intn(4) {
			name := proptest.Pick(r, "sb", "provider", "state", "x"+proptest.Word(r, 5), "error_code", "error_description")
			if r.Intn(5) == 0 {
				name = proptest.Pick(r, "access_token", "refresh_token", "provider_token", "id_Token", "TOKEN")
				token = true
			}
			target := query
			if r.Intn(2) == 0 {
				target = fragment
			}
			if name == "error_code" || name == "error_description" {
				target = fragment
			}
			target.Set(name, proptest.Pick(r, "", "1", proptest.Word(r, 8)))
		}
		link := "fennec://auth/callback?" + query.Encode()
		if len(fragment) > 0 || r.Intn(3) == 0 {
			link += "#" + fragment.Encode()
		}
		want := "auth/callback"
		if token {
			want = ""
		}
		if got := DeepLinkRoute(link); got != want {
			t.Fatalf("%s: route %q, want %q", link, got, want)
		}
	})
}
