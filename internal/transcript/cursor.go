package transcript

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Cursor CLI's messages come from its chat database through package
// cursorlog, one {"type":"cursor.message","message":{…}} line each. A message
// is {"role":"user"|"assistant","content":…}, content a string or blocks:
// text, reasoning, image, tool-call ({toolName, args or input}). Cursor wraps
// the person's words in <user_query> after context blocks (<user_info>, open
// files…); only the query is theirs. It records no end of a turn, but an
// assistant message that calls no tool is its last word: the turn ended.

var cursorQuery = regexp.MustCompile(`(?s)<user_query>\s*(.*?)\s*</user_query>`)

type cursorBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Image     string          `json:"image"`
	MimeType  string          `json:"mimeType"`
	MediaType string          `json:"mediaType"`
	ToolName  string          `json:"toolName"`
	Args      json.RawMessage `json:"args"`
	Input     json.RawMessage `json:"input"`
}

// cursorTools maps Cursor's tool names to the ones describe knows.
var cursorTools = map[string]string{
	"run_terminal_cmd": "bash", "run_terminal_command": "bash",
	"read_file": "read", "ls": "read", "list_dir": "read",
	"edit_file": "edit", "search_replace": "edit", "strreplace": "edit", "str_replace": "edit", "delete": "edit", "delete_file": "edit",
	"codebase_search": "search", "grep_search": "grep", "file_search": "glob", "web_search": "web_search",
}

func cursor(raw json.RawMessage) []Item {
	var message struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &message) != nil {
		return nil
	}
	var blocks []cursorBlock
	var text string
	if json.Unmarshal(message.Content, &text) == nil {
		blocks = []cursorBlock{{Type: "text", Text: text}}
	} else if json.Unmarshal(message.Content, &blocks) != nil {
		return nil
	}
	switch message.Role {
	case "user":
		var texts, images []string
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if match := cursorQuery.FindStringSubmatch(b.Text); match != nil {
					texts = append(texts, match[1])
				} else if !strings.HasPrefix(strings.TrimSpace(b.Text), "<") {
					texts = append(texts, b.Text) // context blocks alone are not the person's words
				}
			case "image":
				mime := b.MimeType
				if mime == "" {
					mime = b.MediaType
				}
				switch {
				case strings.HasPrefix(b.Image, "data:image/"):
					images = append(images, b.Image)
				case strings.HasPrefix(mime, "image/") && b.Image != "":
					images = append(images, "data:"+mime+";base64,"+b.Image)
				}
			}
		}
		return userItem(texts, images)
	case "assistant":
		var items []Item
		called := false
		for _, b := range blocks {
			switch b.Type {
			case "text":
				items = append(items, agentItem(b.Text)...)
			case "tool-call", "tool_use":
				called = true
				name := b.ToolName
				if mapped, ok := cursorTools[strings.ToLower(name)]; ok {
					name = mapped
				}
				args := b.Args
				if len(args) == 0 {
					args = b.Input
				}
				items = append(items, describe(name, cursorArgs(args))...)
			}
		}
		if !called && len(items) > 0 {
			items = append(items, end(0, ""))
		}
		return items
	}
	return nil
}

// cursorArgs gives describe the keys it reads: Cursor names a file
// target_file or path, a search query, a command command.
func cursorArgs(raw json.RawMessage) json.RawMessage {
	var input map[string]any
	if json.Unmarshal(raw, &input) != nil {
		var encoded string // arguments sent as a JSON string
		if json.Unmarshal(raw, &encoded) != nil || json.Unmarshal([]byte(encoded), &input) != nil {
			return raw
		}
	}
	for _, key := range []string{"target_file", "targetFile", "filePath"} {
		if value, ok := input[key].(string); ok && input["path"] == nil {
			input["path"] = value
		}
	}
	if value, ok := input["globPattern"].(string); ok && input["pattern"] == nil {
		input["pattern"] = value
	}
	data, err := json.Marshal(input)
	if err != nil {
		return raw
	}
	return data
}
