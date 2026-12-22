package transcript

import (
	"encoding/json"
	"strings"
)

// ParseSubagent handles a log that has already been scoped to one child.
// Normal Parse deliberately omits sidechains and non-main Kimi agents.
func ParseSubagent(line []byte, agent, id string) (items []Item, author string) {
	if agent == "agy" || agent == "cursor" {
		return Parse(line, 0), ""
	}
	var record map[string]json.RawMessage
	if json.Unmarshal(line, &record) != nil {
		return nil, ""
	}
	var kind string
	json.Unmarshal(record["type"], &kind)
	switch agent {
	case "claude":
		if kind == "user" || kind == "assistant" {
			delete(record, "isSidechain")
			return claude(kind, record), ""
		}
	case "kimi":
		var owner string
		json.Unmarshal(record["agentId"], &owner)
		if owner == "" || owner == id {
			delete(record, "agentId")
			return kimi(kind, record), ""
		}
	case "grok":
		var role string
		json.Unmarshal(record["role"], &role)
		if role == "user" || role == "assistant" {
			return claude(role, map[string]json.RawMessage{"message": line}), ""
		}
	case "codex":
		if kind != "response_item" {
			return nil, ""
		}
		var msg struct {
			Type, Author string
			Content      []struct{ Type, Text string }
		}
		payload := record["payload"]
		if json.Unmarshal(payload, &msg) != nil {
			return nil, ""
		}
		switch msg.Type {
		case "message":
			return codex(kind, payload), ""
		case "agent_message":
			var parts []string
			for _, part := range msg.Content {
				if part.Type == "input_text" {
					parts = append(parts, part.Text)
				}
			}
			return []Item{{Kind: "user", Text: strings.Join(parts, "\n")}}, msg.Author
		}
	}
	return nil, ""
}
