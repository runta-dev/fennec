package notion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// RESTClient talks to https://api.notion.com/v1 using an Internal Integration Token
// or OAuth bearer token (matching runta-dev/foxden and runta-dev/ragbot).
type RESTClient struct {
	token       string
	baseURL     string
	version     string
	httpClient  *http.Client
	minInterval time.Duration

	mu       sync.Mutex
	lastCall time.Time
}

// NewRESTClient creates a Notion REST API client from cfg.
func NewRESTClient(cfg Config) (*RESTClient, error) {
	token := strings.TrimSpace(cfg.APIToken)
	if token == "" {
		return nil, &AuthError{Reason: "api_token is required"}
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
	if baseURL == "" {
		baseURL = DefaultAPIBase
	}
	version := strings.TrimSpace(cfg.NotionVersion)
	if version == "" {
		version = DefaultNotionVersion
	}
	return &RESTClient{
		token:       token,
		baseURL:     baseURL,
		version:     version,
		httpClient:  &http.Client{Timeout: 30 * time.Second},
		minInterval: 350 * time.Millisecond,
	}, nil
}

func (c *RESTClient) pace(ctx context.Context) error {
	if c.minInterval <= 0 {
		return nil
	}
	c.mu.Lock()
	wait := time.Until(c.lastCall.Add(c.minInterval))
	if wait <= 0 {
		c.lastCall = time.Now()
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		c.mu.Lock()
		c.lastCall = time.Now()
		c.mu.Unlock()
		return nil
	}
}

func (c *RESTClient) do(ctx context.Context, method, path string, reqBody any, out any) error {
	if err := c.pace(ctx); err != nil {
		return err
	}
	var reader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Notion-Version", c.version)
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return &AuthError{Reason: "Notion API rejected credentials (401)"}
	}
	if resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("notion rest %s %s: forbidden (403)", method, path)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("notion rest %s %s: status %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if out != nil && len(body) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("notion rest %s %s: decode: %w", method, path, err)
		}
	}
	return nil
}

// Verify checks credentials via GET /v1/users/me.
func (c *RESTClient) Verify(ctx context.Context) (Identity, error) {
	var resp struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Bot  *struct {
			WorkspaceName string `json:"workspace_name"`
		} `json:"bot"`
	}
	if err := c.do(ctx, http.MethodGet, "/users/me", nil, &resp); err != nil {
		return Identity{}, err
	}
	id := Identity{
		UserID:   resp.ID,
		UserName: resp.Name,
		AuthMode: AuthModeAPIToken,
	}
	if resp.Bot != nil {
		id.WorkspaceName = resp.Bot.WorkspaceName
	}
	return id, nil
}

// Discover searches recently edited pages and databases accessible to the token.
func (c *RESTClient) Discover(ctx context.Context, maxPages, maxDatabases int) ([]PageSummary, []DatabaseSummary, error) {
	if maxPages <= 0 {
		maxPages = DefaultMaxPages
	}
	if maxDatabases <= 0 {
		maxDatabases = DefaultMaxDatabases
	}
	var pages []PageSummary
	var dbs []DatabaseSummary

	pageResp, err := c.search(ctx, "page", maxPages)
	if err != nil {
		return nil, nil, err
	}
	for _, raw := range pageResp {
		if p, ok := decodeRESTPage(raw); ok {
			pages = append(pages, p)
		}
	}

	dbResp, err := c.search(ctx, "database", maxDatabases)
	if err != nil {
		return pages, nil, err
	}
	for _, raw := range dbResp {
		if d, ok := decodeRESTDatabase(raw); ok {
			dbs = append(dbs, d)
		}
	}
	return pages, dbs, nil
}

