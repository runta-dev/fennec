package controlplane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"testing"

	"fennec/internal/account"
	"fennec/internal/byoc"
	"fennec/internal/cloudstate"
	"fennec/internal/commandstream"
	"fennec/internal/proptest"
	"fennec/internal/runta"
	"fennec/internal/setup"

	"golang.org/x/crypto/ssh/knownhosts"
)

// A failed preparation is retried automatically unless only the user can fix
// it: billing, rejected requests, host key problems, pairing, cancellation, or
// a Herdr Core that needs a newer Fennec.
func TestPropertyPreparationFailureRetriesUnlessUserMustAct(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		var err error
		transient := r.Intn(2) == 0
		if transient {
			switch r.Intn(6) {
			case 0:
				err = &runta.APIError{Status: proptest.Pick(r, 500, 502, 503, 520, 408, 425, 429), Code: proptest.Pick(r, "", "internal", "unavailable")}
			case 1:
				err = io.EOF
			case 2:
				err = &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
			case 3:
				err = context.DeadlineExceeded
			case 4:
				err = &setup.StepError{Step: proptest.Pick(r, "herdr", "terminal", "magpie"), Err: &commandstream.ExitError{Code: proptest.Pick(r, 1, 69, 75, 124)}}
			default:
				err = errors.New(proptest.Pick(r, "terminal service upload verification failed: EOF", "remote terminal channel disconnected", proptest.Word(r, 20)))
			}
		} else {
			switch r.Intn(9) {
			case 0:
				err = &runta.APIError{Status: proptest.Pick(r, 400, 401, 403, 404, 409, 422), Code: proptest.Word(r, 8)}
			case 1:
				err = &runta.APIError{Status: proptest.Pick(r, 402, 500, 503), Code: proptest.Pick(r, "balance_exhausted", "billing_restricted", "insufficient_balance", "payment_required")}
			case 2:
				err = &knownhosts.KeyError{}
			case 3:
				err = &knownhosts.RevokedError{}
			case 4:
				err = proptest.Pick(r, account.ErrRuntaAccountRequired, account.ErrSelfHostedPaired, byoc.ErrIdentityMismatch, byoc.ErrNotPaired)
			case 5:
				err = context.Canceled
			case 6:
				err = cloudstate.ErrDisabled
			case 7:
				err = &setup.StepError{Step: "herdr", Err: &commandstream.ExitError{Code: 78}}
			default:
				err = errors.New("runta: billing_restricted")
			}
		}
		for depth := r.Intn(3); depth > 0; depth-- {
			err = fmt.Errorf("%s: %w", proptest.Pick(r, "prepare", "connect", "terminal"), err)
		}
		if got := transientPreparationFailure(err); got != transient {
			t.Fatalf("transientPreparationFailure(%v) = %v, want %v", err, got, transient)
		}
	})
}
