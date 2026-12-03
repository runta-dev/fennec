package notion

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// MCPClient talks to Notion's official hosted MCP server (https://mcp.notion.com/mcp)
// over Streamable HTTP JSON-RPC 2.0 using OAuth 2.1 bearer tokens with automatic refresh.
type MCPClient struct {
	cfg        Config
	configPath string
	httpClient *http.Client

	mu        sync.Mutex
	sessionID string
	tools     map[string]bool
	reqID     atomic.Int64
}

// NewMCPClient creates a Notion MCP client from cfg.
func NewMCPClient(cfg Config, configPath string) (*MCPClient, error) {
	if strings.TrimSpace(cfg.AccessToken) == "" && strings.TrimSpace(cfg.RefreshToken) == "" {
		return nil, &AuthError{Reason: "oauth access_token is required"}
	}
	if strings.TrimSpace(cfg.MCPURL) == "" {
		cfg.MCPURL = DefaultMCPURL
	}
	if strings.TrimSpace(cfg.OAuthIssuer) == "" {
		cfg.OAuthIssuer = DefaultOAuthIssuer
	}
	return &MCPClient{
		cfg:        cfg,
		configPath: configPath,
		httpClient: &http.Client{Timeout: 45 * time.Second},
	}, nil
}

type mcpRPCRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type mcpRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *MCPClient) ensureFreshToken(ctx context.Context) error {
	c.mu.Lock()
	exp := strings.TrimSpace(c.cfg.ExpiresAt)
	hasAccess := strings.TrimSpace(c.cfg.AccessToken) != ""
	hasRefresh := strings.TrimSpace(c.cfg.RefreshToken) != ""
	c.mu.Unlock()

	needsRefresh := !hasAccess
	if !needsRefresh && exp != "" {
		if t, err := time.Parse(time.RFC3339, exp); err == nil && time.Until(t) < 2*time.Minute {
			needsRefresh = true
		}
	}
	if !needsRefresh {
		return nil
	}
	if !hasRefresh {
		if !hasAccess {
			return &AuthError{Reason: "notion oauth token missing"}
		}
		return nil
	}
	return c.refreshToken(ctx)
}

func (c *MCPClient) refreshToken(ctx context.Context) error {
	c.mu.Lock()
	cfg := c.cfg
	c.mu.Unlock()
	updated, err := RefreshOAuthToken(ctx, c.httpClient, cfg, c.configPath)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.cfg = updated
	c.sessionID = ""
	c.mu.Unlock()
	return nil
}

func (c *MCPClient) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := c.ensureFreshToken(ctx); err != nil {
		return nil, err
	}
	res, status, err := c.rpcOnce(ctx, method, params)
	if err != nil && status == http.StatusUnauthorized {
		if rerr := c.refreshToken(ctx); rerr != nil {
			return nil, &AuthError{Reason: "notion oauth token expired", Err: rerr}
		}
		res, status, err = c.rpcOnce(ctx, method, params)
		if err != nil && status == http.StatusUnauthorized {
			return nil, &AuthError{Reason: "notion oauth token rejected after refresh", Err: err}
		}
	}
	return res, err
}

func (c *MCPClient) rpcOnce(ctx context.Context, method string, params any) (json.RawMessage, int, error) {
	id := c.reqID.Add(1)
	payload, err := json.Marshal(mcpRPCRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.MCPURL, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	c.mu.Lock()
	token := c.cfg.AccessToken
	sid := c.sessionID
	c.mu.Unlock()

	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if sid != "" {
		req.Header.Set("Mcp-Session-Id", sid)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	if newSID := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); newSID != "" {
		c.mu.Lock()
		c.sessionID = newSID
		c.mu.Unlock()
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, resp.StatusCode, &AuthError{Reason: "notion mcp unauthorized (401)"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("notion mcp %s: status %d: %s", method, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	rpcResp, err := decodeMCPResponse(resp.Header.Get("Content-Type"), body)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("notion mcp %s: %w", method, err)
	}
	if rpcResp.Error != nil {
		return nil, resp.StatusCode, fmt.Errorf("notion mcp %s: error %d: %s", method, rpcResp.Error.Code, rpcResp.Error.Message)
	}
	return rpcResp.Result, resp.StatusCode, nil
}

func decodeMCPResponse(contentType string, body []byte) (mcpRPCResponse, error) {
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") || bytes.HasPrefix(bytes.TrimSpace(body), []byte("event:")) || bytes.HasPrefix(bytes.TrimSpace(body), []byte("data:")) {
		scanner := bufio.NewScanner(bytes.NewReader(body))
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		var last mcpRPCResponse
		found := false
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" || data == "[DONE]" {
				continue
			}
			var r mcpRPCResponse
			if err := json.Unmarshal([]byte(data), &r); err == nil && (len(r.Result) > 0 || r.Error != nil) {
				last = r
				found = true
			}
		}
		if found {
			return last, nil
		}
		return mcpRPCResponse{}, errors.New("no JSON-RPC payload in SSE stream")
	}
	var r mcpRPCResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return mcpRPCResponse{}, err
	}
	return r, nil
}

