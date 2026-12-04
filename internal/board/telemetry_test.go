package board

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fennec/internal/telemetry"
)

func TestMainChannelTelemetryPreferencesArriveWithMessage(t *testing.T) {
	store := testStore(t)
	t.Setenv("FENNEC_TELEMETRY", "")
	t.Setenv("DO_NOT_TRACK", "")
	if _, err := store.CreateProject(Project{Name: "p1"}); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/v1/projects/p1/main/messages", strings.NewReader(`{"author":"tester","body":"hello","telemetry_preferences":{"enabled":true,"user_id":"11111111-2222-4333-8444-555555555555","source_id":"22222222-2222-4222-8222-222222222222"}}`))
	request.Host = "board.fennec"
	store.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("send status = %d", response.Code)
	}
	status := telemetry.CloudStatus(store.Home)
	if status["preferences_received"] != true || status["enabled"] != true {
		t.Fatalf("accepted message without initial preferences: %#v", status)
	}
	channel, err := store.Main("p1")
	if err != nil || len(channel.MainPending()) != 1 || channel.MainPending()[0].Trace.MessageID == "" {
		t.Fatalf("message correlation missing: %v", err)
	}
}
