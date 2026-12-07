package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (child *process) turn(ctx context.Context, def definition, session string) error {
	child.sawMarker = false
	var request map[string]any
	switch def.Protocol {
	case "acp", "grok":
		request = map[string]any{"jsonrpc": "2.0", "method": "session/prompt", "params": map[string]any{"sessionId": session, "prompt": []any{map[string]string{"type": "text", "text": "Reply with the mock marker."}}}}
	case "codex":
		request = map[string]any{"method": "turn/start", "params": map[string]any{"threadId": session, "input": []any{map[string]string{"type": "text", "text": "Reply with the mock marker."}}}}
	case "zcode":
		if _, err := child.request(ctx, map[string]any{"method": "session/subscribe", "params": map[string]any{"sessionId": session, "deliveryKind": "desktop-continuous"}}); err != nil {
			return err
		}
		request = map[string]any{"method": "session/send", "params": map[string]any{"sessionId": session, "content": "Reply with the mock marker."}}
	case "pi":
		if _, err := child.request(ctx, map[string]any{"type": "set_model", "provider": "mock", "modelId": "fenbase-mock"}); err != nil {
			return err
		}
		request = map[string]any{"type": "prompt", "message": "Reply with the mock marker."}
	case "claude":
		if err := json.NewEncoder(child.input).Encode(map[string]any{"type": "user", "message": map[string]string{"role": "user", "content": "Reply with the mock marker."}}); err != nil {
			return err
		}
	}
	if request != nil {
		if _, err := child.request(ctx, request); err != nil {
			return err
		}
		if def.Protocol == "acp" || def.Protocol == "grok" {
			if !child.sawMarker {
				return errors.New("turn completed without mock output")
			}
			return nil
		}
	}
	timer := time.NewTimer(30 * time.Second)
	defer timer.Stop()
	var last string
	for {
		select {
		case response, open := <-child.replies:
			if !open {
				return errors.New("host closed during turn")
			}
			encoded, _ := json.Marshal(response)
			last = string(encoded)
			if strings.Contains(last, "FENBASE_MOCK_OK") {
				child.sawMarker = true
			}
			completed := response["method"] == "turn/completed" || response["type"] == "agent_end" || response["type"] == "result"
			if def.Protocol == "zcode" && strings.Contains(last, `"reason":"prompt_completed"`) {
				completed = true
			}
			if completed {
				if !child.sawMarker {
					return fmt.Errorf("turn has no mock output: %.1200s", last)
				}
				return nil
			}
		case <-timer.C:
			return fmt.Errorf("mock turn timeout; last event: %.1200s", last)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