func (c *MCPClient) ensureInitialized(ctx context.Context) error {
	c.mu.Lock()
	initialized := c.tools != nil
	c.mu.Unlock()
	if initialized {
		return nil
	}
	_, err := c.rpc(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-03-26",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "fennec", "version": "1.0"},
	})
	if err != nil {
		return err
	}
	tools, err := c.ListTools(ctx)
	if err != nil {
		return err
	}
	set := make(map[string]bool, len(tools))
	for _, t := range tools {
		set[t] = true
	}
	c.mu.Lock()
	c.tools = set
	c.mu.Unlock()
	return nil
}

// ListTools returns the tool names advertised by the Notion MCP server.
func (c *MCPClient) ListTools(ctx context.Context) ([]string, error) {
	raw, err := c.rpc(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(resp.Tools))
	for _, t := range resp.Tools {
		out = append(out, t.Name)
	}
	return out, nil
}

func (c *MCPClient) pickTool(candidates ...string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, name := range candidates {
		if c.tools[name] {
			return name
		}
	}
	return ""
}

func (c *MCPClient) callToolText(ctx context.Context, name string, args map[string]any) (string, error) {
	raw, err := c.rpc(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": args,
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return string(raw), nil
	}
	var parts []string
	for _, item := range resp.Content {
		if item.Text != "" {
			parts = append(parts, item.Text)
		}
	}
	joined := strings.TrimSpace(strings.Join(parts, "\n"))
	if resp.IsError {
		if strings.Contains(strings.ToLower(joined), "unauthorized") || strings.Contains(strings.ToLower(joined), "token") {
			return "", &AuthError{Reason: joined}
		}
		return "", fmt.Errorf("notion mcp tool %s error: %s", name, joined)
	}
	return joined, nil
}

// Verify initializes the MCP session and identifies the authenticated user.
func (c *MCPClient) Verify(ctx context.Context) (Identity, error) {
	if err := c.ensureInitialized(ctx); err != nil {
		return Identity{}, err
	}
	id := Identity{
		UserID:        c.cfg.UserID,
		UserName:      c.cfg.UserName,
		WorkspaceName: c.cfg.WorkspaceName,
		AuthMode:      AuthModeMCPOAuth,
	}
	if tool := c.pickTool("notion-get-self", "API-get-self"); tool != "" {
		if text, err := c.callToolText(ctx, tool, map[string]any{}); err == nil {
			var parsed struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Bot  *struct {
					WorkspaceName string `json:"workspace_name"`
				} `json:"bot"`
			}
			if json.Unmarshal([]byte(text), &parsed) == nil {
				if parsed.ID != "" {
					id.UserID = parsed.ID
				}
				if parsed.Name != "" {
					id.UserName = parsed.Name
				}
				if parsed.Bot != nil && parsed.Bot.WorkspaceName != "" {
					id.WorkspaceName = parsed.Bot.WorkspaceName
				}
			}
		}
	}
	return id, nil
}

