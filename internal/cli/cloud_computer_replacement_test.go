package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/cloudstate"
	"fennec/internal/cloudtarget"
	"fennec/internal/runta"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFailedComputerReplacementResumesAndKeepsBindings(t *testing.T) {
	for _, purpose := range []string{runta.PurposeShared, runta.PurposeIsolated} {
		t.Run(purpose, func(t *testing.T) {
			home := t.TempDir()
			previous := runta.Runtime{ID: "failed", Owner: "owner", Name: "My computer", Status: "error", ErrorCode: "balance_exhausted", Revision: 7, Environment: map[string]string{"FENNEC_PURPOSE": purpose}}
			deleted, deletes, posts := false, 0, 0
			var keys []string
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				switch {
				case request.URL.Path == "/v2/me":
					fmt.Fprint(writer, `{"data":{"user_id":"owner"}}`)
				case request.URL.Path == "/v2/runtimes/failed" && request.Method == http.MethodDelete:
					if request.URL.Query().Get("expected_revision") != "7" {
						t.Error("deletion did not protect the observed revision")
					}
					deleted = true
					deletes++
					writer.WriteHeader(http.StatusNoContent)
				case request.URL.Path == "/v2/runtimes/failed":
					current := previous
					if deleted {
						current.Status = "deleted"
					}
					_ = json.NewEncoder(writer).Encode(map[string]any{"data": current})
				case request.URL.Path == "/v2/runtimes" && request.Method == http.MethodGet:
					if !deleted {
						_ = json.NewEncoder(writer).Encode(map[string]any{"data": []runta.Runtime{previous}})
					} else if posts == 0 {
						current := previous
						current.Status = "deleted"
						_ = json.NewEncoder(writer).Encode(map[string]any{"data": []runta.Runtime{current}})
					} else {
						fmt.Fprint(writer, `{"data":[]}`)
					}
				case request.URL.Path == "/v2/runtimes" && request.Method == http.MethodPost:
					if !deleted {
						t.Error("created before confirmed deletion")
					}
					posts++
					keys = append(keys, request.Header.Get("Idempotency-Key"))
					if posts == 1 {
						writer.WriteHeader(http.StatusServiceUnavailable)
						fmt.Fprint(writer, `{"error":{"code":"unavailable"}}`)
						return
					}
					next := runta.Runtime{ID: "replacement", Owner: "owner", Status: "pending", Environment: previous.Environment}
					_ = json.NewEncoder(writer).Encode(map[string]any{"data": next})
				default:
					t.Errorf("unexpected request %s %s", request.Method, request.URL)
					writer.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			computer := newRuntaComputer(home, "token", false)
			computer.client.Endpoint = server.URL
			store := cloudstate.NewScoped(home, runta.ActiveEnvironment(home).Key())
			computer.client.SharedAllowed = store.Check
			computer.client.CreationGeneration = store.Generation
			computer.client.RetireCreation = store.RecordRetiredCreation
			if purpose == runta.PurposeShared {
				found, err := computer.client.EnsureShared(context.Background())
				if err != nil || found.ID != previous.ID || posts != 0 {
					t.Fatalf("failed discovery created another computer: %+v %v", found, err)
				}
			}
			if err := runta.SaveSelectedRuntime(home, previous.Owner, previous.ID); err != nil {
				t.Fatal(err)
			}
			if err := writePublicJSON(computer.TakeoverPreferencesPath(), cloudtarget.TakeoverPreferences{RuntimeID: previous.ID, Agents: []string{"codex"}, Roots: []string{"/project"}}); err != nil {
				t.Fatal(err)
			}
			progress := func(stage, id, status string) {
				if stage != "replacing" || id != "" || status != "deleted" {
					t.Errorf("unexpected replacement progress %q %q %q", stage, id, status)
				}
			}
			if _, err := computer.replaceFailedComputer(context.Background(), computer.client, previous, progress); err == nil {
				t.Fatal("creation failure was hidden")
			}
			pending, err := computer.pendingReplacement(previous.Owner)
			if err != nil || pending.Runtime.ID != previous.ID || runta.LoadSelectedRuntime(home, previous.Owner) != "" {
				t.Fatalf("replacement was not resumable: %+v %v", pending, err)
			}
			next, err := computer.replaceFailedComputer(context.Background(), computer.client, pending.Runtime, progress)
			if err != nil || next.ID != "replacement" || deletes != 1 || len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] {
				t.Fatalf("replacement retry: %+v %v deletes=%d keys=%v", next, err, deletes, keys)
			}
			if replacementBoardScope(home, server.URL, previous.Owner, next.ID) != boardNamespace(server.URL, previous.Owner, previous.ID) {
				t.Fatal("replacement lost the project/session board")
			}
			preferences, ok := cloudtarget.ReadTakeoverPreferences(computer.TakeoverPreferencesPath(), next.ID)
			if !ok || len(preferences.Roots) != 1 || preferences.Roots[0] != "/project" || len(preferences.Agents) != 1 {
				t.Fatal("replacement lost project roots or agent selection")
			}
			pending, err = computer.pendingReplacement(previous.Owner)
			if err != nil || pending.Runtime.ID != "" {
				t.Fatalf("completed replacement is still pending: %+v %v", pending, err)
			}
			if purpose == runta.PurposeIsolated && runta.LoadSelectedRuntime(home, previous.Owner) != next.ID {
				t.Fatal("isolated replacement was not selected")
			}
		})
	}
}

func TestFailedComputerDeletionRefusalDoesNotCreate(t *testing.T) {
	for _, status := range []string{"error", "running", "provisioned_error"} {
		t.Run(status, func(t *testing.T) {
			previous := runta.Runtime{ID: "failed", Owner: "owner", Status: "error", Revision: 7, Environment: map[string]string{"FENNEC_PURPOSE": runta.PurposeShared}}
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				switch {
				case request.URL.Path == "/v2/me":
					fmt.Fprint(writer, `{"data":{"user_id":"owner"}}`)
				case request.Method == http.MethodGet && request.URL.Path == "/v2/runtimes/failed":
					current := previous
					current.Status = status
					if status == "provisioned_error" {
						current.Status = "error"
						current.Resources = &runta.RuntimeResources{}
						current.Resources.Current.ObservedDiskGiB = 50
					}
					_ = json.NewEncoder(writer).Encode(map[string]any{"data": current})
				case request.Method == http.MethodDelete && status == "error":
					writer.WriteHeader(http.StatusConflict)
					fmt.Fprint(writer, `{"error":{"code":"revision_conflict"}}`)
				default:
					t.Errorf("unexpected request %s %s", request.Method, request.URL)
					writer.WriteHeader(http.StatusInternalServerError)
				}
			}))
			defer server.Close()
			computer := newRuntaComputer(t.TempDir(), "token", false)
			computer.client.Endpoint = server.URL
			if _, err := computer.replaceFailedComputer(context.Background(), computer.client, previous, func(string, string, string) { t.Error("reported deletion after refusal") }); err == nil {
				t.Fatal("deletion refusal was hidden")
			}
		})
	}
}
