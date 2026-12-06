package runta

import (
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// A Runta refusal means out of credits exactly when it is HTTP 402 or carries
// a billing code, however deeply it is wrapped; other errors only when they
// name billing_restricted.
func TestPropertyBillingRestrictedRecognizesRefusedCreates(t *testing.T) {
	billing := []string{"balance_exhausted", "billing_restricted", "insufficient_balance", "payment_required"}
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		var err error
		want := false
		if r.Intn(3) > 0 {
			api := &APIError{
				Status: proptest.Pick(r, http.StatusPaymentRequired, http.StatusForbidden, http.StatusConflict, http.StatusServiceUnavailable, http.StatusBadRequest),
				Code:   proptest.Pick(r, "", "permission_denied", "already_exists", proptest.Pick(r, billing...)),
			}
			want = api.Status == http.StatusPaymentRequired || slices.Contains(billing, api.Code)
			err = api
		} else {
			text := proptest.Pick(r, "runtime failed", "connection reset", "billing_restricted: balance_exhausted", "runtime stopped: billing_restricted")
			want = text == "billing_restricted: balance_exhausted" || text == "runtime stopped: billing_restricted"
			err = errors.New(text)
		}
		for i := r.Intn(3); i > 0; i-- {
			err = fmt.Errorf("%s: %w", proptest.Pick(r, "create", "start", "prepare"), err)
		}
		if got := BillingRestricted(err); got != want {
			t.Fatalf("BillingRestricted(%#v) = %v, want %v", err, got, want)
		}
	})
}