// Discover searches pages and databases via Notion MCP's search tool.
func (c *MCPClient) Discover(ctx context.Context, maxPages, maxDatabases int) ([]PageSummary, []DatabaseSummary, error) {
	if err := c.ensureInitialized(ctx); err != nil {
		return nil, nil, err
	}
	tool := c.pickTool("notion-search", "search", "API-post-search")
	if tool == "" {
		return nil, nil, errors.New("notion mcp: search tool not advertised")
	}
	text, err := c.callToolText(ctx, tool, map[string]any{"query": ""})
	if err != nil {
		return nil, nil, err
	}
	pages, dbs := parseMCPSearchResults(text, maxPages, maxDatabases)
	return pages, dbs, nil
}

// QueryDatabase fetches entries from a Notion database/data source via MCP.
func (c *MCPClient) QueryDatabase(ctx context.Context, dbID string, limit int) ([]PageSummary, error) {
	if err := c.ensureInitialized(ctx); err != nil {
		return nil, err
	}
	dbID = NormalizeID(dbID)
	tool := c.pickTool("notion-fetch", "fetch", "API-post-database-query")
	if tool == "" {
		return nil, errors.New("notion mcp: fetch tool not advertised")
	}
	args := map[string]any{"id": dbID}
	if tool == "API-post-database-query" {
		args = map[string]any{"database_id": dbID, "page_size": limit}
	}
	text, err := c.callToolText(ctx, tool, args)
	if err != nil {
		return nil, err
	}
	return parseMCPDatabaseEntries(text, limit), nil
}

// GetPage fetches a single Notion page via MCP.
func (c *MCPClient) GetPage(ctx context.Context, pageID string) (PageSummary, error) {
	if err := c.ensureInitialized(ctx); err != nil {
		return PageSummary{}, err
	}
	pageID = NormalizeID(pageID)
	tool := c.pickTool("notion-fetch", "fetch", "API-retrieve-a-page")
	if tool == "" {
		return PageSummary{ID: pageID, URL: PageURL(pageID)}, nil
	}
	args := map[string]any{"id": pageID}
	if tool == "API-retrieve-a-page" {
		args = map[string]any{"page_id": pageID}
	}
	text, err := c.callToolText(ctx, tool, args)
	if err != nil {
		return PageSummary{}, err
	}
	p := parseMCPPage(pageID, text)
	return p, nil
}

// ListComments lists comments on a Notion page via MCP.
func (c *MCPClient) ListComments(ctx context.Context, pageID string) ([]Comment, error) {
	if err := c.ensureInitialized(ctx); err != nil {
		return nil, err
	}
	pageID = NormalizeID(pageID)
	tool := c.pickTool("notion-get-comments", "API-retrieve-a-comment")
	if tool == "" {
		return nil, nil
	}
	args := map[string]any{"page_id": pageID}
	if tool == "API-retrieve-a-comment" {
		args = map[string]any{"block_id": pageID}
	}
	text, err := c.callToolText(ctx, tool, args)
	if err != nil {
		return nil, err
	}
	return parseMCPComments(pageID, text), nil
}

// CreateComment posts a comment on a Notion page or discussion thread via MCP.
func (c *MCPClient) CreateComment(ctx context.Context, pageID, discussionID, text string) (ReplyResult, error) {
	if err := c.ensureInitialized(ctx); err != nil {
		return ReplyResult{}, err
	}
	pageID = NormalizeID(pageID)
	discussionID = strings.TrimSpace(discussionID)
	text = strings.TrimSpace(text)
	if text == "" {
		return ReplyResult{}, errors.New("notion: comment text is required")
	}
	tool := c.pickTool("notion-create-comment", "API-create-a-comment")
	if tool == "" {
		return ReplyResult{}, errors.New("notion mcp: create comment tool not advertised")
	}
	var args map[string]any
	if tool == "API-create-a-comment" {
		args = map[string]any{
			"rich_text": []map[string]any{
				{"type": "text", "text": map[string]string{"content": text}},
			},
		}
		if discussionID != "" {
			args["discussion_id"] = discussionID
		} else {
			args["parent"] = map[string]string{"page_id": pageID}
		}
	} else {
		args = map[string]any{
			"rich_text": []map[string]any{
				{"type": "text", "text": map[string]string{"content": text}},
			},
		}
		if discussionID != "" {
			args["discussion_id"] = discussionID
		} else {
			args["parent"] = map[string]string{"page_id": pageID}
		}
	}
	out, err := c.callToolText(ctx, tool, args)
	if err != nil {
		return ReplyResult{}, err
	}
	var parsed struct {
		ID           string `json:"id"`
		DiscussionID string `json:"discussion_id"`
	}
	_ = json.Unmarshal([]byte(out), &parsed)
	return ReplyResult{
		CommentID:    parsed.ID,
		DiscussionID: parsed.DiscussionID,
		PageID:       pageID,
		Link:         PageURL(pageID),
	}, nil
}

