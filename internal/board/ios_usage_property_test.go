package board

import (
	"encoding/json"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"testing"

	"fennec/internal/proptest"
)

// On a cloud board, iOS usage reads as used from the moment any phone has
// registered for (or already held) push notifications, whatever registrations
// and removals follow.
func TestPropertyIOSUsageStaysUsedOncePhoneConnected(t *testing.T) {
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		store := Store{Home: t.TempDir(), Role: "cloud"}
		readUsed := func() bool {
			t.Helper()
			response := httptest.NewRecorder()
			store.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://board.fennec"+IOSUsagePath, nil))
			var usage map[string]bool
			if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &usage) != nil {
				t.Fatalf("read usage: %d %s", response.Code, response.Body.String())
			}
			return usage["used"]
		}
		devices := []string{"phone", "ipad", "spare"}
		connected := false
		if r.Intn(3) == 0 {
			if err := store.writePushDevices([]PushDevice{{Device: "phone", Handle: testHandle}}); err != nil {
				t.Fatal(err)
			}
			connected = true
		}
		for step := 0; step < 1+r.Intn(8); step++ {
			device := proptest.Pick(r, devices...)
			if r.Intn(2) == 0 {
				if err := store.RegisterPushDevice(device, testHandle, ""); err != nil {
					t.Fatal(err)
				}
				connected = true
			} else if err := store.RemovePushDevice(device); err != nil {
				t.Fatal(err)
			}
			if used := readUsed(); used != connected {
				t.Fatalf("step %d: used=%t, a phone connected=%t", step, used, connected)
			}
		}
	})
}
