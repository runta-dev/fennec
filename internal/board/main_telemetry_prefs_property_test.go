package board

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fennec/internal/proptest"
	"fennec/internal/telemetry"
)

// Whatever the first channel message says, the telemetry preferences sent
// with it are in force on the cloud once the message is accepted.
func TestPropertyFirstChannelSendAppliesTelemetryPreferences(t *testing.T) {
	t.Setenv("FENNEC_TELEMETRY", "")
	t.Setenv("DO_NOT_TRACK", "")
	uuid := func(r *rand.Rand) string {
		return fmt.Sprintf("%08x-%04x-4%03x-8%03x-%012x", r.Uint32(), r.Intn(1<<16), r.Intn(1<<12), r.Intn(1<<12), r.Int63n(1<<48))
	}
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store := testStore(t)
		project, err := store.CreateProject(Project{Name: "Prefs"})
		if err != nil {
			t.Fatal(err)
		}
		text := strings.TrimSpace(proptest.Printable(r, 80))
		if text == "" {
			text = "hello"
		}
		enabled := r.Intn(2) == 0
		payload, _ := json.Marshal(map[string]any{
			"author": "tester", "body": text,
			"telemetry_preferences": telemetry.CloudPreferences{Enabled: enabled, UserID: uuid(r), SourceID: uuid(r)},
		})
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/v1/projects/"+project.ID+"/main/messages", strings.NewReader(string(payload)))
		request.Host = "board.fennec"
		store.Handler().ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("send: HTTP %d %s", response.Code, response.Body.String())
		}
		status := telemetry.CloudStatus(store.Home)
		if status["preferences_received"] != true || status["enabled"] != enabled {
			t.Fatalf("sent enabled=%v, cloud status %#v", enabled, status)
		}
	})
}
