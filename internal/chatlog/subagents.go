package chatlog

import (
	"context"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Subagent is display metadata only. Neither the prompt nor the agent's
// answer, transcript path or tool arguments belong in a sidebar snapshot.
type Subagent struct {
	ID     string `json:"id"`
	Parent string `json:"-"`
	Name   string `json:"name"`
	Role   string `json:"role,omitempty"`
	State  string `json:"state,omitempty"`
	Depth  int    `json:"depth,omitempty"`
	// Resolved by the cloud from the verified parent. Never a wire field.
	source string
}

type SubagentList struct {
	Supported    bool                  `json:"supported"`
	Agents       []Subagent            `json:"agents,omitempty"`
	Conversation *SubagentConversation `json:"conversation,omitempty"`
}

var agentID = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]{0,127}$`)

func ValidSubagentID(id string) bool { return agentID.MatchString(id) }

// Codex generates a nickname independently of the task name the parent
// assigned. The final component is the name, even for nested workers.
func CodexAgentName(agentPath, nickname string) string {
	if name := path.Base(strings.TrimSpace(agentPath)); name != "." && name != "/" && name != ".." {
		return name
	}
	return nickname
}

func (list SubagentList) Find(id string) *Subagent {
	for i := range list.Agents {
		if list.Agents[i].ID == id {
			return &list.Agents[i]
		}
	}
	return nil
}

func label(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if runes := []rune(s); len(runes) > 120 {
		return string(runes[:119]) + "…"
	}
	return s
}

// SubagentTree also checks reachability locally: an older agent server may
// accept a parent filter yet return unrelated threads. Keep siblings stable
// across refreshes and never follow a cycle back to the root.
func SubagentTree(root string, all []Subagent) SubagentList {
	children := map[string][]Subagent{}
	sort.SliceStable(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	for _, a := range all {
		if agentID.MatchString(a.ID) {
			children[a.Parent] = append(children[a.Parent], a)
		}
	}
	list := SubagentList{Supported: true}
	seen := map[string]bool{root: true}
	var visit func(string, int)
	visit = func(parent string, depth int) {
		for _, a := range children[parent] {
			if seen[a.ID] {
				continue
			}
			seen[a.ID] = true
			a.Depth = depth
			a.Name, a.Role = label(a.Name), label(a.Role)
			if a.Name == "" {
				a.Name = a.Role
				if a.Name == "" {
					a.Name = a.ID
				}
			}
			list.Agents = append(list.Agents, a)
			visit(a.ID, depth+1)
		}
	}
	visit(root, 0)
	return list
}

// LocalSubagents inspects only the process tree of a verified live terminal.
func LocalSubagents(ctx context.Context, home, agent, cwd string, pid int, selected string) (SubagentList, error) {
	if localSubagentsFunc == nil || pid <= 1 {
		return SubagentList{}, nil
	}
	return localSubagentsFunc(ctx, home, agent, cwd, pid, selected)
}

var localSubagentsFunc func(context.Context, string, string, string, int, string) (SubagentList, error)
