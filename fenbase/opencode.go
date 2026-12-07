package fenbase

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"
)

func OpenCodeBridgeMain() bool {
	if len(os.Args) != 2 || os.Args[1] != "_opencode" {
		return false
	}
	var write sync.Mutex
	send := func(value any) { write.Lock(); defer write.Unlock(); json.NewEncoder(os.Stdout).Encode(value) }
	client := &http.Client{Timeout: 2 * time.Minute}
	call := func(ctx context.Context, method, path string, input, output any) error {
		var body io.Reader
		if input != nil {
			body = bytes.NewReader(payload(input))
		}
		request, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:29999"+path, body)
		if err != nil {
			return err
		}
		request.Header.Set("Content-Type", "application/json")
		request.SetBasicAuth("opencode", os.Getenv("OPENCODE_PASSWORD"))
		response, err := client.Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return fmt.Errorf("OpenCode HTTP %d", response.StatusCode)
		}
		if output != nil {
			return json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(output)
		}
		return nil
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		var message struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(scanner.Bytes(), &message) != nil || message.ID == nil {
			continue
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			var result any
			var err error
			session, _ := message.Params["sessionId"].(string)
			switch message.Method {
			case "initialize":
				result = map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true, "mcpCapabilities": map[string]bool{"http": true}}, "agentInfo": map[string]string{"name": "fenbase-opencode-http", "version": "1"}}
			case "session/new":
				var response struct {
					Data struct {
						ID string `json:"id"`
					} `json:"data"`
				}
				for attempt := 0; attempt < 50; attempt++ {
					err = call(ctx, "POST", "/api/session", map[string]any{"location": map[string]any{"directory": message.Params["cwd"]}}, &response)
					if err == nil || err.Error() != "OpenCode HTTP 503" {
						break
					}
					select {
					case <-ctx.Done():
						err = ctx.Err()
					case <-time.After(100 * time.Millisecond):
					}
					if ctx.Err() != nil {
						break
					}
				}
				result = map[string]string{"sessionId": response.Data.ID}
			case "session/load":
				err = call(ctx, "GET", "/api/session/"+url.PathEscape(session), nil, nil)
				result = map[string]string{"sessionId": session}
			case "session/prompt":
				var history struct {
					Data []struct {
						ID string `json:"id"`
					} `json:"data"`
				}
				if err = call(ctx, "GET", "/api/session/"+url.PathEscape(session)+"/message", nil, &history); err != nil {
					break
				}
				previous := map[string]bool{}
				for _, item := range history.Data {
					previous[item.ID] = true
				}
				text := ""
				if blocks, ok := message.Params["prompt"].([]any); ok {
					for _, block := range blocks {
						if value, ok := block.(map[string]any); ok {
							part, _ := value["text"].(string)
							text += part
						}
					}
				}
				err = call(ctx, "POST", "/api/session/"+url.PathEscape(session)+"/prompt", map[string]string{"text": text}, nil)
				if err != nil {
					break
				}
				finished := make(chan error, 1)
				go func() {
					finished <- call(ctx, "POST", "/api/experimental/session/"+url.PathEscape(session)+"/wait", map[string]any{}, nil)
				}()
				ticker := time.NewTicker(50 * time.Millisecond)
				defer ticker.Stop()
				seen := map[string]int{}
				poll := func() error {
					var response struct {
						Data []struct {
							ID      string `json:"id"`
							Type    string `json:"type"`
							Content []struct {
								Type string `json:"type"`
								Text string `json:"text"`
							} `json:"content"`
							Error json.RawMessage `json:"error"`
						} `json:"data"`
					}
					if failure := call(ctx, "GET", "/api/session/"+url.PathEscape(session)+"/message", nil, &response); failure != nil {
						return failure
					}
					for _, item := range response.Data {
						if item.Type != "assistant" || previous[item.ID] {
							continue
						}
						if len(item.Error) > 0 && string(item.Error) != "null" {
							return errors.New("OpenCode model turn failed: " + string(item.Error))
						}
						text := ""
						for _, part := range item.Content {
							if part.Type == "text" {
								text += part.Text
							}
						}
						if len(text) > seen[item.ID] {
							send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": session, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": text[seen[item.ID]:]}}}})
							seen[item.ID] = len(text)
						}
					}
					return nil
				}
			wait:
				for {
					select {
					case err = <-finished:
						if err == nil {
							err = poll()
						}
						break wait
					case <-ticker.C:
						if err = poll(); err != nil {
							break wait
						}
					case <-ctx.Done():
						err = ctx.Err()
						break wait
					}
				}
				result = map[string]string{"stopReason": "end_turn"}
			case "session/cancel":
				err = call(ctx, "POST", "/api/session/"+url.PathEscape(session)+"/interrupt", map[string]any{}, nil)
				result = map[string]any{}
			default:
				err = errors.New("unsupported OpenCode adapter method")
			}
			response := map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": result}
			if err != nil {
				delete(response, "result")
				response["error"] = map[string]any{"code": -32603, "message": err.Error()}
			}
			send(response)
		}()
	}
	return true
}
