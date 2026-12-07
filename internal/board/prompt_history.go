package board

import (
	"fmt"
	"log"
	"regexp"
	"strings"
)

var generatedThreadPrompt = regexp.MustCompile(`(?m)^Handle request ([A-Z][A-Z0-9]*-[0-9]+) in project [^\n]+\.\nProject instructions:`)

func promptHistory(request Request) Request {
	messages := make([]Message, 0, len(request.Messages))
	seen := map[string]bool{}
	for _, message := range request.Messages {
		body := strings.TrimSpace(message.Body)
		if message.InSession && (generatedThreadPrompt.MatchString(body) || body != "" && seen[body] && len(message.Attachments) == 0) {
			log.Printf("thread prompt %d: excluded mirrored duplicate or generated prompt message=%d", request.Number, message.ID)
			continue
		}
		messages = append(messages, message)
		seen[body] = true
	}
	request.Messages = messages
	return request
}

func agyFollowUpPrompt(project Project, request Request, command string) string {
	if len(request.Runs) < 2 {
		return ""
	}
	messages := ResumeRequestInput(request).Messages
	if len(messages) == 0 {
		return fmt.Sprintf("Continue this thread's pending request. [%s-%d · report back with: %s]\n", project.Key, request.Number, replyHint(project, request, command))
	}
	return SteerPrompt(project, request, messages, command)
}

func ResumeRequestInput(request Request) Request {
	if request.Agent != "agy" || len(request.Runs) < 2 {
		return request
	}
	current := request.Runs[len(request.Runs)-1]
	messages := []Message{}
	for _, message := range promptHistory(request).Messages {
		if message.Agent == "" && !message.InSession && message.ID > current.InputAfter {
			messages = append(messages, message)
		}
	}
	request.Messages, request.Origin = messages, nil
	return request
}
