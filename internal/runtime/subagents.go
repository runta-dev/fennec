package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/chatlog"
	"time"
)

// Subagents uses the same terminal identity as Read. Get the PID from the
// core itself and keep it off the public session listing.
func (r *LocalRuntime) Subagents(ctx context.Context, address, id, selected string) (chatlog.SubagentList, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if IsCodexAppServerAddress(address) {
		return r.codexSubagents(ctx, address, id, selected)
	}
	if r.Query == nil || !ValidSessionID(id) {
		return chatlog.SubagentList{}, errors.New("session unavailable")
	}
	raw, err := r.Query(ctx, "terminal.get", map[string]any{"terminal": address})
	if err != nil {
		return chatlog.SubagentList{}, err
	}
	var terminal struct {
		Address, State, Cwd string
		PID                 int
		Labels              map[string]string
	}
	if len(raw) > 2<<20 || json.Unmarshal(raw, &terminal) != nil || terminal.Address != address || terminal.State != "live" || terminal.Labels["fennec.session"] != id {
		return chatlog.SubagentList{}, errors.New("session changed")
	}
	list, err := chatlog.LocalSubagents(ctx, r.Home, terminal.Labels["fennec.agent"], terminal.Cwd, terminal.PID, selected)
	if err != nil {
		return chatlog.SubagentList{}, errors.New("sub-agents unavailable")
	}
	return list, nil
}

func (r *LocalRuntime) codexSubagents(ctx context.Context, address, id, selected string) (chatlog.SubagentList, error) {
	ep, _, root, err := r.resolveCodexAppServer(ctx, address, id, false)
	if err != nil {
		return chatlog.SubagentList{}, err
	}
	client, err := dialCodexRPC(ctx, ep.Socket, 1500*time.Millisecond)
	if err != nil {
		return chatlog.SubagentList{}, err
	}
	defer client.Close()

	// thread/list separates archived threads. Collect both sets before
	// walking the tree, since a parent and its children can span pages.
	var all []chatlog.Subagent
	for _, archived := range []bool{false, true} {
		threads, err := client.listSubagents(ctx, root, archived)
		if err != nil {
			return chatlog.SubagentList{}, errors.New("could not read sub-agents")
		}
		all = append(all, threads...)
	}
	list := chatlog.SubagentTree(root, all)
	if child := list.Find(selected); child != nil {
		var response struct {
			Thread struct {
				ID, ParentThreadID string
				Turns              []codexAppServerTurn
			}
		}
		params := map[string]any{"threadId": selected, "includeTurns": true}
		if client.call(ctx, "thread/read", params, &response) == nil &&
			response.Thread.ID == selected && response.Thread.ParentThreadID == child.Parent {
			view := &chatlog.SubagentConversation{ID: selected}
			for _, turn := range response.Thread.Turns {
				for _, item := range turn.Items {
					switch item.Type {
					case "agentMessage":
						view.Add("agent", "", item.Text)
					case "userMessage":
						for _, part := range item.Content {
							if part.Type == "text" {
								view.Add("user", "", part.Text)
							}
						}
					}
				}
			}
			list.Conversation = view
		}
	}
	return list, nil
}

func (client *codexRPCClient) listSubagents(ctx context.Context, root string, archived bool) ([]chatlog.Subagent, error) {
	params := map[string]any{
		"ancestorThreadId": root, "sourceKinds": []string{"subAgentThreadSpawn"},
		"limit": 100, "archived": archived,
	}
	cursors := map[string]bool{}
	var all []chatlog.Subagent
	for {
		var page struct {
			Next string `json:"nextCursor"`
			Data []struct {
				ID, ParentThreadID, Name, AgentNickname, AgentRole, AgentPath string
				Status                                                        codexThreadStatus
			}
		}
		if err := client.call(ctx, "thread/list", params, &page); err != nil {
			return nil, err
		}
		for _, th := range page.Data {
			name := chatlog.CodexAgentName(th.AgentPath, th.AgentNickname)
			if name == "" {
				name = th.Name
			}
			state := th.Status.state()
			if archived {
				state = "closed"
			} else if th.Status.Type == "notLoaded" || th.Status.Type == "" {
				state = ""
			}
			all = append(all, chatlog.Subagent{ID: th.ID, Parent: th.ParentThreadID, Name: name, Role: th.AgentRole, State: state})
		}
		if page.Next == "" {
			return all, nil
		}
		if cursors[page.Next] || ctx.Err() != nil {
			return nil, errors.New("incomplete sub-agent list")
		}
		cursors[page.Next] = true
		params["cursor"] = page.Next
	}
}
