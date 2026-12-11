package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/browserterminal"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/fenbaselink"
	"fennec/internal/sessionid"
	"fennec/internal/setup"
	"fennec/internal/terminalstream"
	"net"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/creack/pty"
)

// fenbaseTerminal is one terminal a browser page can show: the attach command
// of a session on this Mac, or a terminal the Fenbase server runs.
type fenbaseTerminal interface {
	start(ctx context.Context, columns, rows int) error
	// read blocks for output; ended reports that no more will come.
	read(ctx context.Context) (data []byte, ended bool, err error)
	write(data []byte) error
	resize(columns, rows int) error
	close()
}

// fenbaseAttachTerminal runs `fen fenbase attach` on a pseudo-terminal, the
// same command the Menubar's own terminal view runs.
type fenbaseAttachTerminal struct {
	context string
	session string
	file    *os.File
	command *exec.Cmd
}

func (t *fenbaseAttachTerminal) start(ctx context.Context, columns, rows int) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	t.command = exec.CommandContext(ctx, executable, "fen", "fenbase", "attach", "--context", t.context, t.session)
	t.command.Env = append(os.Environ(), "TERM=xterm-256color")
	t.file, err = pty.StartWithSize(t.command, &pty.Winsize{Cols: uint16(columns), Rows: uint16(rows)})
	return err
}
func (t *fenbaseAttachTerminal) read(context.Context) ([]byte, bool, error) {
	buffer := make([]byte, terminalstream.Chunk)
	count, err := t.file.Read(buffer)
	if count > 0 {
		return buffer[:count], false, nil
	}
	return nil, err != nil, nil
}
func (t *fenbaseAttachTerminal) write(data []byte) error {
	_, err := t.file.Write(data)
	return err
}
func (t *fenbaseAttachTerminal) resize(columns, rows int) error {
	return pty.Setsize(t.file, &pty.Winsize{Cols: uint16(columns), Rows: uint16(rows)})
}
func (t *fenbaseAttachTerminal) close() {
	if t.file != nil {
		t.file.Close()
	}
	if t.command != nil && t.command.Process != nil {
		t.command.Process.Kill()
		t.command.Wait()
	}
}

// fenbaseServerTerminal follows a terminal on the Fenbase server with the
// terminal.read, terminal.write and terminal.resize operations.
type fenbaseServerTerminal struct {
	link  *fenbaselink.Link
	id    string
	after int64
}

func (t *fenbaseServerTerminal) start(ctx context.Context, columns, rows int) error {
	return t.resize(columns, rows)
}
func (t *fenbaseServerTerminal) read(ctx context.Context) ([]byte, bool, error) {
	var result struct {
		Data   []byte `json:"data"`
		Next   int64  `json:"next"`
		Exited bool   `json:"exited"`
	}
	callCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	if err := t.link.Call(callCtx, "terminal.read", "", map[string]any{"id": t.id, "after": t.after, "wait_ms": 15000}, &result); err != nil {
		return nil, false, err
	}
	t.after = result.Next
	return result.Data, result.Exited, nil
}
func (t *fenbaseServerTerminal) write(data []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return t.link.Call(ctx, "terminal.write", "", map[string]any{"id": t.id, "data": data}, nil)
}
func (t *fenbaseServerTerminal) resize(columns, rows int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return t.link.Call(ctx, "terminal.resize", "", map[string]any{"id": t.id, "cols": columns, "rows": rows}, nil)
}
func (t *fenbaseServerTerminal) close() {}

// serveFenbaseTerminal speaks the terminal stream's frames for one terminal,
// so the browser page and its flow control work as they do for a Fennec
// session: connect, receipt, data against credit, input, resize, exit.
func serveFenbaseTerminal(ctx context.Context, conn net.Conn, terminal fenbaseTerminal) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	decoder := json.NewDecoder(conn)
	var writing sync.Mutex
	encoder := json.NewEncoder(conn)
	send := func(frame terminalstream.Frame) error {
		writing.Lock()
		defer writing.Unlock()
		return encoder.Encode(frame)
	}
	var hello terminalstream.Frame
	if decoder.Decode(&hello) != nil || hello.Type != "connect" || hello.Columns < 1 || hello.Columns > 500 || hello.Rows < 1 || hello.Rows > 300 {
		return
	}
	if err := terminal.start(ctx, hello.Columns, hello.Rows); err != nil {
		send(terminalstream.Frame{Type: "error", ID: hello.ID, Message: "Unable to attach. Reconnect to try again."})
		return
	}
	defer terminal.close()
	if send(terminalstream.Frame{Type: "receipt", ID: hello.ID}) != nil {
		return
	}
	var credit sync.Mutex
	window := terminalstream.Window
	granted := make(chan struct{}, 1)
	go func() {
		defer cancel()
		for {
			var frame terminalstream.Frame
			if decoder.Decode(&frame) != nil {
				return
			}
			switch frame.Type {
			case "input":
				if len(frame.Data) == 0 || terminal.write(frame.Data) != nil {
					return
				}
				if send(terminalstream.Frame{Type: "input_credit", ID: hello.ID, Bytes: len(frame.Data)}) != nil {
					return
				}
			case "credit":
				credit.Lock()
				window = min(window+frame.Bytes, terminalstream.Window)
				credit.Unlock()
				select {
				case granted <- struct{}{}:
				default:
				}
			case "resize":
				terminal.resize(frame.Columns, frame.Rows)
			}
		}
	}()
	for {
		data, ended, err := terminal.read(ctx)
		for len(data) > 0 {
			chunk := data[:min(len(data), terminalstream.Chunk)]
			for {
				credit.Lock()
				ready := window >= len(chunk)
				if ready {
					window -= len(chunk)
				}
				credit.Unlock()
				if ready {
					break
				}
				select {
				case <-ctx.Done():
					return
				case <-granted:
				}
			}
			if send(terminalstream.Frame{Type: "data", ID: hello.ID, Data: chunk}) != nil {
				return
			}
			data = data[len(chunk):]
		}
		if err != nil {
			send(terminalstream.Frame{Type: "error", ID: hello.ID, Message: "Unable to attach. Reconnect to try again."})
			return
		}
		if ended {
			send(terminalstream.Frame{Type: "exit", ID: hello.ID})
			return
		}
		if ctx.Err() != nil {
			return
		}
	}
}