func (c *RESTClient) search(ctx context.Context, objectType string, pageSize int) ([]json.RawMessage, error) {
	if pageSize > 100 {
		pageSize = 100
	}
	payload := map[string]any{
		"page_size": pageSize,
		"filter": map[string]string{
			"property": "object",
			"value":    objectType,
		},
		"sort": map[string]string{
			"direction": "descending",
			"timestamp": "last_edited_time",
		},
	}
	var resp struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := c.do(ctx, http.MethodPost, "/search", payload, &resp); err != nil {
		return nil, err
	}
	return resp.Results, nil
}

// QueryDatabase queries recent entries from a Notion database.
func (c *RESTClient) QueryDatabase(ctx context.Context, dbID string, limit int) ([]PageSummary, error) {
	dbID = NormalizeID(dbID)
	if dbID == "" {
		return nil, errors.New("notion: empty database_id")
	}
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	payload := map[string]any{
		"page_size": limit,
		"sorts": []map[string]string{
			{"timestamp": "last_edited_time", "direction": "descending"},
		},
	}
	var resp struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := c.do(ctx, http.MethodPost, "/databases/"+url.PathEscape(dbID)+"/query", payload, &resp); err != nil {
		return nil, err
	}
	out := make([]PageSummary, 0, len(resp.Results))
	for _, raw := range resp.Results {
		if p, ok := decodeRESTPage(raw); ok {
			out = append(out, p)
		}
	}
	return out, nil
}

// GetPage fetches metadata for a single Notion page.
func (c *RESTClient) GetPage(ctx context.Context, pageID string) (PageSummary, error) {
	pageID = NormalizeID(pageID)
	if pageID == "" {
		return PageSummary{}, errors.New("notion: empty page_id")
	}
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, "/pages/"+url.PathEscape(pageID), nil, &raw); err != nil {
		return PageSummary{}, err
	}
	p, ok := decodeRESTPage(raw)
	if !ok {
		return PageSummary{}, fmt.Errorf("notion: invalid page response for %s", pageID)
	}
	return p, nil
}

