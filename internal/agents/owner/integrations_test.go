package owner

import (
	"encoding/json"
	"strings"
	"testing"

	"fennec/internal/board"
)

func TestIntegrationToolLifecycle(t *testing.T) {
	store := board.Store{Home: t.TempDir()}
	p, err := store.CreateProject(board.Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	tools := Tools{Store: store, Author: "alice", Project: p.ID}

	// Empty list.
	out, err := tools.Call("integration", json.RawMessage(`{"action":"list"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "No integrations") {
		t.Fatalf("unexpected empty list output: %q", out)
	}

	// Upsert creates with sanitized icon and routine ref defaulting to project.
	out, err = tools.Call("integration", json.RawMessage(`{
		"action": "upsert",
		"id": "discord",
		"title": "Discord",
		"description": "Server channels and DMs",
		"icon": "<svg viewBox=\"0 0 24 24\"><rect x=\"3\" y=\"5\" width=\"18\" height=\"14\" rx=\"3\"/></svg>",
		"status": "connected",
		"routines": ["discord-watch"]
	}`))
	if err != nil {
		t.Fatalf("upsert create: %v", err)
	}
	if !strings.Contains(out, "Discord") {
		t.Fatalf("unexpected upsert output: %q", out)
	}

	// Partial update changes only status and preserves icon + routines.
	if _, err := tools.Call("integration", json.RawMessage(`{
		"action": "upsert",
		"id": "discord",
		"status": "reauth",
		"status_text": "Session expired"
	}`)); err != nil {
		t.Fatalf("upsert update: %v", err)
	}

	view, err := store.IntegrationView("discord")
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != board.IntegrationReauth || view.StatusText != "Session expired" {
		t.Fatalf("unexpected status: %+v", view)
	}
	if view.Icon == "" || len(view.Routines) != 1 || view.Routines[0].Project != p.ID || view.Routines[0].Name != "discord-watch" {
		t.Fatalf("partial update did not preserve fields: %+v", view)
	}

	// List shows updated status.
	out, err = tools.Call("integration", json.RawMessage(`{"action":"list"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "reauth") || !strings.Contains(out, "discord-watch") {
		t.Fatalf("unexpected list output: %q", out)
	}

	// Remove deletes it.
	if _, err := tools.Call("integration", json.RawMessage(`{"action":"remove","id":"discord"}`)); err != nil {
		t.Fatal(err)
	}
	f, err := store.Integrations()
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Integrations) != 0 {
		t.Fatalf("expected 0 integrations, got %d", len(f.Integrations))
	}
}
