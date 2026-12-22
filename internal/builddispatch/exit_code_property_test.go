package builddispatch

import (
	"bytes"
	"errors"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// `fennec-server run` keeps its own nonzero status, including the deferral code,
// even when it also reports an error, and only an error without a status
// becomes the generic failure 1.
func TestPropertyBuildExecKeepsItsOwnExitStatus(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		code := proptest.Pick(r, 0, 0, ExitDeferred, 1+r.Intn(254))
		var err error
		message := proptest.Word(r, 16)
		if r.Intn(2) == 0 {
			err = errors.New(message)
		}
		var stderr bytes.Buffer
		got := ExitCode(code, err, &stderr)
		want := code
		if code == 0 && err != nil {
			want = 1
		}
		if got != want {
			t.Fatalf("ExitCode(%d, %v) = %d, want %d", code, err, got, want)
		}
		if (err != nil) != strings.Contains(stderr.String(), "fennec: "+message) || (err == nil && stderr.Len() > 0) {
			t.Fatalf("ExitCode(%d, %v) printed %q", code, err, stderr.String())
		}
	})
}
