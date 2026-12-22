package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/cloudops"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/launcher"
	"fennec/internal/pasteimage"
	r "fennec/internal/runtime"
	"fennec/internal/sessionid"
	"fennec/internal/subscriptions"
	"fennec/internal/telemetry"
)

var cloudChannelWait = 15 * time.Second

func (s *daemonServices) signedIn() bool {
	if s.account == nil {
		return true
	}
	_, _, _, ok := s.account.Session()
	return ok
}

// awaitChannel returns once the daemon has a cloud channel, or after wait,
// when ctx ends, or at once when nobody is signed in.
func (s *daemonServices) awaitChannel(ctx context.Context, wait time.Duration) bool {
	if !s.signedIn() {
		return false
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		s.mu.Lock()
		if s.channel != nil {
			s.mu.Unlock()
			return true
		}
		if s.channelSet == nil {
			s.channelSet = make(chan struct{})
		}
		set := s.channelSet
		s.mu.Unlock()
		select {
		case <-set:
		case <-ctx.Done():
			return false
		case <-timer.C:
			return false
		}
	}
}

// channelSetLocked wakes the calls waiting in awaitChannel. Hold s.mu.
func (s *daemonServices) channelSetLocked() {
	if s.channelSet != nil {
		close(s.channelSet)
		s.channelSet = nil
	}
}

// retryCloudNow skips the rest of the cloud reconnect backoff for one
// attempt, because the person is waiting on it (FEN-1132).
func (s *daemonServices) retryCloudNow() {
	s.mu.Lock()
	channel := s.channel
	s.mu.Unlock()
	if channel == nil {
		return
	}
	channel.recover()
	if channel.shared != nil {
		channel.shared.Recover()
	}
}

func installSessionActions(s *daemonServices, c *controlplane.Controller) {
	for method, kind := range map[string]string{"sessions.agents": "cloud_agents", "usage.get": "usage", "usage.reset": "usage_reset"} {
		c.Additional[method] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			op := cloudops.Operation{Kind: kind}
			if kind == "usage_reset" {
				var reset subscriptions.UsageResetRequest
				if json.Unmarshal(raw, &reset) != nil {
					return nil, subscriptions.ErrInvalid
				}
				op.UsageReset = &reset
				if err := op.Validate(); err != nil {
					return nil, err
				}
			}
			if !s.awaitChannel(ctx, cloudChannelWait) {
				return nil, &control.Fault{Code: "not_ready", Message: "Cloud computer unavailable", Retryable: true}
			}
			s.mu.Lock()
			channel := s.channel
			s.mu.Unlock()
			if channel == nil {
				return nil, &control.Fault{Code: "not_ready", Message: "Cloud computer unavailable", Retryable: true}
			}
			transport, err := channel.get(ctx)
			if err != nil {
				return nil, err
			}
			result, err := transport.Operate(ctx, op)
			if err != nil {
				return nil, err
			}
			return json.RawMessage(result), nil
		}
	}
	imageImports := make(chan struct{}, 2)
	c.Additional["clipboard.image.compress"] = func(ctx context.Context, raw json.RawMessage) (any, error) {
		select {
		case imageImports <- struct{}{}:
			defer func() { <-imageImports }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		var params struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(raw, &params) != nil || !filepath.IsAbs(params.Path) {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid image path"}
		}
		path, err := pasteimage.File(params.Path)
		return map[string]string{"path": path}, err
	}
	c.Additional["account.organizations"] = func(ctx context.Context, _ json.RawMessage) (any, error) {
		return s.account.Organizations(ctx)
	}
	// sessions.local_folder gives the desktop window the working directory
	// for an agent session it starts on this Mac ("" keeps the home folder).
	c.Additional["sessions.local_folder"] = func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params struct {
			Agent string `json:"agent"`
			Name  string `json:"name"`
		}
		if json.Unmarshal(raw, &params) != nil {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid session"}
		}
		dir, err := desktopLocalFolder(ctx, s.home, params.Agent, params.Name)
		if err != nil {
			return nil, &control.Fault{Code: "invalid_params", Message: "The session folder could not be prepared"}
		}
		return map[string]string{"directory": dir}, nil
	}
	c.Additional["sessions.start"] = func(ctx context.Context, raw json.RawMessage) (_ any, resultErr error) {
		var params struct {
			Backend           string `json:"backend"`
			ExpectedRuntimeID string `json:"expected_runtime_id"`
			Agent             string `json:"agent"`
			Model             string `json:"model"`
			Message           string `json:"message"`
		}
		if json.Unmarshal(raw, &params) != nil {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid session"}
		}
		if params.Backend != "" && params.Backend != "runta" {
			return nil, &control.Fault{Code: "invalid_params", Message: "Unknown session backend"}
		}
		if params.Agent != launcher.ShellAgent {
			done := telemetry.BeginOnboarding("session_request", params.Agent)
			defer func() { done(resultErr) }()
		}
		// FEN-749: "shell" is a plain terminal on the cloud computer, with
		// no model or message.
		shell := params.Agent == launcher.ShellAgent
		if shell && (params.Model != "" || strings.TrimSpace(params.Message) != "") {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid session"}
		}
		if (!launcher.Supported[params.Agent] && !shell) || len(params.Message) > 16000 || len(params.Model) > 80 || strings.ContainsAny(params.Model, "\x00\r\n") {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid session"}
		}
		if err := c.EnsureStartedForLaunch(ctx); err != nil {
			return nil, err
		}
		if params.ExpectedRuntimeID != "" {
			s.mu.Lock()
			current := s.config.RuntimeID
			s.mu.Unlock()
			if params.ExpectedRuntimeID != current {
				return nil, &control.Fault{Code: "runtime_mismatch", Message: "The cloud computer changed"}
			}
		}
		id, err := sessionid.Allocate(s.home)
		if err != nil {
			return nil, err
		}
		var arguments []string
		if params.Model != "" && (params.Agent == "codex" || params.Agent == "claude") {
			arguments = append(arguments, "--model", params.Model)
		}
		if params.Message != "" {
			arguments = append(arguments, "--", params.Message)
		}
		if err = s.launchSession(ctx, id, params.Agent, arguments); err != nil {
			return nil, &control.Fault{Code: "launch_failed", Message: "The session could not start", Retryable: true}
		}
		return map[string]string{"session_id": id}, nil
	}
}

// launch starts the agent on the cloud computer with no Mac folder, as a
// session started from the iPhone does, and records its receipt so the
// session appears in Fennec and `fen attach` reaches it.
func (s *daemonServices) launchSession(ctx context.Context, id, agent string, arguments []string) error {
	s.mu.Lock()
	channel := s.channel
	config := s.config
	s.mu.Unlock()
	if channel == nil {
		return fmt.Errorf("not connected")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	transport, err := channel.get(ctx)
	if err != nil {
		return err
	}
	raw, err := transport.Operate(ctx, cloudops.Operation{Kind: "launch", Launch: &r.LocalLaunch{ID: id, Agent: agent, LocalDirectory: "/", Device: config.Device, Arguments: arguments}})
	if err != nil {
		return err
	}
	var terminal r.LocalTerminal
	if json.Unmarshal(raw, &terminal) != nil || terminal.ID != id || terminal.Address == "" {
		return fmt.Errorf("invalid launch receipt")
	}
	receipt := launcher.LaunchReceipt{RuntimeID: config.RuntimeID, SessionID: id, Agent: agent, Address: terminal.Address}
	if err = launcher.SaveReceipt(filepath.Join(s.home, ".config/fennec/launches"), receipt); err != nil {
		return err
	}
	channel.cachedListing(true)
	return nil
}