func parseMCPSearchResults(text string, maxPages, maxDBs int) ([]PageSummary, []DatabaseSummary) {
	var parsed struct {
		Results []struct {
			ID        string `json:"id"`
			Object    string `json:"object"`
			Type      string `json:"type"`
			Title     string `json:"title"`
			URL       string `json:"url"`
			Timestamp string `json:"timestamp"`
			Highlight string `json:"highlight"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, nil
	}
	var pages []PageSummary
	var dbs []DatabaseSummary
	for _, r := range parsed.Results {
		id := NormalizeID(r.ID)
		if id == "" {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(r.Type))
		if kind == "" {
			kind = strings.ToLower(strings.TrimSpace(r.Object))
		}
		title := strings.TrimSpace(r.Title)
		if title == "" {
			title = "Untitled"
		}
		link := r.URL
		if link == "" {
			link = PageURL(id)
		}
		if kind == "database" || kind == "data_source" {
			if len(dbs) < maxDBs {
				dbs = append(dbs, DatabaseSummary{ID: id, Title: title, URL: link, LastEditedTime: r.Timestamp})
			}
		} else {
			if len(pages) < maxPages {
				pages = append(pages, PageSummary{ID: id, Title: title, URL: link, LastEditedTime: r.Timestamp, Snippet: r.Highlight})
			}
		}
	}
	return pages, dbs
}

func parseMCPDatabaseEntries(text string, limit int) []PageSummary {
	var parsed struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err == nil && len(parsed.Results) > 0 {
		out := make([]PageSummary, 0, len(parsed.Results))
		for _, raw := range parsed.Results {
			if p, ok := decodeRESTPage(raw); ok {
				out = append(out, p)
				if limit > 0 && len(out) >= limit {
					break
				}
			}
		}
		return out
	}
	return nil
}

func parseMCPPage(pageID, text string) PageSummary {
	if p, ok := decodeRESTPage([]byte(text)); ok {
		return p
	}
	var parsed struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		URL   string `json:"url"`
		Text  string `json:"text"`
	}
	if json.Unmarshal([]byte(text), &parsed) == nil && (parsed.ID != "" || parsed.Title != "") {
		id := NormalizeID(parsed.ID)
		if id == "" {
			id = pageID
		}
		link := parsed.URL
		if link == "" {
			link = PageURL(id)
		}
		return PageSummary{ID: id, Title: parsed.Title, URL: link, Snippet: parsed.Text}
	}
	return PageSummary{ID: pageID, Title: "Untitled", URL: PageURL(pageID), Snippet: text}
}

func parseMCPComments(pageID, text string) []Comment {
	var parsed struct {
		Results []struct {
			ID           string `json:"id"`
			DiscussionID string `json:"discussion_id"`
			CreatedTime  string `json:"created_time"`
			CreatedBy    struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"created_by"`
			RichText []restRichText `json:"rich_text"`
			Text     string         `json:"text"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil
	}
	out := make([]Comment, 0, len(parsed.Results))
	for _, item := range parsed.Results {
		body := joinRichText(item.RichText)
		if body == "" {
			body = strings.TrimSpace(item.Text)
		}
		if item.ID == "" || body == "" {
			continue
		}
		out = append(out, Comment{
			ID:           item.ID,
			DiscussionID: item.DiscussionID,
			PageID:       pageID,
			PageURL:      PageURL(pageID),
			AuthorID:     item.CreatedBy.ID,
			AuthorName:   item.CreatedBy.Name,
			Text:         body,
			CreatedTime:  item.CreatedTime,
		})
	}
	return out
}
