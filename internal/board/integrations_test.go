package board

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIntegrationsCRUDAndEnrichment(t *testing.T) {
	store := Store{Home: t.TempDir()}
	p, err := store.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	w := Watcher{
		Name:  "discord-watch",
		Title: "Discord listener",
		What:  "Server channels and DMs",
		Icon:  `<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/></svg>`,
		Watch: WatchSource{Kind: WatchScript, Run: "echo ok"},
	}
	if err := w.Normalize(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ProposeWatcher(p.ID, ProposeCreate, w, "listen to discord", 0); err != nil {
		t.Fatal(err)
	}

	rawSVG := `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor"><rect x="3" y="5" width="18" height="14" rx="3"/><circle cx="9" cy="12" r="1.5"/><circle cx="15" cy="12" r="1.5"/></svg>`
	saved, err := store.UpsertIntegration(Integration{
		ID:          "discord",
		Title:       "Discord",
		Description: "Server channels and direct messages",
		Icon:        rawSVG,
		Status:      IntegrationConnected,
		StatusText:  "Browser session active",
		Routines:    []IntegrationRoutineRef{{Project: p.ID, Name: "discord-watch"}},
	})
	if err != nil {
		t.Fatalf("UpsertIntegration: %v", err)
	}
	if !strings.Contains(saved.Icon, `stroke-width="`+WatcherIconStroke+`"`) {
		t.Fatalf("expected sanitized icon with canonical stroke width, got %q", saved.Icon)
	}

	// Reject invalid SVG (filled shape).
	if _, err := store.UpsertIntegration(Integration{
		ID:    "bad",
		Title: "Bad",
		Icon:  `<svg viewBox="0 0 24 24"><circle cx="12" cy="12" r="9" fill="red"/></svg>`,
	}); err == nil {
		t.Fatal("expected filled SVG to be rejected")
	}

	// HTTP GET /v1/integrations enriches linked routines.
	req := httptest.NewRequest(http.MethodGet, "http://board.fennec/v1/integrations", nil)
	rec := httptest.NewRecorder()
	store.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/integrations = %d: %s", rec.Code, rec.Body.String())
	}
	var res IntegrationsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Integrations) != 1 {
		t.Fatalf("got %d integrations, want 1", len(res.Integrations))
	}
	got := res.Integrations[0]
	if got.ID != "discord" || got.Status != IntegrationConnected || len(got.RoutineViews) != 1 {
		t.Fatalf("unexpected integration view: %+v", got)
	}
	if got.RoutineViews[0].Title != "Discord listener" || got.RoutineViews[0].Summary != "Server channels and DMs" {
		t.Fatalf("unexpected routine view: %+v", got.RoutineViews[0])
	}

	// Remove integration.
	if err := store.RemoveIntegration("discord"); err != nil {
		t.Fatal(err)
	}
	after, err := store.IntegrationsView()
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Integrations) != 0 {
		t.Fatalf("expected empty list after remove, got %d", len(after.Integrations))
	}
}
