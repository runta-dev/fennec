package cli

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/control"
	"fennec/internal/proptest"
)

// A failed provider operation reaches the Providers tab with Magpie's own
// reason, whitespace collapsed, and a timeout or cancellation as unavailable,
// never as the daemon's generic fallback.
func TestPropertyProviderFaultKeepsMagpieReason(t *testing.T) {
	sent := func(err error) string {
		var fault *control.Fault
		if errors.As(err, &fault) {
			return fault.Message
		}
		return "control operation failed"
	}
	proptest.Run(t, 400, func(t *testing.T, r *rand.Rand) {
		words := make([]string, 1+r.Intn(6))
		for i := range words {
			words[i] = proptest.Pick(r, proptest.Word(r, 8), proptest.Text(r, 6))
			words[i] = strings.Join(strings.Fields(words[i]), "")
			if words[i] == "" {
				words[i] = "key"
			}
		}
		var raw strings.Builder
		for _, word := range words {
			raw.WriteString(proptest.Pick(r, " ", "\n ", "\t", "  "))
			raw.WriteString(word)
		}
		raw.WriteString(proptest.Pick(r, "", "\n", " "))
		var err error
		want := strings.Join(words, " ")
		switch r.Intn(5) {
		case 0:
			err = fmt.Errorf("magpie providers: %w", proptest.Pick(r, context.DeadlineExceeded, context.Canceled))
			want = "Providers are unavailable"
		case 1:
			err = errors.New(proptest.Pick(r, "", " ", "\n\t"))
			want = "Providers are unavailable"
		default:
			err = errors.New(raw.String())
		}
		got := providerFault(err)
		if sent(got) != want || !errors.Is(got, err) {
			t.Fatalf("error %q reached the tab as %q, want %q", err, sent(got), want)
		}
		var fault *control.Fault
		if !errors.As(got, &fault) || fault.Code != "provider_failed" {
			t.Fatalf("error %q gave %#v", err, got)
		}
	})
}
