package cli

import (
	"fmt"
	"math/rand"
	"net/http"
	"testing"

	"fennec/internal/proptest"
)

// Every wakeups read the Desktop can send passes the daemon's board path
// check and is routed to the cloud with the project's channel.
func TestPropertyWakeupsPathsReachCloudChannel(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		path := fmt.Sprintf("/v1/projects/%s/wakeups?tz_offset=%d", proptest.Word(r, 20), r.Intn(1561)-720)
		if r.Intn(2) == 0 {
			path += fmt.Sprintf("&limit=%d", 1+r.Intn(150))
		}
		if r.Intn(2) == 0 {
			path += fmt.Sprintf("&before=%d", r.Int63())
		}
		if r.Intn(2) == 0 {
			path += fmt.Sprintf("&heatmap=%d", r.Intn(2))
		}
		if !boardPath.MatchString(path) {
			t.Fatalf("board path refuses %s", path)
		}
		if (boardClient{local: true}).forCall(http.MethodGet, path).local {
			t.Fatalf("%s is read from the local replica, not the cloud channel", path)
		}
	})
}
