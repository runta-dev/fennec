package owner

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"fennec/internal/board"
)

type ToolResultStatistic struct {
	Calls     int     `json:"calls"`
	Bytes     int     `json:"bytes"`
	Tokens    float64 `json:"estimated_tokens"`
	MaxTokens float64 `json:"max_estimated_tokens"`
}

func (stat *ToolResultStatistic) Add(text string) {
	tokens := estimatedTextTokens(text)
	stat.Calls++
	stat.Bytes += len(text)
	stat.Tokens += tokens
	stat.MaxTokens = max(stat.MaxTokens, tokens)
}

func wakeType(message board.MainMessage) string {
	if message.Wake != nil {
		switch message.Wake.Ingestion {
		case board.AgendaName:
			return "work_session"
		case board.DemandReviewName:
			return "demand_review"
		case "watcher-review":
			return "routine_review"
		case "agenda-align":
			return "agenda_alignment"
		default:
			return "routine"
		}
	}
	if message.Event != nil {
		return "thread_event"
	}
	if !message.Agent && !message.System {
		return "human"
	}
	return "other"
}

func (record *usageRecord) addWakes(messages []board.MainMessage) {
	for _, message := range messages {
		kind := wakeType(message)
		if !slices.Contains(record.WakeTypes, kind) {
			record.WakeTypes = append(record.WakeTypes, kind)
		}
		record.MessageIDs = append(record.MessageIDs, message.ID)
	}
	slices.Sort(record.WakeTypes)
}

func estimatedTextTokens(text string) float64 {
	var ascii, other int
	for _, char := range text {
		if char < 128 {
			ascii++
		} else {
			other++
		}
	}
	return float64(ascii)/3.7 + float64(other)
}

var schemaTokens = sync.OnceValue(func() float64 {
	data, _ := json.Marshal(ownerTools)
	return estimatedTextTokens(string(data))
})

func promptComponents(messages []chatMessage) map[string]float64 {
	parts := map[string]float64{"tool_schemas": schemaTokens()}
	for _, message := range messages {
		text, ok := message.Content.(string)
		if !ok {
			if blocks, ok := message.Content.([]map[string]any); ok {
				for _, block := range blocks {
					if value, ok := block["text"].(string); ok {
						text += value
					}
				}
			}
		}
		category := "turn_and_other"
		switch message.Role {
		case "system":
			category = "system"
		case "tool":
			category = "tool_results"
		case "assistant":
			category = "assistant_history"
		}
		for _, line := range strings.SplitAfter(text, "\n") {
			if message.Role == "user" {
				switch {
				case strings.HasPrefix(line, "# The person's taste"):
					category = "agenda_taste"
				case strings.HasPrefix(line, "# Earlier in the project's channel"), strings.HasPrefix(line, "# Also posted in the channel since"):
					category = "channel_history"
				case strings.HasPrefix(line, "# The project right now"), strings.HasPrefix(line, "# Board changes since your last turn"):
					category = "board"
				case strings.HasPrefix(line, "# New messages"), strings.HasPrefix(line, "# Threads that just finished"), strings.HasPrefix(line, "# Ingestion findings"), strings.HasPrefix(line, "# Next turn"), strings.HasPrefix(line, "# Replies already saved"), strings.HasPrefix(line, "# What the threads"), strings.HasPrefix(line, "# List every thread"):
					category = "turn_and_other"
				}
			}
			parts[category] += estimatedTextTokens(line)
		}
		if len(message.ToolCalls) > 0 {
			data, _ := json.Marshal(message.ToolCalls)
			parts["assistant_history"] += estimatedTextTokens(string(data))
		}
	}
	return parts
}
