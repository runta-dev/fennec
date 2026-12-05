package transcript

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

// Cursor CLI appends {"role":"user"|"assistant","message":{"content":[…]}}
// lines, with no "type": blocks are text and tool_use ({name, input}); tool
// results are not logged. {"type":"turn_ended","status":…} ends a turn:
// success, error or aborted. Cursor wraps the person's words in <user_query>
// after context blocks (<timestamp>, <image_files>, …); only the query is
// theirs, and the timestamp says when they sent it.

var (
	cursorQuery = regexp.MustCompile(`(?s)<user_query>\s*(.*?)\s*</user_query>`)
	cursorSent  = regexp.MustCompile(`<timestamp>([^<]+?) \(UTC([+-]\d{1,2})(?::(\d{2}))?\)</timestamp>`)
)

// cursorTools maps Cursor's tool names and inputs to what describe reads.
var cursorTools = map[string]string{
	"strreplace": "edit", "readfile": "read",
	"semanticsearch": "search", "codebasesearch": "search", "deletefile": "edit", "delete": "edit",
}

type cursorBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func cursorLine(kind string, record map[string]json.RawMessage) []Item {
	if kind == "turn_ended" {
		var status string
		json.Unmarshal(record["status"], &status)
		switch status {
		case "aborted":
			return []Item{end(0, "interrupted")}
		case "error":
			return []Item{end(0, "error")}
		}
		return []Item{end(0, "")}
	}
	var role string
	var message struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(record["role"], &role) != nil || json.Unmarshal(record["message"], &message) != nil {
		return nil
	}
	var blocks []cursorBlock
	var text string
	if json.Unmarshal(message.Content, &text) == nil {
		blocks = []cursorBlock{{Type: "text", Text: text}}
	} else if json.Unmarshal(message.Content, &blocks) != nil {
		return nil
	}
	switch role {
	case "user":
		var texts []string
		var sent int64
		for _, b := range blocks {
			if b.Type != "text" {
				continue
			}
			if match := cursorSent.FindStringSubmatch(b.Text); match != nil && sent == 0 {
				sent = cursorTime(match)
			}
			if match := cursorQuery.FindStringSubmatch(b.Text); match != nil {
				texts = append(texts, match[1])
			} else if !strings.HasPrefix(strings.TrimSpace(b.Text), "<") {
				texts = append(texts, b.Text) // context blocks alone are not the person's words
			}
		}
		items := userItem(texts, nil)
		for i := range items {
			items[i].Time = sent
		}
		return items
	case "assistant":
		var items []Item
		for _, b := range blocks {
			switch b.Type {
			case "text":
				items = append(items, agentItem(b.Text)...)
			case "tool_use":
				items = append(items, cursorTool(b.Name, b.Input)...)
			}
		}
		return items
	}
	return nil
}

// cursorTool reads a Cursor tool call as describe's steps.
func cursorTool(name string, raw json.RawMessage) []Item {
	var input map[string]any
	json.Unmarshal(raw, &input)
	text := func(key string) string { value, _ := input[key].(string); return value }
	switch strings.ToLower(name) {
	case "calldynamictool":
		if tool := text("toolName"); tool != "" {
			return []Item{step("called", tool)}
		}
	case "getdynamictools", "askquestion":
		return nil
	case "glob":
		return []Item{step("searched", text("glob_pattern"))}
	case "websearch":
		return []Item{step("searched", text("search_term"))}
	case "awaitshell":
		return []Item{step("waited", "for a running command")}
	}
	if mapped, ok := cursorTools[strings.ToLower(name)]; ok {
		name = mapped
	}
	return describe(name, raw)
}

// cursorTime reads Cursor's "Thursday, Dec 3, 2026, 9:54 AM" and its UTC
// offset as Unix milliseconds; 0 when it can't.
func cursorTime(match []string) int64 {
	hours := 0
	for _, c := range strings.TrimLeft(match[2], "+-") {
		hours = hours*10 + int(c-'0')
	}
	minutes := 0
	for _, c := range match[3] {
		minutes = minutes*10 + int(c-'0')
	}
	offset := hours*3600 + minutes*60
	if strings.HasPrefix(match[2], "-") {
		offset = -offset
	}
	when, err := time.ParseInLocation("Monday, Jan 2, 2006, 3:04 PM", match[1], time.FixedZone("", offset))
	if err != nil {
		return 0
	}
	return when.UnixMilli()
}
