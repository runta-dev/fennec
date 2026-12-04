package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

type pipeTransport struct {
	io.ReadCloser
	input io.WriteCloser
}

func (transport *pipeTransport) Write(data []byte) (int, error) { return transport.input.Write(data) }
func (transport *pipeTransport) Close() error {
	_ = transport.input.Close()
	return transport.ReadCloser.Close()
}

func startPipes(command *exec.Cmd, terminal *Terminal) (io.ReadWriteCloser, error) {
	input, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := command.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	command.Stderr = terminal
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, err
	}
	return &pipeTransport{ReadCloser: output, input: input}, nil
}

type protocolClient struct {
	config   Config
	writer   io.Writer
	terminal *Terminal
	exited   <-chan struct{}
	sequence int
	session  string
}

func (client *protocolClient) write(message any) error {
	data, err := json.Marshal(message)
	if err != nil {
		return err
	}
	_, err = client.writer.Write(append(data, '\n'))
	return err
}

func (client *protocolClient) request(method string, params any) (map[string]any, error) {
	client.sequence++
	id := fmt.Sprintf("bench-%d", client.sequence)
	offset := len(client.terminal.text())
	if err := client.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	return client.waitResponse(id, method, offset)
}

func (client *protocolClient) waitResponse(id, method string, offset int) (map[string]any, error) {
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range strings.Split(client.terminal.text()[offset:], "\n") {
			var response map[string]any
			if json.Unmarshal([]byte(line), &response) != nil || response["id"] != id {
				continue
			}
			if failure, exists := response["error"]; exists {
				return nil, fmt.Errorf("%s: %v", method, failure)
			}
			if result, exists := response["result"].(map[string]any); exists {
				return result, nil
			}
			return map[string]any{}, nil
		}
		select {
		case <-cancelled:
			return nil, fmt.Errorf("interrupted")
		case <-client.exited:
			return nil, fmt.Errorf("process exited during %s", method)
		case <-time.After(10 * time.Millisecond):
		}
	}
	return nil, fmt.Errorf("timeout during %s", method)
}

func (client *protocolClient) initialize() error {
	switch client.config.Protocol {
	case "claude-stream":
		if err := client.write(map[string]any{"type": "control_request", "request_id": "bench-init", "request": map[string]any{"subtype": "initialize", "hooks": map[string]any{}}}); err != nil {
			return err
		}
		return waitUntil(client.terminal, `"request_id"\s*:\s*"bench-init"`, 0, 90*time.Second, client.exited)
	case "pi-rpc":
		if err := client.write(map[string]any{"type": "get_state", "id": "bench-init"}); err != nil {
			return err
		}
		return waitUntil(client.terminal, `"type"\s*:\s*"response"`, 0, 90*time.Second, client.exited)
	case "pi-sdk":
		if _, err := client.sdkEval("globalThis.benchSdk = await import(" + jsString(client.config.SDKModule) + "); globalThis.benchSessions = []; return {};"); err != nil {
			return err
		}
		return client.newSession()
	case "codex-appserver":
		if _, err := client.request("initialize", map[string]any{"clientInfo": map[string]any{"name": "idle_benchmark", "version": "1"}, "capabilities": map[string]any{"experimentalApi": true}}); err != nil {
			return err
		}
		if err := client.write(map[string]any{"method": "initialized", "params": map[string]any{}}); err != nil {
			return err
		}
		return client.newSession()
	case "agy-acp":
		if _, err := client.request("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}, "clientInfo": map[string]any{"name": "idle_benchmark", "version": "1"}}); err != nil {
			return err
		}
		return client.newSession()
	}
	return fmt.Errorf("unknown protocol %q", client.config.Protocol)
}

