package owner

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"fennec/internal/board"
)

func (t Tools) activity(raw json.RawMessage) (string, error) {
	var in struct {
		Action    string   `json:"action"`
		ID        string   `json:"id"`
		Summary   string   `json:"summary"`
		Detail    string   `json:"detail"`
		Kind      string   `json:"kind"`
		Highlight *bool    `json:"highlight"`
		Threads   []string `json:"threads"`
		Messages  []int    `json:"messages"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", errors.New("invalid arguments")
	}
	var rawMap map[string]json.RawMessage
	_ = json.Unmarshal(raw, &rawMap)
	_, hasThreads := rawMap["threads"]
	_, hasMessages := rawMap["messages"]
	_, hasDetail := rawMap["detail"]
	_, hasKind := rawMap["kind"]

	mainDir := t.Store.MainDir(t.Project)
	switch in.Action {
	case "list":
		entries := board.ReadActivities(mainDir, time.Now().UTC().AddDate(0, 0, -30))
		if len(entries) == 0 {
			return "No activity entries in the last 30 days.", nil
		}
		if len(entries) > 20 {
			entries = entries[:20]
		}
		var b strings.Builder
		for _, e := range entries {
			fmt.Fprintf(&b, "- %s (%s): %s", e.ID, e.At.UTC().Format("2006-01-02 15:04 UTC"), e.Summary)
			if len(e.Threads) > 0 {
				refs := make([]string, len(e.Threads))
				for i, tr := range e.Threads {
					refs[i] = tr.Ref
				}
				fmt.Fprintf(&b, " [%s]", strings.Join(refs, ", "))
			}
			b.WriteByte('\n')
		}
		return strings.TrimRight(b.String(), "\n"), nil
	case "add":
		if strings.TrimSpace(in.Summary) == "" {
			return "", errors.New("add requires summary")
		}
		entry, err := board.AddActivity(mainDir, board.ActivityEntry{
			At:        time.Now().UTC(),
			Summary:   in.Summary,
			Detail:    strings.TrimSpace(in.Detail),
			Kind:      strings.TrimSpace(in.Kind),
			Highlight: in.Highlight != nil && *in.Highlight,
			Threads:   t.resolveActivityThreads(in.Threads),
			Messages:  in.Messages,
		})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Recorded activity %s: %s", entry.ID, entry.Summary), nil
	case "edit":
		if strings.TrimSpace(in.ID) == "" {
			return "", errors.New("edit requires id")
		}
		var threads []board.WakeThreadRef
		if hasThreads {
			threads = t.resolveActivityThreads(in.Threads)
		}
		entry, err := board.EditActivity(mainDir, in.ID, in.Summary, in.Detail, in.Kind, hasDetail, hasKind, in.Highlight, threads, hasThreads, in.Messages, hasMessages)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Updated activity %s: %s", entry.ID, entry.Summary), nil
	case "remove":
		if strings.TrimSpace(in.ID) == "" {
			return "", errors.New("remove requires id")
		}
		if err := board.RemoveActivity(mainDir, in.ID); err != nil {
			return "", err
		}
		return fmt.Sprintf("Removed activity %s", in.ID), nil
	default:
		return "", errors.New("action must be add, edit, remove or list")
	}
}

func (t Tools) resolveActivityThreads(refs []string) []board.WakeThreadRef {
	if len(refs) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]board.WakeThreadRef, 0, len(refs))
	for _, raw := range refs {
		tr := extractThreadRef(raw, "")
		if tr.Ref == "" || seen[tr.Ref] {
			continue
		}
		seen[tr.Ref] = true
		if req, err := t.Store.Request(t.Project, tr.Number); err == nil && req.Title != "" {
			tr.Title = req.Title
		}
		out = append(out, tr)
	}
	return out
}
