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
	step     int
	work     string
}

// The scripted agent turn (FEN-1235): write a workspace file with the
// harness's own write tool, then use its own shell tool: a blocked command
// (python3) must come back with Fenbase's guidance, and plain ssh to a machine
// must run there. With FENBASE_BENCH_MACHINE_PROVIDER=runta the shell creates
// a Runta cloud computer with `fenbase machine new`, SSHes to it and releases
// it. Each model request that offers tools advances one step.
// The output marker is assembled on the machine so the command text itself
// never matches it.
const sshProofCommand = "printf FENBASE_SSH_OK > ssh-proof.txt; printf FENBASE_%s_OUTPUT SSH; echo; uname -srm; hostname"

func shellScript() string {
	if os.Getenv("FENBASE_BENCH_MACHINE_PROVIDER") == "runta" {
		return "fenbase machine new m1 && ssh m1 '" + sshProofCommand + "'; fenbase machine rm m1"
	}
	return "fenbase machine ls && ssh bench-machine '" + sshProofCommand + "'"
}

var shellToolNames = []string{"Bash", "bash", "Shell", "shell", "shell_command", "exec_command", "run_command", "run_terminal_cmd", "run_terminal_command", "run_shell_command", "execute_command", "run_in_terminal", "terminal", "Terminal"}

func (provider *mockProvider) nextStep(tools []any, body string) (string, string, string) {
	if strings.Contains(body, "FENBASE_SSH_OUTPUT") {
		provider.requests["step:ssh_output_seen"]++
	}
	if strings.Contains(body, "not available on this central machine") {
		provider.requests["step:blocked_guidance_seen"]++
	}
	type offered struct {
		name   string
		schema map[string]any
	}
	var list []offered
	for _, entry := range tools {
		tool, _ := entry.(map[string]any)
		if nested, ok := tool["function"].(map[string]any); ok {
			tool = nested
		}
		name, _ := tool["name"].(string)
		schema, _ := tool["parameters"].(map[string]any)
		if schema == nil {
			schema, _ = tool["input_schema"].(map[string]any)
		}
		if schema == nil {
			schema, _ = tool["inputSchema"].(map[string]any)
		}
		list = append(list, offered{name, schema})
	}
	shell := func(command string) (string, string, string, bool) {
		for _, candidate := range shellToolNames {
			for _, tool := range list {
				if tool.name != candidate {
					continue
				}
				properties, _ := tool.schema["properties"].(map[string]any)
				arguments := map[string]any{}
				for _, key := range []string{"command", "cmd", "CommandLine", "commandLine", "script"} {
					property, ok := properties[key].(map[string]any)
					if !ok {
						continue
					}
					if property["type"] == "array" {
						arguments[key] = []string{"bash", "-lc", command}
					} else {
						arguments[key] = command
					}
					break
				}
				required, _ := tool.schema["required"].([]any)
				for _, entry := range required {
					key, _ := entry.(string)
					if _, done := arguments[key]; done {
						continue
					}
					property, _ := properties[key].(map[string]any)
					lower := strings.ToLower(key)
					switch {
					case strings.Contains(lower, "cwd") || strings.Contains(lower, "dir"):
						arguments[key] = provider.work
					case property["type"] == "boolean":
						arguments[key] = true
					case property["type"] == "integer" || property["type"] == "number":
						arguments[key] = 60000
					default:
						arguments[key] = "fenbase mock step"
					}
				}
				data, _ := json.Marshal(arguments)
				return tool.name, "", string(data), true
			}
		}
		return "", "", "", false
	}
	if _, _, _, ok := shell(""); !ok {
		provider.requests["step:shell:unavailable"]++
		return "", "", ""
	}
	for provider.step < 3 {
		step := provider.step
		provider.step++
		switch step {
		case 0:
			for _, tool := range list {
				if !slicesContains([]string{"Write", "write", "write_file", "WriteFile", "write_to_file", "create_file"}, tool.name) {
					continue
				}
				properties, _ := tool.schema["properties"].(map[string]any)
				arguments := map[string]any{}
				for _, key := range []string{"file_path", "filePath", "path", "Path", "TargetFile", "absolute_path"} {
					if _, ok := properties[key]; ok {
						arguments[key] = filepath.Join(provider.work, "native-proof.txt")
						break
					}
				}
				for _, key := range []string{"content", "Content", "contents", "CodeContent", "file_text"} {
					if _, ok := properties[key]; ok {
						arguments[key] = "FENBASE_NATIVE_WRITE_OK"
						break
					}
				}
				data, _ := json.Marshal(arguments)
				provider.requests["step:native_write:"+tool.name]++
				return tool.name, "", string(data)
			}
			if name, namespace, arguments, ok := shell("printf FENBASE_NATIVE_WRITE_OK > native-proof.txt"); ok {
				provider.requests["step:shell_write"]++
				return name, namespace, arguments
			}
		case 1:
			if name, namespace, arguments, ok := shell("python3 -V"); ok {
				provider.requests["step:blocked_command"]++
				return name, namespace, arguments
			}
		case 2:
			if name, namespace, arguments, ok := shell(shellScript()); ok {
				provider.requests["step:ssh"]++
				return name, namespace, arguments
			}
		}
	}
	return "", "", ""
}

