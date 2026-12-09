package cli

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestPreparedCatalogRefreshesSnapshotTakenBeforeSignIn(t *testing.T) {
	event := map[string]string{"type": "model_catalog", "models": "[]", "runtime_id": "guest"}
	models := refreshPreparedCatalog(event, func() (json.RawMessage, error) { return json.RawMessage(`["codex/gpt-6-astra"]`), nil })
	if len(models) != 1 || event["models"] != `["codex/gpt-6-astra"]` || event["runtime_id"] != "guest" {
		t.Fatalf("late sign-in lost: %v", event)
	}
	refreshPreparedCatalog(event, func() (json.RawMessage, error) { t.Fatal("nonempty snapshot should not reread"); return nil, nil })
}

func TestPreparedCatalogRefreshPreservesFailureEvidence(t *testing.T) {
	event := map[string]string{"error": "unavailable"}
	refreshPreparedCatalog(event, func() (json.RawMessage, error) { return nil, errors.New("offline") })
	if event["error"] != "unavailable" {
		t.Fatal(event)
	}
	refreshPreparedCatalog(event, func() (json.RawMessage, error) { return json.RawMessage(`["codex/gpt-6-astra"]`), nil })
	if event["error"] != "" || event["models"] == "" {
		t.Fatal(event)
	}
}
