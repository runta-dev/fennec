// Package github provides scoped, read-only GitHub CLI operations.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
)

type Runner interface {
	Run(ctx context.Context, args ...string) ([]byte, error)
}

type GH struct{}

func (GH) Run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			message := strings.TrimSpace(string(exit.Stderr))
			if len(message) > 1000 {
				message = message[:1000]
			}
			return nil, fmt.Errorf("github CLI: %s", message)
		}
		return nil, fmt.Errorf("github CLI: %w", err)
	}
	return out, nil
}

type Client struct {
	Runner Runner
}

var repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func (c Client) run(ctx context.Context, endpoint string, target any) error {
	runner := c.Runner
	if runner == nil {
		runner = GH{}
	}
	raw, err := runner.Run(ctx, "api", endpoint)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return errors.New("github: invalid CLI response")
	}
	return nil
}

func repository(repo string) (string, error) {
	repo = strings.TrimSpace(repo)
	if !repositoryPattern.MatchString(repo) {
		return "", errors.New("github: repo must be owner/name")
	}
	return repo, nil
}

func (c Client) Status(ctx context.Context) (any, error) {
	var user struct {
		Login string `json:"login"`
	}
	if err := c.run(ctx, "user", &user); err != nil {
		return nil, err
	}
	if user.Login == "" {
		return nil, errors.New("github: not signed in")
	}
	return map[string]any{"connected": true, "login": user.Login}, nil
}

func (c Client) Read(ctx context.Context, repo string, number int, pull bool) (any, error) {
	repo, err := repository(repo)
	if err != nil || number <= 0 {
		return nil, errors.New("github: repo and a positive issue or PR number are required")
	}
	kind := "issues"
	if pull {
		kind = "pulls"
	}
	var item json.RawMessage
	if err := c.run(ctx, fmt.Sprintf("repos/%s/%s/%d", repo, kind, number), &item); err != nil {
		return nil, err
	}
	var comments []json.RawMessage
	if err := c.run(ctx, fmt.Sprintf("repos/%s/issues/%d/comments?per_page=100", repo, number), &comments); err != nil {
		return nil, err
	}
	result := map[string]any{"item": item, "comments": comments}
	if pull {
		var reviews []json.RawMessage
		if err := c.run(ctx, fmt.Sprintf("repos/%s/pulls/%d/reviews?per_page=100", repo, number), &reviews); err != nil {
			return nil, err
		}
		result["reviews"] = reviews
	}
	return result, nil
}

func (c Client) List(ctx context.Context, repo, query string, limit int, pull bool) (any, error) {
	repo, err := repository(repo)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	kind := "issues"
	if pull {
		kind = "pulls"
	}
	var items []map[string]any
	if err := c.run(ctx, fmt.Sprintf("repos/%s/%s?state=all&sort=updated&direction=desc&per_page=100", repo, kind), &items); err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(query))
	filtered := items[:0]
	for _, item := range items {
		if !pull && item["pull_request"] != nil {
			continue
		}
		title, _ := item["title"].(string)
		if needle != "" && !strings.Contains(strings.ToLower(title), needle) {
			continue
		}
		filtered = append(filtered, item)
		if len(filtered) == limit {
			break
		}
	}
	return map[string]any{"items": filtered}, nil
}

func Command(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: fennec-terminal github <status|issue|pr|issues|prs> --repo owner/name [--number N]")
	}
	fs := flag.NewFlagSet("github "+args[0], flag.ContinueOnError)
	repo := fs.String("repo", "", "GitHub repository owner/name")
	number := fs.Int("number", 0, "issue or pull request number")
	query := fs.String("query", "", "case-insensitive title filter")
	limit := fs.Int("limit", 25, "maximum items to read")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	client := Client{}
	var result any
	var err error
	switch args[0] {
	case "status":
		result, err = client.Status(ctx)
	case "issue":
		result, err = client.Read(ctx, *repo, *number, false)
	case "pr":
		result, err = client.Read(ctx, *repo, *number, true)
	case "issues":
		result, err = client.List(ctx, *repo, *query, *limit, false)
	case "prs":
		result, err = client.List(ctx, *repo, *query, *limit, true)
	default:
		return errors.New("github: expected status, issue, pr, issues, or prs")
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(stdout).Encode(result)
}
