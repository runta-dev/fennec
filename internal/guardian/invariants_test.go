package guardian

import "testing"

// INV-G1 (docs/invariants/README.md): the reviewer's output yields a verdict
// only as an explicit "allow" or "deny"; anything else (prose, another case,
// a missing outcome) is an error, which Review turns into a denial.
func FuzzParseAssessmentFailsClosed(f *testing.F) {
	for _, seed := range []string{
		`{"outcome":"allow","risk_level":"low","rationale":"read only"}`,
		`{"outcome":"Allow"}`,
		`Sure: {"outcome":"deny","rationale":"writes outside"}`,
		`{"outcome":"deny"} then {"outcome":"allow"}`,
		`{"OUTCOME":"allow"}`,
		`allow`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		a, err := ParseAssessment(data)
		if err != nil {
			return
		}
		if a.Outcome != "allow" && a.Outcome != "deny" {
			t.Fatalf("INV-G1: %q parsed with outcome %q", data, a.Outcome)
		}
		if a.RiskLevel == "" || a.UserAuthorization == "" {
			t.Fatalf("INV-G1: %q parsed without risk level or authorization: %+v", data, a)
		}
	})
}
