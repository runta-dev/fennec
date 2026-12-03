package notion

import (
	"context"
	"strings"
)

// Identity describes the authenticated Notion user or integration.
type Identity struct {
	UserID        string `json:"user_id,omitempty"`
	UserName      string `json:"user_name,omitempty"`
	WorkspaceName string `json:"workspace_name,omitempty"`
	AuthMode      string `json:"auth_mode,omitempty"`
}

// PageSummary is a lightweight Notion page reference.
type PageSummary struct {
	ID             string            `json:"id"`
	Title          string            `json:"title"`
	URL            string            `json:"url,omitempty"`
	LastEditedTime string            `json:"last_edited_time,omitempty"`
	CreatedTime    string            `json:"created_time,omitempty"`
	AuthorID       string            `json:"author_id,omitempty"`
	AuthorName     string            `json:"author_name,omitempty"`
	Properties     map[string]string `json:"properties,omitempty"`
	Snippet        string            `json:"snippet,omitempty"`
}

// DatabaseSummary is a lightweight Notion database or data source reference.
type DatabaseSummary struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	URL            string `json:"url,omitempty"`
	LastEditedTime string `json:"last_edited_time,omitempty"`
}

// Comment represents a comment on a Notion page or block.
type Comment struct {
	ID           string `json:"id"`
	DiscussionID string `json:"discussion_id,omitempty"`
	PageID       string `json:"page_id,omitempty"`
	PageTitle    string `json:"page_title,omitempty"`
	PageURL      string `json:"page_url,omitempty"`
	AuthorID     string `json:"author_id,omitempty"`
	AuthorName   string `json:"author_name,omitempty"`
	Text         string `json:"text"`
	CreatedTime  string `json:"created_time,omitempty"`
}

// ReplyResult is returned after posting a Notion comment.
type ReplyResult struct {
	CommentID    string `json:"comment_id,omitempty"`
	DiscussionID string `json:"discussion_id,omitempty"`
	PageID       string `json:"page_id,omitempty"`
	Link         string `json:"link,omitempty"`
}

// Backend abstracts Notion REST API and Notion Hosted MCP behind one interface.
type Backend interface {
	Verify(ctx context.Context) (Identity, error)
	Discover(ctx context.Context, maxPages, maxDatabases int) ([]PageSummary, []DatabaseSummary, error)
	QueryDatabase(ctx context.Context, dbID string, limit int) ([]PageSummary, error)
	GetPage(ctx context.Context, pageID string) (PageSummary, error)
	ListComments(ctx context.Context, pageID string) ([]Comment, error)
	CreateComment(ctx context.Context, pageID, discussionID, text string) (ReplyResult, error)
}

// PageURL builds a canonical Notion web link from a page ID when no URL is returned.
func PageURL(pageID string) string {
	compact := strings.ReplaceAll(NormalizeID(pageID), "-", "")
	if compact == "" {
		return ""
	}
	return "https://www.notion.so/" + compact
}
