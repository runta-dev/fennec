package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/controlplane"
	"fennec/internal/magpieweb"
	"fennec/internal/terminalstream"
	"fmt"
	"net"
	"regexp"
	"sync"
)

func installMagpiePanel(ctx context.Context, s *daemonServices, c *controlplane.Controller, settings *desktopSettings) {
	var mu sync.Mutex
	var panel *magpieweb.Local
	var owner uint64
	var runtime string
	context.AfterFunc(ctx, func() {
		mu.Lock()
		defer mu.Unlock()
		if panel != nil {
			panel.Close()
		}
	})
	c.Additional["magpie.panel"] = func(request context.Context, _ json.RawMessage) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		life, _, epoch, ok := s.account.Session()
		// FEN-902: this is the cloud computer's Magpie, which always runs,
		// so a Mac without Magpie can still add accounts in Providers.
		if !ok {
			return nil, fmt.Errorf("Sign in to Runta first")
		}
		s.mu.Lock()
		channel, current, id := s.channel, s.epoch, s.config.RuntimeID
		s.mu.Unlock()
		if channel == nil || epoch != current || id == "" {
			return nil, fmt.Errorf("Cloud computer is connecting")
		}
		valid := func() bool {
			s.mu.Lock()
			same := s.epoch == epoch && s.config.RuntimeID == id
			s.mu.Unlock()
			return same && life.Err() == nil
		}
		dial := func(ctx context.Context) (net.Conn, error) {
			if !valid() {
				return nil, fmt.Errorf("Magpie is unavailable")
			}
			transport, err := channel.get(ctx)
			if err != nil {
				return nil, err
			}
			if err = transport.Ready(ctx); err != nil {
				return nil, err
			}
			if !transport.Supports(terminalstream.CapabilityMagpieWeb) {
				return nil, fmt.Errorf("Cloud computer is updating")
			}
			return transport.DialSocket(ctx, terminalstream.SocketMagpieWeb, "")
		}
		// Confirm the web process is ready before opening the browser.
		conn, err := dial(request)
		if err != nil {
			return nil, err
		}
		conn.Close()
		if panel == nil || owner != epoch || runtime != id {
			if panel != nil {
				panel.Close()
			}
			panel = &magpieweb.Local{}
			owner = epoch
			runtime = id
		}
		link, err := panel.URL(life, dial, valid)
		if err != nil {
			return nil, err
		}
		return map[string]string{"url": link}, nil
	}
	providerPath := regexp.MustCompile(`^/api/(providers|plugin-signin(/prompt)?|signin(/[a-zA-Z0-9_-]+(/(callback|cancel))?)?|login/(switch|forget|on|off)|provider/(on|off|save|delete|show)|keys/(use|remove|add))$`)
	c.Additional["magpie.providers"] = func(request context.Context, raw json.RawMessage) (any, error) {
		var params struct {
			Method string          `json:"method"`
			Path   string          `json:"path"`
			Body   json.RawMessage `json:"body"`
		}
		if json.Unmarshal(raw, &params) != nil || !providerPath.MatchString(params.Path) || (params.Method != "GET" && params.Method != "POST") {
			return nil, fmt.Errorf("Unsupported provider operation")
		}
		if params.Path == "/api/signin/export" || params.Path == "/api/signin/import" || params.Path == "/api/signin/claude-token" {
			return nil, fmt.Errorf("Unsupported provider operation")
		}
		if !providerSaveAllowed(params.Path, params.Body) {
			return nil, fmt.Errorf("Unsupported provider operation")
		}
		s.mu.Lock()
		epoch, runtimeID := s.epoch, s.config.RuntimeID
		s.mu.Unlock()
		if _, err := c.Additional["magpie.panel"](request, nil); err != nil {
			return nil, err
		}
		mu.Lock()
		current := panel
		same := owner == epoch && runtime == runtimeID
		mu.Unlock()
		if !same || current == nil {
			return nil, fmt.Errorf("Provider account changed")
		}
		return current.Call(request, params.Method, params.Path, params.Body)
	}
}

// providerSaveAllowed keeps Menubar saves to adding a preset with its key.
// Magpie's save replaces every setting of an existing provider, which only
// its own editor sends whole.
func providerSaveAllowed(path string, body json.RawMessage) bool {
	if path != "/api/provider/save" {
		return true
	}
	var save struct {
		ID     string `json:"id"`
		Preset string `json:"preset"`
		New    bool   `json:"new"`
		From   string `json:"from"`
	}
	return json.Unmarshal(body, &save) == nil && save.New && save.From == "" && save.Preset != "" && save.ID == save.Preset
}
