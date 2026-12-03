package linear

import (
	"context"
	"errors"
	"strings"
	"time"
)

type IssueDetails struct {
	ID          string    `json:"id"`
	Identifier  string    `json:"identifier"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	URL         string    `json:"url"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	Creator     person    `json:"creator"`
	Assignee    *person   `json:"assignee,omitempty"`
	State       struct {
		Name string `json:"name"`
	} `json:"state"`
	Team struct {
		ID   string `json:"id"`
		Key  string `json:"key"`
		Name string `json:"name"`
	} `json:"team"`
	Comments *connection[comment] `json:"comments,omitempty"`
}

const issueFields = `id identifier title description url createdAt updatedAt creator { id name } assignee { id name } state { name } team { id key name }`

func (client *Client) Issue(ctx context.Context, reference string) (IssueDetails, error) {
	reference = strings.TrimSpace(reference)
	if reference == "" {
		return IssueDetails{}, errors.New("linear issue: issue identifier or ID is required")
	}
	var result struct {
		Issue IssueDetails `json:"issue"`
	}
	if err := client.call(ctx, `query($id: String!) { issue(id: $id) { `+issueFields+` comments(first: 50) { nodes { id body url createdAt user { id name } } } } }`, map[string]any{"id": reference}, &result); err != nil {
		return IssueDetails{}, err
	}
	if result.Issue.ID == "" {
		return IssueDetails{}, errors.New("linear issue: issue not found")
	}
	return result.Issue, nil
}

func (client *Client) Issues(ctx context.Context, query string, limit int) ([]IssueDetails, error) {
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	filter := map[string]any{}
	if query = strings.TrimSpace(query); query != "" {
		filter["title"] = map[string]string{"containsIgnoreCase": query}
	}
	var result struct {
		Issues connection[IssueDetails] `json:"issues"`
	}
	if err := client.call(ctx, `query($first: Int!, $filter: IssueFilter) { issues(first: $first, filter: $filter, orderBy: updatedAt) { nodes { `+issueFields+` } } }`, map[string]any{"first": limit, "filter": filter}, &result); err != nil {
		return nil, err
	}
	return result.Issues.Nodes, nil
}
