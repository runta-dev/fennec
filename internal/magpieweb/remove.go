package magpieweb

import (
	"context"
	"encoding/json"
	"log"
	"strings"
)

type RPC func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)

func RemoveProvider(ctx context.Context, call RPC, id string, body json.RawMessage) (agent string, forgotten int, err error) {
	var state struct {
		Providers []struct {
			ID      string `json:"id"`
			Account *struct {
				Agent  string `json:"agent"`
				Logins []struct {
					User string `json:"user"`
				} `json:"logins"`
			} `json:"account"`
		} `json:"providers"`
	}
	raw, err := call(ctx, "GET", "/api/providers", nil)
	if err != nil {
		return "", 0, err
	}
	_ = json.Unmarshal(raw, &state)
	isAccount := false
	var users []string
	for _, provider := range state.Providers {
		if provider.ID != id || provider.Account == nil {
			continue
		}
		agent, isAccount = provider.Account.Agent, true
		for _, login := range provider.Account.Logins {
			users = append(users, login.User)
		}
	}
	if agent == "" && (id == "codex" || id == "claude") {
		agent, isAccount = id, true
	}
	if _, err := call(ctx, "POST", "/api/provider/delete", body); err != nil {
		if !isAccount || !strings.Contains(strings.ToLower(err.Error()), "no provider") {
			return "", 0, err
		}
		log.Printf("provider remove: provider=%s Magpie delete: %v", id, err)
	}
	for _, user := range users {
		payload, _ := json.Marshal(map[string]string{"agent": agent, "user": user})
		if _, err := call(ctx, "POST", "/api/login/forget", payload); err != nil {
			// The cloud removal deletes it all the same.
			log.Printf("provider remove: provider=%s sign-out through Magpie failed: %v", id, err)
			continue
		}
		forgotten++
	}
	return agent, forgotten, nil
}
