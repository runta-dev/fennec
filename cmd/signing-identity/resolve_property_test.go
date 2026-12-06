package main

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A name resolves to its certificate's upper-case fingerprint exactly when the
// listing names one distinct certificate with it, however often and in
// whatever case that certificate is listed.
func TestPropertyRepeatedListingsOfOneCertificateResolve(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		fingerprint := func() string {
			const hex = "0123456789ABCDEF"
			b := make([]byte, 40)
			for i := range b {
				b[i] = hex[r.Intn(len(hex))]
			}
			return string(b)
		}
		const name = "Fennec Local Development"
		certificates := []string{fingerprint(), fingerprint(), fingerprint()}
		var lines []string
		distinct := map[string]bool{}
		for i := range 1 + r.Intn(6) {
			cert := proptest.Pick(r, certificates[:1+r.Intn(len(certificates))]...)
			label := proptest.Pick(r, name, name, "Apple Development: "+proptest.Word(r, 8))
			if label == name {
				distinct[cert] = true
			}
			listed := cert
			if r.Intn(2) == 0 {
				listed = strings.ToLower(cert)
			}
			lines = append(lines, fmt.Sprintf("  %d) %s \"%s\"", i+1, listed, label))
		}
		input := strings.Join(lines, "\n") + "\n     " + fmt.Sprint(len(lines)) + " valid identities found\n"
		got, err := resolve(input, name)
		if len(distinct) == 1 {
			var want string
			for cert := range distinct {
				want = cert
			}
			if err != nil || got != want {
				t.Fatalf("listing:\n%s\ngot %q, %v; want %q", input, got, err, want)
			}
		} else if err == nil {
			t.Fatalf("listing with %d matching certificates resolved to %q:\n%s", len(distinct), got, input)
		}
	})
}