func (client *protocolClient) newSession() error {
	switch client.config.Protocol {
	case "pi-sdk":
		result, err := client.sdkEval("const {session} = await benchSdk.createAgentSession({cwd:" + jsString(client.config.Directory) + ",sessionManager:benchSdk.SessionManager.inMemory()}); benchSessions.push(session); return {sessionId:String(benchSessions.length-1),model:session.model.provider+'/'+session.model.id};")
		if err != nil {
			return err
		}
		client.session, _ = result["sessionId"].(string)
		if client.config.Model != "" && result["model"] != client.config.Model {
			return fmt.Errorf("unexpected SDK model: %v", result["model"])
		}
	case "codex-appserver":
		result, err := client.request("thread/start", map[string]any{"cwd": client.config.Directory, "approvalPolicy": "never", "sandbox": "read-only"})
		if err != nil {
			return err
		}
		thread, valid := result["thread"].(map[string]any)
		if !valid {
			return fmt.Errorf("missing thread in thread/start response")
		}
		client.session, _ = thread["id"].(string)
	case "agy-acp":
		result, err := client.request("session/new", map[string]any{"cwd": client.config.Directory, "mcpServers": []any{}})
		if err != nil {
			return err
		}
		client.session, _ = result["sessionId"].(string)
		if client.config.Model != "" {
			if _, err := client.request("session/set_model", map[string]any{"sessionId": client.session, "modelId": client.config.Model}); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("protocol does not expose multiple live sessions")
	}
	if client.session == "" {
		return fmt.Errorf("missing session ID")
	}
	return nil
}

func (client *protocolClient) prompt() error {
	switch client.config.Protocol {
	case "pi-sdk":
		_, err := client.sdkEval("const session=benchSessions[" + jsString(client.session) + "]; await session.prompt(" + jsString(client.config.Prompt) + "); return {type:'sdk_result',text:session.getLastAssistantText()};")
		return err
	case "claude-stream":
		return client.write(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": client.config.Prompt}})
	case "pi-rpc":
		return client.write(map[string]any{"type": "prompt", "id": "bench-prompt", "message": client.config.Prompt})
	case "codex-appserver":
		_, err := client.request("turn/start", map[string]any{"threadId": client.session, "input": []any{map[string]any{"type": "text", "text": client.config.Prompt}}})
		return err
	case "agy-acp":
		return client.write(map[string]any{"jsonrpc": "2.0", "id": "bench-prompt", "method": "session/prompt", "params": map[string]any{"sessionId": client.session, "prompt": []any{map[string]any{"type": "text", "text": client.config.Prompt}}}})
	}
	return fmt.Errorf("unknown protocol")
}

func jsString(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func (client *protocolClient) sdkEval(body string) (map[string]any, error) {
	client.sequence++
	id := fmt.Sprintf("bench-%d", client.sequence)
	offset := len(client.terminal.text())
	expression := "(async()=>{try{const result=await(async()=>{" + body + "})();console.log('\\n'+JSON.stringify({id:" + jsString(id) + ",result}));}catch(error){console.log('\\n'+JSON.stringify({id:" + jsString(id) + ",error:String(error)}));}})()\n"
	if _, err := client.writer.Write([]byte(expression)); err != nil {
		return nil, err
	}
	return client.waitResponse(id, "Pi SDK", offset)
}

func (client *protocolClient) turn() (float64, error) {
	offset := len(client.terminal.text())
	started := time.Now()
	if client.config.Protocol == "" {
		_, _ = client.writer.Write([]byte(client.config.Prompt))
		time.Sleep(300 * time.Millisecond)
	}
	var err error
	if client.config.Protocol == "" {
		_, err = client.writer.Write([]byte("\r"))
	} else {
		err = client.prompt()
	}
	if err != nil {
		return 0, err
	}
	if err := waitUntil(client.terminal, client.config.Reply, offset, 180*time.Second, client.exited); err != nil {
		return 0, err
	}
	if client.config.Protocol == "" {
		match := regexp.MustCompile(client.config.Reply).FindStringIndex(client.terminal.text()[offset:])
		offset += match[1]
	}
	if err := waitUntil(client.terminal, client.config.Done, offset, 90*time.Second, client.exited); err != nil {
		return 0, err
	}
	return time.Since(started).Seconds(), nil
}
