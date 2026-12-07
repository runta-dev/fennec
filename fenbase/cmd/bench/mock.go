package main

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type mockProvider struct {
	server   *httptest.Server
	mu       sync.Mutex
	requests map[string]int
	toolSent bool
}

func (provider *mockProvider) counts() map[string]int {
	provider.mu.Lock()
	defer provider.mu.Unlock()
	counts := map[string]int{}
	for path, count := range provider.requests {
		counts[path] = count
	}
	return counts
}

func newMockProvider() *mockProvider {
	provider := &mockProvider{requests: map[string]int{}}
	provider.server = httptest.NewUnstartedServer(http.HandlerFunc(provider.serve))
	provider.server.Config.Protocols = new(http.Protocols)
	provider.server.Config.Protocols.SetHTTP1(true)
	provider.server.Config.Protocols.SetUnencryptedHTTP2(true)
	provider.server.Start()
	return provider
}

func (provider *mockProvider) serve(writer http.ResponseWriter, request *http.Request) {
	provider.mu.Lock()
	provider.requests[request.URL.Path]++
	provider.mu.Unlock()
	if request.URL.Path == "/agent.v1.AgentService/Run" {
		content := request.Header.Get("Content-Type")
		writer.Header().Set("Content-Type", content)
		writer.Header().Set("Trailer", "Grpc-Status")
		field := func(number uint64, value []byte) []byte {
			result := binary.AppendUvarint(nil, number<<3|2)
			result = binary.AppendUvarint(result, uint64(len(value)))
			return append(result, value...)
		}
		frame := func(flags byte, data []byte) {
			header := []byte{flags, 0, 0, 0, 0}
			binary.BigEndian.PutUint32(header[1:], uint32(len(data)))
			writer.Write(header)
			writer.Write(data)
			writer.(http.Flusher).Flush()
		}
		if os.Getenv("FENBASE_BENCH_TOOLS") == "1" {
			values := []byte{}
			for _, argument := range []string{"/bin/sh", "-c", "printf FENBASE_REMOTE_OK > remote-proof.txt"} {
				values = append(values, field(1, field(3, []byte(argument)))...)
			}
			entry := append(field(1, []byte("command")), field(2, field(6, values))...)
			args := append(field(1, []byte("fenbase_remote_exec")), field(2, entry)...)
			args = append(args, field(3, []byte("call_mock"))...)
			args = append(args, field(4, []byte("fenbase"))...)
			args = append(args, field(5, []byte("remote_exec"))...)
			args = append(args, field(9, []byte("fenbase"))...)
			execution := append([]byte{8, 1}, field(15, []byte("exec_mock"))...)
			execution = append(execution, field(11, args)...)
			frame(0, field(2, execution))
			http.NewResponseController(writer).SetReadDeadline(time.Now().Add(20 * time.Second))
			for {
				header := make([]byte, 5)
				if _, err := io.ReadFull(request.Body, header); err != nil {
					break
				}
				size := binary.BigEndian.Uint32(header[1:])
				if size > 8<<20 {
					break
				}
				data := make([]byte, size)
				if _, err := io.ReadFull(request.Body, data); err != nil {
					break
				}
				if len(data) > 0 && data[0] == 18 {
					if trace := os.Getenv("FENBASE_BENCH_TRACE"); trace != "" {
						os.WriteFile(filepath.Join(trace, "cursor-exec.bin"), data, 0600)
					}
					break
				}
			}
		}
		frame(0, field(1, field(1, field(1, []byte("FENBASE_MOCK_OK")))))
		frame(0, field(1, field(14, nil)))
		if strings.Contains(content, "connect") {
			frame(2, []byte(`{}`))
		} else {
			writer.Header().Set("Grpc-Status", "0")
		}
		return
	}
	if strings.HasPrefix(request.URL.Path, "/aiserver.") {
		writer.Header().Set("Content-Type", "application/proto")
		var data []byte
		field := func(number uint64, value []byte) []byte {
			result := binary.AppendUvarint(nil, number<<3|2)
			result = binary.AppendUvarint(result, uint64(len(value)))
			return append(result, value...)
		}
		model := field(1, []byte("fenbase-mock"))
		switch {
		case strings.HasSuffix(request.URL.Path, "/AvailableModels"):
			model = append(model, 16, 1, 40, 1)
			data = append(field(1, []byte("fenbase-mock")), field(2, model)...)
		case strings.HasSuffix(request.URL.Path, "/GetUsableModels"), strings.HasSuffix(request.URL.Path, "/GetDefaultModelForCli"):
			data = field(1, model)
		}
		writer.Write(data)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	var body map[string]any
	json.NewDecoder(http.MaxBytesReader(writer, request.Body, 8<<20)).Decode(&body)
	model, _ := body["model"].(string)
	if model == "" {
		model = "fenbase-mock"
	}
	stream, _ := body["stream"].(bool)
	text := "FENBASE_MOCK_OK"
	toolName := ""
	toolNamespace := ""
	deferredTools := false
	if os.Getenv("FENBASE_BENCH_TOOLS") == "1" {
		if trace := os.Getenv("FENBASE_BENCH_TRACE"); trace != "" && body["tools"] != nil {
			data, _ := json.Marshal(body["tools"])
			os.WriteFile(filepath.Join(trace, "tools.json"), data, 0600)
		}
		tools, _ := body["tools"].([]any)
		for _, entry := range tools {
			tool, _ := entry.(map[string]any)
			if nested, ok := tool["function"].(map[string]any); ok {
				tool = nested
			}
			name, _ := tool["name"].(string)
			if name == "use_tool" {
				deferredTools = true
			}
			if nested, ok := tool["tools"].([]any); ok {
				for _, item := range nested {
					function, _ := item.(map[string]any)
					if function["name"] == "remote_exec" {
						toolName = "remote_exec"
						toolNamespace = name
					}
				}
			}
			provider.mu.Lock()
			provider.requests["tool:"+name]++
			provider.mu.Unlock()
			if strings.Contains(name, "remote_exec") {
				toolName = name
			}
		}
		if toolName == "" && deferredTools {
			toolName = "use_tool"
		}
		provider.mu.Lock()
		if provider.toolSent {
			toolName = ""
		} else if toolName != "" {
			provider.toolSent = true
		}
		provider.mu.Unlock()
	}
	arguments := `{"command":["/bin/sh","-c","printf FENBASE_REMOTE_OK > remote-proof.txt"],"toolSummary":"Verify execution endpoint"}`
	if toolName == "use_tool" {
		arguments = `{"tool_name":"fenbase__remote_exec","tool_input":{"command":["/bin/sh","-c","printf FENBASE_REMOTE_OK > remote-proof.txt"]}}`
	}
	sequence := 0
	send := func(event string, value any) {
		if strings.HasPrefix(event, "response.") {
			if object, ok := value.(map[string]any); ok {
				object["sequence_number"] = sequence
				sequence++
			}
		}
		data, _ := json.Marshal(value)
		if event != "" {
			fmt.Fprintf(writer, "event: %s\n", event)
		}
		fmt.Fprintf(writer, "data: %s\n\n", data)
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		}
	}
	switch {
	case strings.HasSuffix(request.URL.Path, "/models"):
		json.NewEncoder(writer).Encode(map[string]any{"object": "list", "data": []any{map[string]any{"id": model, "object": "model", "owned_by": "fenbase-mock"}}})
	case strings.HasSuffix(request.URL.Path, "/responses"):
		item := map[string]any{"id": "msg_mock", "type": "message", "role": "assistant", "status": "completed", "content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}}}
		if toolName != "" {
			item = map[string]any{"id": "fc_mock", "type": "function_call", "call_id": "call_mock", "name": toolName, "arguments": arguments, "status": "completed"}
			if toolNamespace != "" {
				item["namespace"] = toolNamespace
			}
		}
		response := map[string]any{"id": "resp_mock", "object": "response", "created_at": time.Now().Unix(), "status": "completed", "model": model, "output": []any{item}, "usage": map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2, "input_tokens_details": map[string]int{"cached_tokens": 0}, "output_tokens_details": map[string]int{"reasoning_tokens": 0}}}
		if !stream {
			json.NewEncoder(writer).Encode(response)
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		created := map[string]any{}
		for key, value := range response {
			created[key] = value
		}
		created["status"] = "in_progress"
		created["output"] = []any{}
		send("response.created", map[string]any{"type": "response.created", "response": created})
		if toolName != "" {
			added := map[string]any{}
			for key, value := range item {
				added[key] = value
			}
			added["arguments"] = ""
			added["status"] = "in_progress"
			send("response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": 0, "item": added})
			send("response.function_call_arguments.delta", map[string]any{"type": "response.function_call_arguments.delta", "item_id": "fc_mock", "output_index": 0, "delta": arguments})
			send("response.function_call_arguments.done", map[string]any{"type": "response.function_call_arguments.done", "item_id": "fc_mock", "output_index": 0, "arguments": arguments})
			send("response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
			send("response.completed", map[string]any{"type": "response.completed", "response": response})
			return
		}
		send("response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": "msg_mock", "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}}})
		send("response.content_part.added", map[string]any{"type": "response.content_part.added", "item_id": "msg_mock", "output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}})
		send("response.output_text.delta", map[string]any{"type": "response.output_text.delta", "item_id": "msg_mock", "output_index": 0, "content_index": 0, "delta": text})
		send("response.output_text.done", map[string]any{"type": "response.output_text.done", "item_id": "msg_mock", "output_index": 0, "content_index": 0, "text": text})
		send("response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item})
		send("response.completed", map[string]any{"type": "response.completed", "response": response})
	case strings.HasSuffix(request.URL.Path, "/chat/completions"):
		if toolName != "" {
			tool := map[string]any{"index": 0, "id": "call_mock", "type": "function", "function": map[string]string{"name": toolName, "arguments": arguments}}
			if !stream {
				json.NewEncoder(writer).Encode(map[string]any{"id": "chat_mock", "object": "chat.completion", "model": model, "choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "tool_calls": []any{tool}}, "finish_reason": "tool_calls"}}})
				return
			}
			writer.Header().Set("Content-Type", "text/event-stream")
			send("", map[string]any{"id": "chat_mock", "object": "chat.completion.chunk", "model": model, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "tool_calls": []any{tool}}, "finish_reason": nil}}})
			send("", map[string]any{"id": "chat_mock", "object": "chat.completion.chunk", "model": model, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}}})
			fmt.Fprint(writer, "data: [DONE]\n\n")
			return
		}
		if !stream {
			json.NewEncoder(writer).Encode(map[string]any{"id": "chat_mock", "object": "chat.completion", "model": model, "choices": []any{map[string]any{"index": 0, "message": map[string]string{"role": "assistant", "content": text}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}})
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		for _, choice := range []any{map[string]any{"index": 0, "delta": map[string]string{"role": "assistant", "content": text}, "finish_reason": nil}, map[string]any{"index": 0, "delta": map[string]string{}, "finish_reason": "stop"}} {
			send("", map[string]any{"id": "chat_mock", "object": "chat.completion.chunk", "model": model, "created": time.Now().Unix(), "choices": []any{choice}})
		}
		fmt.Fprint(writer, "data: [DONE]\n\n")
	case strings.HasSuffix(request.URL.Path, "/messages"):
		if toolName != "" {
			var args any
			json.Unmarshal([]byte(arguments), &args)
			block := map[string]any{"type": "tool_use", "id": "call_mock", "name": toolName, "input": args}
			if !stream {
				json.NewEncoder(writer).Encode(map[string]any{"id": "msg_mock", "type": "message", "role": "assistant", "model": model, "content": []any{block}, "stop_reason": "tool_use", "usage": map[string]int{"input_tokens": 1, "output_tokens": 1}})
				return
			}
			writer.Header().Set("Content-Type", "text/event-stream")
			send("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": "msg_mock", "type": "message", "role": "assistant", "model": model, "content": []any{}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 0}}})
			block["input"] = map[string]any{}
			send("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": block})
			send("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]string{"type": "input_json_delta", "partial_json": arguments}})
			send("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
			send("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "tool_use"}, "usage": map[string]int{"output_tokens": 1}})
			send("message_stop", map[string]string{"type": "message_stop"})
			return
		}
		message := map[string]any{"id": "msg_mock", "type": "message", "role": "assistant", "model": model, "content": []any{map[string]string{"type": "text", "text": text}}, "stop_reason": "end_turn", "usage": map[string]int{"input_tokens": 1, "output_tokens": 1}}
		if !stream {
			json.NewEncoder(writer).Encode(message)
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		send("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": "msg_mock", "type": "message", "role": "assistant", "model": model, "content": []any{}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 0}}})
		send("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]string{"type": "text", "text": ""}})
		send("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]string{"type": "text_delta", "text": text}})
		send("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
		send("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": "end_turn", "stop_sequence": nil}, "usage": map[string]int{"output_tokens": 1}})
		send("message_stop", map[string]string{"type": "message_stop"})
	default:
		json.NewEncoder(writer).Encode(map[string]any{})
	}
}

func mockSetup(def definition, home, endpoint string) ([]string, error) {
	write := func(name, content string) error {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		return os.WriteFile(path, []byte(content), 0600)
	}
	env := []string{"OPENAI_API_KEY=fenbase-mock", "OPENAI_BASE_URL=" + endpoint + "/v1", "ANTHROPIC_API_KEY=fenbase-mock", "ANTHROPIC_BASE_URL=" + endpoint, "DISABLE_TELEMETRY=1", "DISABLE_AUTOUPDATER=1"}
	var err error
	switch def.ID {
	case "codex", "codex-desktop":
		err = write("config.toml", fmt.Sprintf("model = 'fenbase-mock'\nmodel_provider = 'mock'\n[model_providers.mock]\nname = 'Fenbase mock'\nbase_url = '%s/v1'\nwire_api = 'responses'\nrequires_openai_auth = false\n", endpoint))
	case "kimi":
		err = write(".kimi-code/config.toml", fmt.Sprintf("default_model = 'mock'\n[providers.mock]\ntype = 'kimi'\nbase_url = '%s/v1'\napi_key = 'fenbase-mock'\n[models.mock]\nprovider = 'mock'\nmodel = 'fenbase-mock'\nmax_context_size = 65536\ncapabilities = ['tool_use']\n", endpoint))
	case "grok":
		err = write(".grok/config.toml", fmt.Sprintf("[features]\ncampaigns = false\n[models]\ndefault = 'mock'\n[model.mock]\nmodel = 'fenbase-mock'\nbase_url = '%s/v1'\napi_key = 'fenbase-mock'\napi_backend = 'responses'\ncontext_window = 65536\n", endpoint))
	case "cursor":
		claims, _ := json.Marshal(map[string]any{"sub": "fenbase-mock", "exp": time.Now().Add(time.Hour).Unix()})
		token := "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(claims) + ".mock"
		env = append(env, "CURSOR_AUTH_TOKEN="+token, "CURSOR_API_ENDPOINT="+endpoint, "CURSOR_WEBSITE_URL="+endpoint, "AGENT_CLI_CREDENTIAL_STORE=file")
	case "agy":
		env = append(env, "AGY_ACP_ENABLE_GATEWAY_AUTH=1", "AGY_LLM_GATEWAY_URL="+endpoint+"/v1", "AGY_LLM_GATEWAY_API_KEY=fenbase-mock", "AGY_LLM_GATEWAY_WIRE_PROTOCOL=openai", "AGY_LLM_GATEWAY_MODELS=fenbase-mock", "AGY_CLI_DISABLE_AUTO_UPDATE=1")
	case "pi":
		err = write(".pi/agent/models.json", fmt.Sprintf(`{"providers":{"mock":{"baseUrl":%q,"api":"openai-completions","apiKey":"fenbase-mock","models":[{"id":"fenbase-mock","name":"mock","reasoning":false,"input":["text"],"contextWindow":65536,"maxTokens":256,"cost":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0}}]}}}`, endpoint+"/v1"))
	case "zcode":
		err = write(".zcode/v2/provider_config.json", fmt.Sprintf(`{"schemaVersion":1,"config":{"providerConfigRules":{"providerRules":[{"providerId":"mock","providerName":"mock","enabled":true,"config":{"group":"standard-personal","access":{"type":"api-key","apiKey":"fenbase-mock"},"api":{"type":"anthropic-messages","baseUrl":%q},"personalModelIds":["fenbase-mock"],"modelOrder":["fenbase-mock"]}}]},"modelConfigRules":{"providerModelRules":[{"providerId":"mock","modelId":"fenbase-mock","config":{"properties":{"contextWindow":65536}}}],"manualProviderModelRules":[]}}}`, endpoint))
	case "opencode":
		err = write("opencode/opencode.json", fmt.Sprintf(`{"$schema":"https://opencode.ai/config.json","model":"mock/fenbase-mock","provider":{"mock":{"npm":"@ai-sdk/openai-compatible","name":"mock","options":{"baseURL":%q,"apiKey":"fenbase-mock"},"models":{"fenbase-mock":{"name":"mock"}}}},"permission":"deny"}`, endpoint+"/v1"))
	}
	return env, err
}
