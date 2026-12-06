package runtime

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A cloud launch is valid without a paired Mac (no device and no Mac
// directory), and a device, when given, must still be a device ID.
func TestPropertyLocalLaunchAcceptsCloudSessionsWithoutAMac(t *testing.T) {
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		request := LocalLaunch{
			ID:    fmt.Sprintf("%016x%016x", r.Uint64(), r.Uint64()),
			Agent: proptest.Pick(r, "claude", "codex", "pi", "opencode", "kimi", "cursor", "grok", "agy"),
		}
		if r.Intn(2) == 0 {
			request.LocalDirectory = "/Users/" + proptest.Word(r, 8) + "/" + proptest.Word(r, 8)
		}
		valid := true
		switch r.Intn(3) {
		case 0:
			request.Device = ""
		case 1:
			request.Device = strings.Repeat(fmt.Sprintf("%08x", r.Uint32()), 1+r.Intn(8))
		default:
			request.Device = proptest.Pick(r, "ABCDEF12", "1234567", "zzzzzzzz", "../aabbccdd", "aabbccdd\n", strings.Repeat("a", 65))
			valid = false
		}
		if err := request.Validate(); (err == nil) != valid {
			t.Fatalf("device %q directory %q: Validate() = %v", request.Device, request.LocalDirectory, err)
		}
	})
}
