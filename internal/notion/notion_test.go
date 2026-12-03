package notion

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/monitorutil"
)

func TestNormalizeID(t *testing.T) {
	cases := map[string]string{
		"3fb51b1c255a8060b4bfeb303f066ede":                                    "3fb51b1c-255a-8060-b4bf-eb303f066ede",
		"3fb51b1c-255a-8060-b4bf-eb303f066ede":                                "3fb51b1c-255a-8060-b4bf-eb303f066ede",
		"https://www.notion.so/Feedback-3fb51b1c255a8060b4bfeb303f066ede?v=1": "3fb51b1c-255a-8060-b4bf-eb303f066ede",
		"https://app.notion.com/p/3fb51b1c255a8060b4bfeb303f066ede#c1":        "3fb51b1c-255a-8060-b4bf-eb303f066ede",
	}
	for in, want := range cases {
		if got := NormalizeID(in); got != want {
			t.Errorf("NormalizeID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRESTClientAndPollLifecycle(t *testing.T) {
	var stage atomic.Int32
	var createdCommentText string
	var createdDiscussionID string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ntn_test_token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Notion-Version") != DefaultNotionVersion {
			t.Errorf("unexpected Notion-Version: %q", r.Header.Get("Notion-Version"))
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/users/me":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   "bot-user-1",
				"name": "Fennec Bot",
				"bot":  map[string]string{"workspace_name": "Runta"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/search":
			var req struct {
				Filter struct {
					Value string `json:"value"`
				} `json:"filter"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Filter.Value == "database" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"results": []map[string]any{{
						"id":    "11111111-1111-1111-1111-111111111111",
						"url":   "https://www.notion.so/11111111111111111111111111111111",
						"title": []map[string]string{{"plain_text": "User Feedback"}},
					}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{{
					"id":  "22222222-2222-2222-2222-222222222222",
					"url": "https://www.notion.so/22222222222222222222222222222222",
					"properties": map[string]any{
						"Name": map[string]any{
							"type":  "title",
							"title": []map[string]string{{"plain_text": "Launch Spec"}},
						},
					},
				}},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/databases/") && strings.HasSuffix(r.URL.Path, "/query"):
			results := []map[string]any{{
				"id":  "33333333-3333-3333-3333-333333333333",
				"url": "https://www.notion.so/33333333333333333333333333333333",
				"properties": map[string]any{
					"Name":   map[string]any{"type": "title", "title": []map[string]string{{"plain_text": "Old entry"}}},
					"Status": map[string]any{"type": "status", "status": map[string]string{"name": "Open"}},
				},
			}}
			if stage.Load() >= 1 {
				results = append(results, map[string]any{
					"id":  "44444444-4444-4444-4444-444444444444",
					"url": "https://www.notion.so/44444444444444444444444444444444",
					"properties": map[string]any{
						"Name":     map[string]any{"type": "title", "title": []map[string]string{{"plain_text": "Crash on iOS login"}}},
						"Priority": map[string]any{"type": "select", "select": map[string]string{"name": "High"}},
					},
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
		case r.Method == http.MethodGet && r.URL.Path == "/comments":
			blockID := r.URL.Query().Get("block_id")
			var results []map[string]any
			if blockID == "22222222-2222-2222-2222-222222222222" {
				results = append(results, map[string]any{
					"id":            "cmt-old",
					"discussion_id": "disc-1",
					"created_by":    map[string]string{"id": "user-alice", "name": "Alice"},
					"rich_text":     []map[string]string{{"plain_text": "Old comment"}},
				})
				if stage.Load() >= 1 {
					results = append(results,
						map[string]any{
							"id":            "cmt-new",
							"discussion_id": "disc-2",
							"created_by":    map[string]string{"id": "user-bob", "name": "Bob"},
							"rich_text":     []map[string]string{{"plain_text": "Please add dark mode!"}},
						},
						map[string]any{
							"id":            "cmt-self",
							"discussion_id": "disc-2",
							"created_by":    map[string]string{"id": "bot-user-1", "name": "Fennec Bot"},
							"rich_text":     []map[string]string{{"plain_text": "Own reply should be ignored"}},
						},
					)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
		case r.Method == http.MethodPost && r.URL.Path == "/comments":
			var req struct {
				DiscussionID string `json:"discussion_id"`
				RichText     []struct {
					Text struct {
						Content string `json:"content"`
					} `json:"text"`
				} `json:"rich_text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			createdDiscussionID = req.DiscussionID
			if len(req.RichText) > 0 {
				createdCommentText = req.RichText[0].Text.Content
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":            "cmt-posted-1",
				"discussion_id": req.DiscussionID,
				"parent":        map[string]string{"page_id": "22222222-2222-2222-2222-222222222222"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	home := t.TempDir()
	store := board.Store{Home: home}
	proj, err := store.CreateProject(board.Project{Name: "Fennec"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	w := board.Watcher{
		Name:         "notion-monitor",
		Title:        "Notion",
		Service:      "notion",
		ServiceTitle: "Notion",
		What:         "Notion comments and feedback database",
		Watch:        board.WatchSource{Kind: board.WatchScript, Run: "echo ok"},
		Wake:         board.WakeRule{On: board.WakeFire, Note: "Handle Notion feedback"},
		Why:          "Collect Notion feedback",
		Connection:   "reauth",
	}
	if err := w.Normalize(); err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if _, err := store.ProposeWatcher(proj.ID, board.ProposeCreate, w, "Collect Notion feedback", 0); err != nil {
		t.Fatalf("ProposeWatcher: %v", err)
	}

	cfgPath := DefaultConfigPath(home)
	statePath := DefaultStatePath(home)
	if err := SaveConfig(cfgPath, Config{
		AuthMode: AuthModeAPIToken,
		APIToken: "ntn_test_token",
		APIBase:  srv.URL,
	}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	// First poll initializes baseline: 0 events emitted, connection becomes connected.
	var out1 bytes.Buffer
	if err := Poll(context.Background(), PollOptions{
		Home:       home,
		ConfigPath: cfgPath,
		StatePath:  statePath,
		Project:    proj.ID,
		Watcher:    "notion-monitor",
	}, &out1); err != nil {
		t.Fatalf("Poll 1: %v", err)
	}
	if out1.Len() != 0 {
		t.Fatalf("expected 0 events on baseline poll, got: %s", out1.String())
	}
	wf, _ := store.Watchers(proj.ID)
	if wf.Watchers[0].Connection != "connected" || !strings.Contains(wf.Watchers[0].ConnectionNote, "Runta") {
		t.Fatalf("unexpected connection state: %+v", wf.Watchers[0])
	}

	// Second poll sees 1 new database entry and 1 new external comment (own comment ignored).
	stage.Store(1)
	var out2 bytes.Buffer
	if err := Poll(context.Background(), PollOptions{
		Home:       home,
		ConfigPath: cfgPath,
		StatePath:  statePath,
		Project:    proj.ID,
		Watcher:    "notion-monitor",
	}, &out2); err != nil {
		t.Fatalf("Poll 2: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out2.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 events, got %d:\n%s", len(lines), out2.String())
	}
	var ev1, ev2 monitorutil.Event
	if err := json.Unmarshal([]byte(lines[0]), &ev1); err != nil {
		t.Fatalf("decode ev1: %v", err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &ev2); err != nil {
		t.Fatalf("decode ev2: %v", err)
	}
	if !strings.Contains(ev1.Fire, "Crash on iOS login") || !strings.Contains(ev1.Detail, "Priority: High") {
		t.Fatalf("unexpected db entry event: %+v", ev1)
	}
	if !strings.Contains(ev2.Fire, "Please add dark mode!") || !strings.Contains(ev2.Detail, "disc-2") {
		t.Fatalf("unexpected comment event: %+v", ev2)
	}

	// Reply posts comment and records it as own comment.
	res, err := ReplyWithConfig(context.Background(), home, "22222222-2222-2222-2222-222222222222", "disc-2", "Thanks, tracking now!")
	if err != nil {
		t.Fatalf("ReplyWithConfig: %v", err)
	}
	if res.CommentID != "cmt-posted-1" || createdDiscussionID != "disc-2" || createdCommentText != "Thanks, tracking now!" {
		t.Fatalf("unexpected reply result: %+v (%q, %q)", res, createdDiscussionID, createdCommentText)
	}
}

func TestPollAuthExpiredSetsReauthOncePerDay(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	home := t.TempDir()
	store := board.Store{Home: home}
	proj, _ := store.CreateProject(board.Project{Name: "Fennec"})
	w := board.Watcher{
		Name:       "notion-monitor",
		Title:      "Notion",
		What:       "Notion",
		Watch:      board.WatchSource{Kind: board.WatchScript, Run: "echo ok"},
		Wake:       board.WakeRule{On: board.WakeFire, Note: "Check"},
		Why:        "Test",
		Connection: "connected",
	}
	_ = w.Normalize()
	_, _ = store.ProposeWatcher(proj.ID, board.ProposeCreate, w, "Test", 0)

	cfgPath := DefaultConfigPath(home)
	statePath := DefaultStatePath(home)
	_ = SaveConfig(cfgPath, Config{AuthMode: AuthModeAPIToken, APIToken: "ntn_expired", APIBase: srv.URL})

	fixedNow := func() time.Time { return time.Date(2026, 12, 3, 6, 0, 0, 0, time.UTC) }
	var out1, out2 bytes.Buffer
	if err := Poll(context.Background(), PollOptions{
		Home: home, ConfigPath: cfgPath, StatePath: statePath, Project: proj.ID, Watcher: "notion-monitor", Now: fixedNow,
	}, &out1); err != nil {
		t.Fatalf("Poll 1: %v", err)
	}
	if !strings.Contains(out1.String(), "notion-auth-expired-2026-12-03") {
		t.Fatalf("expected auth expired event, got: %s", out1.String())
	}
	wf, _ := store.Watchers(proj.ID)
	if wf.Watchers[0].Connection != "reauth" {
		t.Fatalf("expected reauth, got %q", wf.Watchers[0].Connection)
	}

	// Second poll same day must not emit duplicate auth alert.
	if err := Poll(context.Background(), PollOptions{
		Home: home, ConfigPath: cfgPath, StatePath: statePath, Project: proj.ID, Watcher: "notion-monitor", Now: fixedNow,
	}, &out2); err != nil {
		t.Fatalf("Poll 2: %v", err)
	}
	if out2.Len() != 0 {
		t.Fatalf("expected no duplicate auth alert same day, got: %s", out2.String())
	}
}

func TestMCPOAuthFlowAndTokenRefresh(t *testing.T) {
	var tokenCalls atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(OAuthMetadata{
				Issuer:                srvURL,
				AuthorizationEndpoint: srvURL + "/authorize",
				TokenEndpoint:         srvURL + "/token",
				RegistrationEndpoint:  srvURL + "/register",
			})
		case "/register":
			_ = json.NewEncoder(w).Encode(map[string]any{"client_id": "test-client-id"})
		case "/token":
			n := tokenCalls.Add(1)
			_ = r.ParseForm()
			if n == 1 {
				if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "auth-code-123" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "tok-1",
					"refresh_token": "ref-1",
					"expires_in":    3600,
				})
				return
			}
			if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "ref-1" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "tok-2",
				"refresh_token": "ref-2",
				"expires_in":    3600,
			})
		case "/mcp":
			if r.Header.Get("Authorization") == "Bearer tok-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.Header.Get("Authorization") != "Bearer tok-2" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var rpcReq mcpRPCRequest
			_ = json.NewDecoder(r.Body).Decode(&rpcReq)
			switch rpcReq.Method {
			case "initialize":
				w.Header().Set("Mcp-Session-Id", "sess-1")
				_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpcReq.ID, "result": map[string]any{"protocolVersion": "2025-03-26"}})
			case "tools/list":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      rpcReq.ID,
					"result": map[string]any{
						"tools": []map[string]string{{"name": "notion-search"}, {"name": "notion-get-comments"}, {"name": "notion-create-comment"}},
					},
				})
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	cfgPath := filepath.Join(t.TempDir(), "notion-config.json")
	cfg, err := StartOAuthFlow(context.Background(), OAuthFlowOptions{
		ConfigPath: cfgPath,
		Issuer:     srvURL,
		MCPURL:     srvURL + "/mcp",
		Timeout:    10 * time.Second,
		OnAuthURL: func(authURL, callbackURL string, _ time.Time) {
			go func() {
				u, _ := url.Parse(authURL)
				state := u.Query().Get("state")
				resp, err := http.Get(callbackURL + "?code=auth-code-123&state=" + url.QueryEscape(state))
				if err == nil {
					_ = resp.Body.Close()
				}
			}()
		},
	})
	if err != nil {
		t.Fatalf("StartOAuthFlow: %v", err)
	}
	if cfg.AccessToken != "tok-1" || cfg.RefreshToken != "ref-1" {
		t.Fatalf("unexpected oauth config: %+v", cfg)
	}

	// Verify triggers 401 on tok-1, auto-refreshes to tok-2, and succeeds.
	client, err := NewMCPClient(cfg, cfgPath)
	if err != nil {
		t.Fatalf("NewMCPClient: %v", err)
	}
	id, err := client.Verify(context.Background())
	if err != nil {
		t.Fatalf("MCP Verify after refresh: %v", err)
	}
	if id.AuthMode != AuthModeMCPOAuth {
		t.Fatalf("unexpected identity: %+v", id)
	}
	reloaded, err := LoadConfig(cfgPath)
	if err != nil || reloaded.AccessToken != "tok-2" || reloaded.RefreshToken != "ref-2" {
		t.Fatalf("expected persisted refreshed token, got %+v (err=%v)", reloaded, err)
	}
}

func TestParseHostedMCPFormats(t *testing.T) {
	recentJSON := `{"results":[{"type":"database","url":"https://app.notion.com/p/2e951b1c255a80f88eaac9bb9673c2bc?pvs=204","title":"Runta MVP"},{"type":"page","url":"https://app.notion.com/p/39751b1c255a80e49212e2045b72d6f9?pvs=204","title":"Spec"}]}`
	pages, dbs := parseMCPSearchResultsSplit(recentJSON, 10, 10)
	if len(pages) != 1 || pages[0].ID != "39751b1c-255a-80e4-9212-e2045b72d6f9" {
		t.Fatalf("unexpected pages: %+v", pages)
	}
	if len(dbs) != 1 || dbs[0].ID != "2e951b1c-255a-80f8-8eaa-c9bb9673c2bc" || dbs[0].Title != "Runta MVP" {
		t.Fatalf("unexpected dbs: %+v", dbs)
	}

	rowsJSON := `{"results":[{"Status":"Open","Task":"Fix sync","url":"https://app.notion.com/p/3c951b1c255a804ab711e035e12617d1"}]}`
	entries := parseMCPDatabaseEntries(rowsJSON, 10)
	if len(entries) != 1 || entries[0].Title != "Fix sync" || entries[0].Properties["Status"] != "Open" {
		t.Fatalf("unexpected db rows: %+v", entries)
	}

	commentsJSON := `{"suggested_edits_status":"included","text":"<discussions total-count=\"1\"><discussion id=\"discussion://p/b/d1\" resolved=\"false\"><comment id=\"c1\" url=\"https://app.notion.com/p/42b51b1c255a81ef8c64fc83605699b2?d=d1\" user-url=\"user://u-123/alice@example.com\" datetime=\"2026-12-03T07:29:09.057Z\" by-you=\"false\">Looks great!</comment></discussion></discussions>"}`
	comments := parseMCPComments("42b51b1c-255a-81ef-8c64-fc83605699b2", commentsJSON)
	if len(comments) != 1 || comments[0].ID != "c1" || comments[0].DiscussionID != "discussion://p/b/d1" || comments[0].AuthorID != "u-123" || comments[0].AuthorName != "alice@example.com" || comments[0].Text != "Looks great!" {
		t.Fatalf("unexpected comments: %+v", comments)
	}
}

func TestMCPDiscoverUsesSearchLastEdited(t *testing.T) {
	var calledTools []string
	var searchArgs map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var rpcReq struct {
			ID     int64          `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&rpcReq)
		switch rpcReq.Method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpcReq.ID, "result": map[string]any{"protocolVersion": "2025-03-26"}})
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpcReq.ID,
				"result": map[string]any{
					"tools": []map[string]string{
						{"name": "notion-list-recent-pages"},
						{"name": "notion-search"},
					},
				},
			})
		case "tools/call":
			name, _ := rpcReq.Params["name"].(string)
			args, _ := rpcReq.Params["arguments"].(map[string]any)
			calledTools = append(calledTools, name)
			if name == "notion-search" {
				searchArgs = args
				payload := `{"results":[` +
					`{"id":"42b51b1c-255a-811d-a680-f7cf34d00487","type":"page","title":"Recent Page","url":"https://app.notion.com/p/42b51b1c255a811da680f7cf34d00487","timestamp":"2026-12-03T05:59:00.000Z"},` +
					`{"id":"42351b1c-255a-81fb-ab97-d019bd0b94f2","type":"database","title":"FrontierHarness Contacts","url":"https://app.notion.com/p/42351b1c255a81fbab97d019bd0b94f2","timestamp":"2026-11-25T14:52:00.000Z"}` +
					`]}`
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      rpcReq.ID,
					"result":  map[string]any{"content": []map[string]string{{"type": "text", "text": payload}}},
				})
				return
			}
			t.Errorf("unexpected tool call %q", name)
		}
	}))
	defer srv.Close()

	client, err := NewMCPClient(Config{
		AuthMode:    AuthModeMCPOAuth,
		AccessToken: "tok-test",
		MCPURL:      srv.URL,
	}, filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatalf("NewMCPClient: %v", err)
	}
	pages, dbs, err := client.Discover(context.Background(), 20, 10)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(calledTools) != 1 || calledTools[0] != "notion-search" {
		t.Fatalf("expected only notion-search to be called, got %v", calledTools)
	}
	if searchArgs["sort"] != "last_edited" || searchArgs["query"] != "" || searchArgs["page_size"] != float64(50) {
		t.Fatalf("unexpected notion-search args: %+v", searchArgs)
	}
	if len(pages) != 1 || pages[0].ID != "42b51b1c-255a-811d-a680-f7cf34d00487" || pages[0].Title != "Recent Page" {
		t.Fatalf("unexpected pages: %+v", pages)
	}
	if len(dbs) != 1 || dbs[0].ID != "42351b1c-255a-81fb-ab97-d019bd0b94f2" || dbs[0].Title != "FrontierHarness Contacts" {
		t.Fatalf("unexpected dbs: %+v", dbs)
	}
}

func TestMCPDiscoverFallsBackToRecentPages(t *testing.T) {
	var calledTools []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var rpcReq struct {
			ID     int64          `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&rpcReq)
		switch rpcReq.Method {
		case "initialize":
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": rpcReq.ID, "result": map[string]any{"protocolVersion": "2025-03-26"}})
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      rpcReq.ID,
				"result": map[string]any{
					"tools": []map[string]string{
						{"name": "notion-search"},
						{"name": "notion-list-recent-pages"},
					},
				},
			})
		case "tools/call":
			name, _ := rpcReq.Params["name"].(string)
			calledTools = append(calledTools, name)
			if name == "notion-search" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      rpcReq.ID,
					"result":  map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": "sort=last_edited requires Business plan"}}},
				})
				return
			}
			if name == "notion-list-recent-pages" {
				payload := `{"results":[{"id":"39751b1c-255a-80e4-9212-e2045b72d6f9","type":"page","title":"Fallback Page"}]}`
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      rpcReq.ID,
					"result":  map[string]any{"content": []map[string]string{{"type": "text", "text": payload}}},
				})
				return
			}
		}
	}))
	defer srv.Close()

	client, err := NewMCPClient(Config{
		AuthMode:    AuthModeMCPOAuth,
		AccessToken: "tok-test",
		MCPURL:      srv.URL,
	}, filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatalf("NewMCPClient: %v", err)
	}
	pages, dbs, err := client.Discover(context.Background(), 20, 10)
	if err != nil {
		t.Fatalf("Discover fallback: %v", err)
	}
	if len(calledTools) != 2 || calledTools[0] != "notion-search" || calledTools[1] != "notion-list-recent-pages" {
		t.Fatalf("unexpected tool sequence: %v", calledTools)
	}
	if len(pages) != 1 || pages[0].Title != "Fallback Page" || len(dbs) != 0 {
		t.Fatalf("unexpected fallback result: pages=%+v dbs=%+v", pages, dbs)
	}
}