var fenbaseAgentIcons = map[string]string{"codex": "codex-color.svg", "codex-desktop": "codex-color.svg", "claude": "claudecode-color.svg", "pi": "pi.svg", "kimi": "kimi-color.svg", "opencode": "opencode.svg", "grok": "xai.svg", "cursor": "cursor.svg", "agy": "antigravity-color.svg", "zcode": "zcode-color.svg"}

// browserSession opens a Fenbase session, or an agent sign-in the server is
// running, in the browser page Fennec sessions use.
func (h *fenbaseControl) browserSession(server *browserterminal.Server, raw json.RawMessage) (any, bool, error) {
	var params controlplane.SessionParams
	if json.Unmarshal(raw, &params) != nil {
		return nil, false, nil
	}
	explicit, err := classifyExplicitSessionBackend(params.Backend, params.ExpectedRuntimeID)
	if err != nil {
		return nil, true, err
	}
	if !explicit {
		if _, owned := h.sessionOwner(params.SessionID); !owned {
			return nil, false, nil
		}
	}
	if !sessionid.Valid(params.SessionID) {
		return nil, true, &control.Fault{Code: "invalid_params", Message: "Invalid session"}
	}
	link, runtimeID, runCtx, ok := h.activeSessionLink()
	if !ok {
		return nil, true, &control.Fault{Code: "fenbase_not_connected", Message: "Connect to Fenbase first"}
	}
	if params.ExpectedRuntimeID != "" && params.ExpectedRuntimeID != runtimeID {
		return nil, true, &control.Fault{Code: "runtime_mismatch", Message: "Session runtime mismatch"}
	}
	name := link.Status().Context
	h.mu.Lock()
	agent, login := h.loginTerminals[runtimeID+"/"+params.SessionID]
	h.mu.Unlock()
	metadata := browserterminal.Metadata{Title: params.SessionID, Icon: "/icons/fennec.svg"}
	if login {
		metadata.Title = "Sign in"
	} else if listing, _, err := h.fetchSessions(runCtx, runCtx, link); err == nil {
		rows, _ := listing["terminals"].([]map[string]any)
		for _, row := range rows {
			if row["id"] == params.SessionID {
				agent, _ = row["agent"].(string)
				metadata.Title, _ = row["title"].(string)
			}
		}
	}
	if icon := fenbaseAgentIcons[agent]; icon != "" {
		metadata.Icon = "/icons/" + icon
	}
	url, err := server.URL(runCtx, params.SessionID, func(ctx context.Context) (net.Conn, string, error) {
		if h.current() != link {
			return nil, "", errors.New("service changed")
		}
		var terminal fenbaseTerminal = &fenbaseAttachTerminal{context: name, session: params.SessionID}
		if login {
			terminal = &fenbaseServerTerminal{link: link, id: params.SessionID}
		}
		client, service := net.Pipe()
		go serveFenbaseTerminal(ctx, service, terminal)
		return client, params.SessionID, nil
	}, func() browserterminal.Metadata { return metadata })
	if err != nil {
		return nil, true, err
	}
	return map[string]string{"url": url}, true, nil
}

// agentLogin signs an agent in to its own provider on the Fenbase server. The
// agent's sign-in runs there on a server terminal, which the browser page shows.
func (h *fenbaseControl) agentLogin(ctx context.Context, raw json.RawMessage, operation string) (any, error) {
	var request struct {
		Agent string `json:"agent"`
		ID    string `json:"session_id"`
	}
	if json.Unmarshal(raw, &request) != nil {
		return nil, &control.Fault{Code: "invalid_params", Message: "Choose an agent"}
	}
	plan := setup.NativeLogin{ID: request.ID, Agent: request.Agent}
	if err := plan.Validate(); err != nil {
		return nil, &control.Fault{Code: "invalid_params", Message: "Invalid login request"}
	}
	link, runtimeID, runCtx, ok := h.activeSessionLink()
	if !ok {
		return nil, &control.Fault{Code: "fenbase_not_connected", Message: "Connect to Fenbase first"}
	}
	callCtx, cancel := h.operationContext(ctx, runCtx, 45*time.Second)
	defer cancel()
	var result map[string]any
	// The login travels as the request's session: the client reserves session_id for it.
	if err := link.Call(callCtx, "agent.login."+operation, plan.ID, map[string]string{"agent": plan.Agent}, &result); err != nil {
		return nil, fenbaseFault("login_unconfirmed", err)
	}
	key := runtimeID + "/" + plan.ID
	h.mu.Lock()
	if h.loginTerminals == nil {
		h.loginTerminals = map[string]string{}
	}
	if operation == "start" {
		h.loginTerminals[key] = plan.Agent
		result["runtime_id"] = runtimeID
	} else if result["canceled"] == true || result["signed_in"] == true || result["running"] == false {
		delete(h.loginTerminals, key)
	}
	h.mu.Unlock()
	return result, nil
}
