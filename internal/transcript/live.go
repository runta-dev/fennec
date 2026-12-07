package transcript

import "encoding/json"

type LiveItem struct {
	ID       string
	State    string
	Delta    bool
	Item     *Item
	Complete bool
}

func Live(protocol string, line []byte) []LiveItem {
	var message struct {
		Type    string          `json:"type"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
		Message json.RawMessage `json:"message"`
		Event   json.RawMessage `json:"event"`
	}
	if json.Unmarshal(line, &message) != nil {
		return nil
	}
	result := []LiveItem{}
	add := func(items []Item) {
		for _, item := range items {
			result = append(result, LiveItem{Item: &item, State: "completed", Complete: item.Kind == "end"})
		}
	}
	switch protocol {
	case "claude":
		add(Parse(line, 0))
		if message.Type == "result" {
			var status struct {
				IsError bool `json:"is_error"`
			}
			json.Unmarshal(line, &status)
			reason := ""
			if status.IsError {
				reason = "error"
			}
			add([]Item{end(0, reason)})
		}
	case "pi":
		if message.Type == "message_end" {
			add(pi("message", message.Message))
		}
		if message.Type == "agent_end" {
			add([]Item{end(0, "")})
		}
	case "codex":
		var params struct {
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
			Item   struct {
				ID      string `json:"id"`
				Type    string `json:"type"`
				Text    string `json:"text"`
				Command string `json:"command"`
				Status  string `json:"status"`
			} `json:"item"`
			Turn struct {
				Status string `json:"status"`
			} `json:"turn"`
		}
		if json.Unmarshal(message.Params, &params) != nil {
			return nil
		}
		switch message.Method {
		case "item/agentMessage/delta", "item/reasoning/textDelta", "item/reasoning/summaryTextDelta":
			result = append(result, LiveItem{ID: params.ItemID, Delta: true, State: "in_progress", Item: &Item{Kind: "agent", Text: params.Delta}})
		case "item/started", "item/completed":
			state := "started"
			if message.Method == "item/completed" {
				state = "completed"
			}
			item := Item{Kind: "tool", Tool: "called", Text: params.Item.Type}
			switch params.Item.Type {
			case "agentMessage":
				item = Item{Kind: "agent", Text: params.Item.Text}
			case "commandExecution":
				item = step("ran", params.Item.Command)
			case "userMessage":
				return nil
			}
			result = append(result, LiveItem{ID: params.Item.ID, State: state, Item: &item})
		case "turn/completed":
			reason := ""
			if params.Turn.Status == "interrupted" {
				reason = "interrupted"
			}
			if params.Turn.Status == "failed" {
				reason = "error"
			}
			add([]Item{end(0, reason)})
		}
	case "acp":
		var params struct {
			Update struct {
				Kind    string          `json:"sessionUpdate"`
				ID      string          `json:"toolCallId"`
				Title   string          `json:"title"`
				Status  string          `json:"status"`
				Content json.RawMessage `json:"content"`
			} `json:"update"`
		}
		if message.Method != "session/update" || json.Unmarshal(message.Params, &params) != nil {
			return nil
		}
		update := params.Update
		switch update.Kind {
		case "agent_message_chunk", "agent_thought_chunk":
			var content struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(update.Content, &content) != nil {
				return nil
			}
			result = append(result, LiveItem{ID: update.Kind, State: "in_progress", Delta: true, Item: &Item{Kind: "agent", Text: content.Text}})
		case "tool_call", "tool_call_update":
			result = append(result, LiveItem{ID: update.ID, State: update.Status, Item: &Item{Kind: "tool", Tool: "called", Text: update.Title}})
		}
	case "zcode":
		var params struct {
			Type    string `json:"type"`
			Reason  string `json:"reason"`
			Payload struct {
				Kind       string `json:"kind"`
				Delta      string `json:"delta"`
				ToolCallID string `json:"toolCallId"`
				ToolName   string `json:"toolName"`
			} `json:"payload"`
		}
		if json.Unmarshal(message.Params, &params) != nil {
			return nil
		}
		if message.Method == "session/event" {
			switch params.Type {
			case "model_streaming":
				if params.Payload.Kind == "text_delta" || params.Payload.Kind == "reasoning_delta" {
					result = append(result, LiveItem{ID: params.Payload.Kind, Delta: true, State: "in_progress", Item: &Item{Kind: "agent", Text: params.Payload.Delta}})
				}
			case "tool_call_started", "tool_call_result", "tool_call_error":
				result = append(result, LiveItem{ID: params.Payload.ToolCallID, State: params.Type, Item: &Item{Kind: "tool", Tool: "called", Text: params.Payload.ToolName}})
			}
		}
		if message.Method == "state.updated" && (params.Reason == "prompt_completed" || params.Reason == "prompt_failed") {
			reason := ""
			if params.Reason == "prompt_failed" {
				reason = "error"
			}
			add([]Item{end(0, reason)})
		}
	}
	return result
}