type fakePollBackend struct {
	pages   []PageSummary
	dbs     []DatabaseSummary
	entries map[string][]PageSummary
}

func (f *fakePollBackend) Verify(context.Context) (Identity, error) {
	return Identity{UserID: "u1", UserName: "Tester", WorkspaceName: "Runta Space", AuthMode: AuthModeMCPOAuth}, nil
}

func (f *fakePollBackend) Discover(context.Context, int, int) ([]PageSummary, []DatabaseSummary, error) {
	return f.pages, f.dbs, nil
}

func (f *fakePollBackend) QueryDatabase(_ context.Context, dbID string, _ int) ([]PageSummary, error) {
	return f.entries[dbID], nil
}

func (f *fakePollBackend) GetPage(_ context.Context, pageID string) (PageSummary, error) {
	return PageSummary{ID: pageID, Title: "Page " + pageID, URL: PageURL(pageID)}, nil
}

func (f *fakePollBackend) ListComments(context.Context, string) ([]Comment, error) {
	return nil, nil
}

func (f *fakePollBackend) CreateComment(context.Context, string, string, string) (ReplyResult, error) {
	return ReplyResult{}, nil
}

func TestPollBaselinesNewlyPinnedDatabaseWithoutFalsePositives(t *testing.T) {
	home := t.TempDir()
	cfgPath := DefaultConfigPath(home)
	statePath := DefaultStatePath(home)

	pinnedDB := "41a51b1c-255a-8140-bc55-fe61819df623"
	discoveredDB := "42351b1c-255a-81fb-ab97-d019bd0b94f2"
	autoDiscover := true
	if err := SaveConfig(cfgPath, Config{
		AuthMode:     AuthModeMCPOAuth,
		AccessToken:  "tok",
		Databases:    []string{"https://app.notion.com/p/41a51b1c255a8140bc55fe61819df623"},
		AutoDiscover: &autoDiscover,
	}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	// Simulate an already-initialized monitor that previously saw 0 databases.
	if err := SaveState(statePath, PollState{
		Initialized:  true,
		SeenComments: map[string]bool{"old-cmt": true},
	}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	backend := &fakePollBackend{
		pages: []PageSummary{{ID: "42b51b1c-255a-811d-a680-f7cf34d00487", Title: "Recent Page"}},
		dbs:   []DatabaseSummary{{ID: discoveredDB, Title: "FrontierHarness Contacts"}},
		entries: map[string][]PageSummary{
			pinnedDB: {
				{ID: "11111111-1111-1111-1111-111111111111", Title: "Historical Task 1"},
				{ID: "22222222-2222-2222-2222-222222222222", Title: "Historical Task 2"},
			},
			discoveredDB: {
				{ID: "33333333-3333-3333-3333-333333333333", Title: "Historical Contact 1"},
			},
		},
	}

	// First poll with the newly added/discovered databases must baseline them with 0 events.
	var out1 bytes.Buffer
	if err := Poll(context.Background(), PollOptions{
		Home:       home,
		ConfigPath: cfgPath,
		StatePath:  statePath,
		Backend:    backend,
	}, &out1); err != nil {
		t.Fatalf("Poll 1: %v", err)
	}
	if out1.Len() != 0 {
		t.Fatalf("expected 0 events when baselining newly seen databases, got:\n%s", out1.String())
	}
	st, err := LoadState(statePath)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if !st.SeenDatabases[pinnedDB] || !st.SeenDatabases[discoveredDB] {
		t.Fatalf("expected both databases marked seen, got %+v", st.SeenDatabases)
	}
	if len(st.SeenDBEntries) != 3 {
		t.Fatalf("expected 3 historical entries recorded, got %d", len(st.SeenDBEntries))
	}

	// Subsequent poll emits genuinely new entries added to the pinned database.
	backend.entries[pinnedDB] = append(backend.entries[pinnedDB], PageSummary{
		ID:    "44444444-4444-4444-4444-444444444444",
		Title: "New Fennec Task",
	})
	var out2 bytes.Buffer
	if err := Poll(context.Background(), PollOptions{
		Home:       home,
		ConfigPath: cfgPath,
		StatePath:  statePath,
		Backend:    backend,
	}, &out2); err != nil {
		t.Fatalf("Poll 2: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out2.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "New Fennec Task") {
		t.Fatalf("expected 1 event for new task, got:\n%s", out2.String())
	}
}