// ListComments lists unresolved comments on a Notion page/block.
func (c *RESTClient) ListComments(ctx context.Context, pageID string) ([]Comment, error) {
	pageID = NormalizeID(pageID)
	if pageID == "" {
		return nil, errors.New("notion: empty page_id")
	}
	var resp struct {
		Results []struct {
			ID           string `json:"id"`
			DiscussionID string `json:"discussion_id"`
			CreatedTime  string `json:"created_time"`
			CreatedBy    struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"created_by"`
			RichText []restRichText `json:"rich_text"`
		} `json:"results"`
	}
	path := "/comments?block_id=" + url.QueryEscape(pageID) + "&page_size=100"
	if err := c.do(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	out := make([]Comment, 0, len(resp.Results))
	for _, item := range resp.Results {
		out = append(out, Comment{
			ID:           item.ID,
			DiscussionID: item.DiscussionID,
			PageID:       pageID,
			PageURL:      PageURL(pageID),
			AuthorID:     item.CreatedBy.ID,
			AuthorName:   item.CreatedBy.Name,
			Text:         joinRichText(item.RichText),
			CreatedTime:  item.CreatedTime,
		})
	}
	return out, nil
}

// CreateComment posts a comment on a Notion page or replies to a discussion thread.
func (c *RESTClient) CreateComment(ctx context.Context, pageID, discussionID, text string) (ReplyResult, error) {
	pageID = NormalizeID(pageID)
	discussionID = strings.TrimSpace(discussionID)
	text = strings.TrimSpace(text)
	if text == "" {
		return ReplyResult{}, errors.New("notion: comment text is required")
	}
	if pageID == "" && discussionID == "" {
		return ReplyResult{}, errors.New("notion: page_id or discussion_id is required")
	}
	payload := map[string]any{
		"rich_text": []map[string]any{
			{
				"type": "text",
				"text": map[string]string{"content": text},
			},
		},
	}
	if discussionID != "" {
		payload["discussion_id"] = discussionID
	} else {
		payload["parent"] = map[string]string{"page_id": pageID}
	}
	var resp struct {
		ID           string `json:"id"`
		DiscussionID string `json:"discussion_id"`
		Parent       struct {
			PageID string `json:"page_id"`
		} `json:"parent"`
	}
	if err := c.do(ctx, http.MethodPost, "/comments", payload, &resp); err != nil {
		return ReplyResult{}, err
	}
	resPageID := pageID
	if resPageID == "" {
		resPageID = resp.Parent.PageID
	}
	return ReplyResult{
		CommentID:    resp.ID,
		DiscussionID: resp.DiscussionID,
		PageID:       resPageID,
		Link:         PageURL(resPageID),
	}, nil
}

type restRichText struct {
	PlainText string `json:"plain_text"`
}

func joinRichText(items []restRichText) string {
	var b strings.Builder
	for _, it := range items {
		b.WriteString(it.PlainText)
	}
	return strings.TrimSpace(b.String())
}

func decodeRESTPage(raw json.RawMessage) (PageSummary, bool) {
	var p struct {
		ID             string `json:"id"`
		URL            string `json:"url"`
		CreatedTime    string `json:"created_time"`
		LastEditedTime string `json:"last_edited_time"`
		CreatedBy      struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"created_by"`
		Properties map[string]struct {
			Type     string         `json:"type"`
			Title    []restRichText `json:"title"`
			RichText []restRichText `json:"rich_text"`
			Email    string         `json:"email"`
			URL      string         `json:"url"`
			Select   *struct {
				Name string `json:"name"`
			} `json:"select"`
			Status *struct {
				Name string `json:"name"`
			} `json:"status"`
			MultiSelect []struct {
				Name string `json:"name"`
			} `json:"multi_select"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.ID == "" {
		return PageSummary{}, false
	}
	title := ""
	props := map[string]string{}
	for name, prop := range p.Properties {
		switch prop.Type {
		case "title":
			if t := joinRichText(prop.Title); t != "" {
				title = t
			}
		case "rich_text":
			if v := joinRichText(prop.RichText); v != "" {
				props[name] = v
			}
		case "select":
			if prop.Select != nil && prop.Select.Name != "" {
				props[name] = prop.Select.Name
			}
		case "status":
			if prop.Status != nil && prop.Status.Name != "" {
				props[name] = prop.Status.Name
			}
		case "multi_select":
			if len(prop.MultiSelect) > 0 {
				vals := make([]string, 0, len(prop.MultiSelect))
				for _, m := range prop.MultiSelect {
					if m.Name != "" {
						vals = append(vals, m.Name)
					}
				}
				if len(vals) > 0 {
					props[name] = strings.Join(vals, ", ")
				}
			}
		case "email":
			if prop.Email != "" {
				props[name] = prop.Email
			}
		case "url":
			if prop.URL != "" {
				props[name] = prop.URL
			}
		}
	}
	if title == "" {
		title = "Untitled"
	}
	link := p.URL
	if link == "" {
		link = PageURL(p.ID)
	}
	return PageSummary{
		ID:             NormalizeID(p.ID),
		Title:          title,
		URL:            link,
		CreatedTime:    p.CreatedTime,
		LastEditedTime: p.LastEditedTime,
		AuthorID:       p.CreatedBy.ID,
		AuthorName:     p.CreatedBy.Name,
		Properties:     props,
	}, true
}

func decodeRESTDatabase(raw json.RawMessage) (DatabaseSummary, bool) {
	var d struct {
		ID             string         `json:"id"`
		URL            string         `json:"url"`
		LastEditedTime string         `json:"last_edited_time"`
		Title          []restRichText `json:"title"`
	}
	if err := json.Unmarshal(raw, &d); err != nil || d.ID == "" {
		return DatabaseSummary{}, false
	}
	title := joinRichText(d.Title)
	if title == "" {
		title = "Untitled database"
	}
	return DatabaseSummary{
		ID:             NormalizeID(d.ID),
		Title:          title,
		URL:            d.URL,
		LastEditedTime: d.LastEditedTime,
	}, true
}
