package agentcmd

import (
	"errors"
	"regexp"
)

var conversationID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func ConversationID(id string) bool { return conversationID.MatchString(id) }

func ClaudeResume(id string) ([]string, error) {
	if !ConversationID(id) {
		return nil, errors.New("invalid native conversation identity")
	}
	return []string{"--resume", id}, nil
}

func SessionRequest(protocol, native string, params map[string]any) (string, map[string]any) {
	result := make(map[string]any, len(params)+1)
	for key, value := range params {
		result[key] = value
	}
	method, field, resume := "session/new", "sessionId", "session/load"
	switch protocol {
	case "codex":
		method, field, resume = "thread/start", "threadId", "thread/resume"
	case "zcode":
		method, resume = "session/create", "session/resume"
	}
	if native != "" {
		method, result[field] = resume, native
		if protocol == "zcode" {
			delete(result, "model")
			delete(result, "titleGenerationEnabled")
		}
	}
	return method, result
}
