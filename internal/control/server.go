package control

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/hookbridge"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// CodeServerBusy is returned when the control server's RPC concurrency budget
// for that request class is saturated; callers may safely retry.
const CodeServerBusy = "server_busy"

var (
	shortRPCSlots = 64
	longRPCSlots  = 128
)

func isLongControlRPC(method string, params json.RawMessage) bool {
	switch method {
	case "board.wait", "sessions.wait", "desktop.settings.watch",
		"hooks.execute", "wrapped.ask", "magpie.providers":
		return true
	case "board.call", "board.local.call", "board.agent.call":
		var req struct {
			Method string `json:"method"`
			Path   string `json:"path"`
		}
		if json.Unmarshal(params, &req) == nil && (req.Method == "" || req.Method == "GET") {
			return strings.Contains(req.Path, "/wait/") || strings.Contains(req.Path, "wait_ms=")
		}
	}
	return false
}

func Serve(ctx context.Context, path string, handlers map[string]Handler, ready func()) error {
	return ServeWithDrain(ctx, nil, path, handlers, ready)
}

// ServeWithDrain serves the control socket like Serve, and when draining is
// closed rejects newly arriving RPCs with CodeDaemonRestarting before running
// their handlers so clients can safely wait for the replacement daemon without
// duplicate execution.
func ServeWithDrain(ctx context.Context, draining <-chan struct{}, path string, handlers map[string]Handler, ready func()) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("absolute control socket required")
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("private control directory required")
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("control daemon already running")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("control path is not a socket")
		}
		connection, err := net.DialTimeout("unix", path, 200*time.Millisecond)
		if err == nil {
			connection.Close()
			return fmt.Errorf("control socket already active")
		}
		if !errors.Is(err, syscall.ECONNREFUSED) && !os.IsNotExist(err) {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	ClearRestarting(path)
	if ready != nil {
		ready()
	}
	shortCap := max(shortRPCSlots, 1)
	longCap := max(longRPCSlots, 1)
	shortSlots := make(chan struct{}, shortCap)
	longSlots := make(chan struct{}, longCap)
	acceptSlots := make(chan struct{}, shortCap+longCap+64)
	for {
		connection, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if !sameUser(connection) {
			connection.Close()
			continue
		}
		select {
		case acceptSlots <- struct{}{}:
		default:
			connection.Close()
			continue
		}
		go func() {
			defer func() { <-acceptSlots; connection.Close() }()
			closeOnStop := context.AfterFunc(ctx, func() { connection.Close() })
			defer closeOnStop()
			connection.SetReadDeadline(time.Now().Add(5 * time.Second))
			var request Request
			decoder := json.NewDecoder(io.LimitReader(connection, 1<<20))
			if decoder.Decode(&request) != nil {
				return
			}
			response := Response{Version: Version, ID: request.ID}
			switch {
			case request.Version != Version:
				response.Error = &Fault{Code: "version_mismatch", Message: "client and daemon protocol versions differ"}
			case request.ID == "" || len(request.ID) > 64:
				response.Error = &Fault{Code: "invalid_request", Message: "request identity required"}
			case isChannelClosed(draining) && request.Method != "daemon.ping":
				response.Error = &Fault{Code: CodeDaemonRestarting, Message: "Fennec daemon is restarting", Retryable: true}
			case handlers[request.Method] == nil:
				response.Error = &Fault{Code: "method_not_found", Message: "unsupported control operation"}
			default:
				pool := shortSlots
				if isLongControlRPC(request.Method, request.Params) {
					pool = longSlots
				}
				select {
				case pool <- struct{}{}:
					defer func() { <-pool }()
					budget := 30 * time.Second
					switch request.Method {
					case "board.call", "board.local.call", "board.agent.call":
						budget = boardBudget(request.Params)
					case "hooks.execute":
						budget = hookbridge.MaxCallDuration
					case "wrapped.ask":
						// Sync ask can run up to three agent calls; SafetyCap matches the desktop ceiling.
						budget = 15 * time.Minute
					case "takeover.set":
						// Confirm on a new cloud computer installs the agent, imports
						// its sign-in and waits for its models; the app waits 60s.
						// At 30s it was cut off mid-wait (FEN-1285).
						budget = 55 * time.Second
					case "magpie.providers":
						// A provider call waits on the cloud Magpie for up to 60s
						// (magpieweb.Local.Call); the app waits 65s for the answer.
						budget = 65 * time.Second
					}
					operation, cancel := context.WithTimeout(ctx, budget)
					if request.Method == "hooks.execute" {
						connection.SetReadDeadline(time.Time{})
						go func() { var extra any; _ = decoder.Decode(&extra); cancel() }()
					}
					result, err := handlers[request.Method](operation, request.Params)
					cancel()
					if err != nil {
						var fault *Fault
						if errors.As(err, &fault) {
							response.Error = fault
						} else {
							response.Error = &Fault{Code: "internal", Message: "control operation failed"}
						}
					} else {
						response.Result, err = json.Marshal(result)
						if err != nil {
							response.Error = &Fault{Code: "internal", Message: "control response encoding failed"}
						}
					}
				default:
					response.Error = &Fault{
						Code:      CodeServerBusy,
						Message:   "Fennec daemon is busy; try again",
						Retryable: true,
					}
				}
			}
			connection.SetWriteDeadline(time.Now().Add(5 * time.Second))
			json.NewEncoder(connection).Encode(response)
		}()
	}
}

func isChannelClosed(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// Board reads of a large thread outlast the 30s default, so a board call may
// ask for longer with timeout_ms (the CLI sends its remaining deadline). A
// missing or non-positive value, as from an old client, gets the default.
const (
	BoardDefaultTimeout = 60 * time.Second
	BoardMaxTimeout     = 10 * time.Minute
)

func boardBudget(params json.RawMessage) time.Duration {
	var request struct {
		TimeoutMS int64 `json:"timeout_ms"`
	}
	if json.Unmarshal(params, &request) != nil || request.TimeoutMS <= 0 {
		return BoardDefaultTimeout
	}
	if request.TimeoutMS >= BoardMaxTimeout.Milliseconds() {
		return BoardMaxTimeout
	}
	return time.Duration(request.TimeoutMS) * time.Millisecond
}
