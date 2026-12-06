package localssh

import (
	"context"
	"math/rand"
	"net"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A parked relay bridge is claimed only when the cloud end answers the claim
// with an acknowledgement; a closed, silent or confused bridge is never used.
func TestPropertyRelayBridgeClaimRequiresAcknowledgement(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		local, cloud := net.Pipe()
		defer local.Close()
		defer cloud.Close()
		behavior := proptest.Pick(r, "ack", "ack", "close", "silent", "other")
		other := byte(proptest.Pick(r, 'F', 'R', 'H', 'a', 0))
		seen := make(chan byte, 1)
		go func() {
			var claim [1]byte
			if _, err := cloud.Read(claim[:]); err != nil {
				seen <- 0
				return
			}
			seen <- claim[0]
			switch behavior {
			case "ack":
				cloud.Write([]byte{'A'})
			case "close":
				cloud.Close()
			case "other":
				cloud.Write([]byte{other})
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(10+r.Intn(20))*time.Millisecond)
		defer cancel()
		err := claimRelayBridge(ctx, local)
		if claim := <-seen; claim != 'H' {
			t.Fatalf("bridge received claim %q", claim)
		}
		if (err == nil) != (behavior == "ack") {
			t.Fatalf("%s bridge (reply %q): claim error %v", behavior, other, err)
		}
	})
}