func slicesContains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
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
			http.NewResponseController(writer).SetReadDeadline(time.Now().Add(60 * time.Second))
			shell := func(command string, index int) []byte {
				args := append(field(1, []byte(command)), field(2, []byte(provider.work))...)
				args = append(args, 24)
				args = binary.AppendUvarint(args, 60000)
				args = append(args, field(4, []byte(fmt.Sprintf("call_shell_%d", index)))...)
				name := strings.Fields(command)[0]
				args = append(args, field(5, []byte(name))...)
				parsed := field(2, append(field(1, []byte(name)), field(3, []byte(command))...))
				args = append(args, field(8, parsed)...)
				return field(2, args)
			}
			write := append(field(1, []byte(filepath.Join(provider.work, "native-proof.txt"))), field(2, []byte("FENBASE_NATIVE_WRITE_OK"))...)
			write = append(write, field(3, []byte("call_write"))...)
			steps := [][]byte{field(3, write), shell("python3 -V", 1), shell(shellScript(), 2)}
			names := []string{"step:native_write:write_args", "step:blocked_command", "step:ssh"}
			for index, step := range steps {
				execution := append([]byte{8, byte(index + 1)}, field(15, []byte(fmt.Sprintf("exec_mock_%d", index)))...)
				execution = append(execution, step...)
				frame(0, field(2, execution))
				provider.mu.Lock()
				provider.requests[names[index]]++
				provider.mu.Unlock()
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
					provider.mu.Lock()
					if strings.Contains(string(data), "FENBASE_SSH_OUTPUT") {
						provider.requests["step:ssh_output_seen"]++
					}
					if strings.Contains(string(data), "not available on this central machine") {
						provider.requests["step:blocked_guidance_seen"]++
					}
					provider.mu.Unlock()
					if trace := os.Getenv("FENBASE_BENCH_TRACE"); trace != "" {
						os.WriteFile(filepath.Join(trace, fmt.Sprintf("cursor-exec-%d-%d.bin", index, time.Now().UnixNano())), data, 0600)
					}
					// An exec result (not a shell stream chunk) ends the step.
					inner := protoField(data, 2)
					if index == 0 && protoField(inner, 3) != nil || index > 0 && protoField(inner, 2) != nil {
						break
					}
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
	toolName, toolNamespace, arguments, callID := "", "", "", "call_mock"
	if os.Getenv("FENBASE_BENCH_TOOLS") == "1" {
		if trace := os.Getenv("FENBASE_BENCH_TRACE"); trace != "" && body["tools"] != nil {
			data, _ := json.Marshal(body["tools"])
			os.WriteFile(filepath.Join(trace, fmt.Sprintf("tools-%d.json", time.Now().UnixNano())), data, 0600)
			whole, _ := json.Marshal(body)
			os.WriteFile(filepath.Join(trace, fmt.Sprintf("request-%d.json", time.Now().UnixNano())), whole, 0600)
		}
		tools, _ := body["tools"].([]any)
		for _, entry := range tools {
			tool, _ := entry.(map[string]any)
			if nested, ok := tool["function"].(map[string]any); ok {
				tool = nested
			}
			name, _ := tool["name"].(string)
			provider.mu.Lock()
			provider.requests["tool:"+name]++
			provider.mu.Unlock()
		}
		if len(tools) > 0 {
			provider.mu.Lock()
			raw, _ := json.Marshal(body)
			toolName, toolNamespace, arguments = provider.nextStep(tools, string(raw))
			callID = fmt.Sprintf("call_mock_%d", provider.step)
			provider.mu.Unlock()
		}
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
			item = map[string]any{"id": "fc_" + callID, "type": "function_call", "call_id": callID, "name": toolName, "arguments": arguments, "status": "completed"}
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
			send("response.function_call_arguments.delta", map[string]any{"type": "response.function_call_arguments.delta", "item_id": "fc_" + callID, "output_index": 0, "delta": arguments})
			send("response.function_call_arguments.done", map[string]any{"type": "response.function_call_arguments.done", "item_id": "fc_" + callID, "output_index": 0, "arguments": arguments})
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
			tool := map[string]any{"index": 0, "id": callID, "type": "function", "function": map[string]string{"name": toolName, "arguments": arguments}}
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
			block := map[string]any{"type": "tool_use", "id": callID, "name": toolName, "input": args}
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
		model := os.Getenv("FENBASE_BENCH_CODEX_MODEL")
		if model == "" {
			model = "fenbase-mock"
		}
		err = write("config.toml", fmt.Sprintf("model = '%s'\nmodel_provider = 'mock'\n[model_providers.mock]\nname = 'Fenbase mock'\nbase_url = '%s/v1'\nwire_api = 'responses'\nrequires_openai_auth = false\n", model, endpoint))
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

// protoField returns the first length-delimited field number in a protobuf
// message, or nil.
func protoField(data []byte, number uint64) []byte {
	for len(data) > 0 {
		key, size := binary.Uvarint(data)
		if size <= 0 {
			return nil
		}
		data = data[size:]
		switch key & 7 {
		case 0:
			_, size = binary.Uvarint(data)
			if size <= 0 {
				return nil
			}
			data = data[size:]
		case 1:
			if len(data) < 8 {
				return nil
			}
			data = data[8:]
		case 5:
			if len(data) < 4 {
				return nil
			}
			data = data[4:]
		case 2:
			length, size := binary.Uvarint(data)
			if size <= 0 || uint64(len(data)-size) < length {
				return nil
			}
			value := data[size : size+int(length)]
			data = data[size+int(length):]
			if key>>3 == number {
				return value
			}
		default:
			return nil
		}
	}
	return nil
}
