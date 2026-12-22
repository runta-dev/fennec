//go:build linux

package chatlog

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Grok persists each child's metadata under its parent session, even if
// the child's own session lives in a different worktree. A user-created
// fork also has a parent_session_id, so that field alone is insufficient.
func grokSubagents(ctx context.Context, home, cwd, requested string) (SubagentList, error) {
	bucket := func(cwd string) string {
		return filepath.Join(home, "sessions", strings.ReplaceAll(url.QueryEscape(cwd), "+", "%20"))
	}
	root, err := sessionFolder(ctx, bucket(cwd), requested, func(id string) bool {
		var summary struct {
			Info struct{ ID, Cwd string }
			Kind string `json:"session_kind"`
		}
		return readMetadata(filepath.Join(bucket(cwd), id, "summary.json"), &summary) == nil &&
			summary.Info.ID == id && summary.Info.Cwd == cwd && summary.Kind != "subagent" && summary.Kind != "subagent_fork"
	})
	if errors.Is(err, errAmbiguous) {
		return SubagentList{}, nil
	}
	if err != nil || root == "" {
		return SubagentList{Supported: requested == ""}, err
	}
	type session struct{ id, cwd string }
	queue := []session{{root, cwd}}
	seen := map[string]bool{root: true}
	var all []Subagent
	for i := 0; i < len(queue); i++ {
		parent := queue[i]
		dir := filepath.Join(bucket(parent.cwd), parent.id, "subagents")
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return SubagentList{}, err
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				return SubagentList{}, ctx.Err()
			}
			if !entry.IsDir() {
				continue
			}
			var meta struct {
				ID                  string `json:"subagent_id"`
				Parent              string `json:"parent_session_id"`
				Child               string `json:"child_session_id"`
				Role                string `json:"subagent_type"`
				Cwd                 string `json:"child_cwd"`
				Description, Status string
			}
			if readMetadata(filepath.Join(dir, entry.Name(), "meta.json"), &meta) != nil ||
				meta.Parent != parent.id || meta.ID != entry.Name() || !agentID.MatchString(meta.Child) || seen[meta.Child] {
				continue
			}
			seen[meta.Child] = true
			if !filepath.IsAbs(meta.Cwd) {
				meta.Cwd = parent.cwd
			}
			source := filepath.Join(bucket(meta.Cwd), meta.Child, "chat_history.jsonl")
			all = append(all, Subagent{ID: meta.Child, Parent: parent.id, Name: meta.Description, Role: meta.Role, State: lifecycleState(meta.Status), source: source})
			queue = append(queue, session{meta.Child, meta.Cwd})
		}
	}
	return SubagentTree(root, all), nil
}
