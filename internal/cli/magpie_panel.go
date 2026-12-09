package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/cloudops"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/magpieweb"
	"fennec/internal/setup"
	"fennec/internal/terminalstream"
	"fmt"
	"log"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"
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
	providers := func(request context.Context, raw json.RawMessage) (any, error) {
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
		if params.Method == "POST" && params.Path == "/api/provider/delete" {
			return removeProviderFromCloud(request, s, c, current, epoch, params.Body)
		}
		result, err := current.Call(request, params.Method, params.Path, params.Body)
		if err != nil {
			return nil, err
		}
		if params.Method == "GET" && params.Path == "/api/providers" {
			go refreshCloudModelCatalog(context.Background(), s, c, result)
		} else if shouldRefreshCatalogAfterProviderCall(params.Method, params.Path, result) {
			refreshCtx, cancel := context.WithTimeout(request, 3*time.Second)
			refreshCloudModelCatalog(refreshCtx, s, c, nil)
			cancel()
		}
		return result, nil
	}
	s.mu.Lock()
	s.listNewAccounts = func(request context.Context) {
		if _, err := c.Additional["magpie.panel"](request, nil); err != nil {
			return
		}
		s.mu.Lock()
		epoch, runtimeID := s.epoch, s.config.RuntimeID
		s.mu.Unlock()
		mu.Lock()
		current, same := panel, owner == epoch && runtime == runtimeID
		mu.Unlock()
		if !same || current == nil {
			return
		}
		started := time.Now()
		result, err := listNewAccountModels(request, current.Call)
		log.Printf("provider import: listed new accounts ms=%d err=%v", time.Since(started).Milliseconds(), err)
		if err == nil {
			refreshCloudModelCatalog(request, s, c, result)
		}
	}
	s.mu.Unlock()
	c.Additional["magpie.providers"] = func(request context.Context, raw json.RawMessage) (any, error) {
		result, err := providers(request, raw)
		if err != nil {
			return nil, providerFault(err)
		}
		return result, nil
	}
}

// listNewAccountModels has Magpie fetch the model list of each account it
// has none for yet, and answers its providers with them (FEN-1264). The
// gateway's Magpie fetches a new account's list once a minute, and until
// then a Codex signed in again after Remove provider offered no model for
// about a minute; ?wait fetches it now (8 s at most), into the catalog the
// gateway reads.
func listNewAccountModels(ctx context.Context, call magpieCall) (json.RawMessage, error) {
	return call(ctx, "GET", "/api/providers?wait=1", nil)
}

// removeProviderFromCloud is Providers' "Remove provider" (FEN-1264). Magpie
// only hides an account provider (Codex, Claude Code, a plugin's sign-in) and
// keeps its sign-ins, so importing it later wrote sign-ins into a hidden
// provider with no models. Here removing deletes: each sign-in is signed out
// through Magpie, Magpie removes the provider (moving agents off its models),
// and the cloud then deletes every credential of it and its agent, with the
// hidden state, while the Mac stops copying it until a new import.
func removeProviderFromCloud(request context.Context, s *daemonServices, c *controlplane.Controller, panel *magpieweb.Local, epoch uint64, body json.RawMessage) (json.RawMessage, error) {
	started := time.Now()
	var in struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(body, &in) != nil || in.ID == "" {
		return nil, fmt.Errorf("Unsupported provider operation")
	}
	agent, forgotten, err := removeMagpieProvider(request, panel.Call, in.ID, body)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	user := s.user
	s.mu.Unlock()
	if user == "" {
		return nil, fmt.Errorf("Cloud computer is connecting")
	}
	if err := s.removeCloudProvider(request, epoch, user, in.ID, agent); err != nil {
		return nil, fmt.Errorf("The provider was removed from Magpie, but its credentials could not be deleted from the cloud computer: %v", err)
	}
	log.Printf("provider remove: provider=%s magpie_sign_outs=%d total_ms=%d", in.ID, forgotten, time.Since(started).Milliseconds())
	refreshCtx, cancel := context.WithTimeout(request, 3*time.Second)
	refreshCloudModelCatalog(refreshCtx, s, c, nil)
	cancel()
	return panel.Call(request, "GET", "/api/providers", nil)
}

type magpieCall func(ctx context.Context, method, path string, body json.RawMessage) (json.RawMessage, error)

// removeMagpieProvider is the Magpie half of Remove provider: Magpie's delete
// first, while the provider still exists (it moves the agents off its
// models), then each account's sign-out. An account provider whose sign-ins
// are already gone is "no provider" to Magpie, which never stops the cloud
// deletion that follows. It returns the agent whose sign-ins the provider
// served ("" for none).
func removeMagpieProvider(ctx context.Context, call magpieCall, id string, body json.RawMessage) (agent string, forgotten int, err error) {
	var state struct {
		Providers []struct {
			ID      string `json:"id"`
			Account *struct {
				Agent  string `json:"agent"`
				Logins []struct {
					User string `json:"user"`
				} `json:"logins"`
			} `json:"account"`
		} `json:"providers"`
	}
	raw, err := call(ctx, "GET", "/api/providers", nil)
	if err != nil {
		return "", 0, err
	}
	_ = json.Unmarshal(raw, &state)
	isAccount := false
	var users []string
	for _, provider := range state.Providers {
		if provider.ID != id || provider.Account == nil {
			continue
		}
		agent, isAccount = provider.Account.Agent, true
		for _, login := range provider.Account.Logins {
			users = append(users, login.User)
		}
	}
	if agent == "" && (id == "codex" || id == "claude") {
		agent, isAccount = id, true
	}
	if _, err := call(ctx, "POST", "/api/provider/delete", body); err != nil {
		if !isAccount || !strings.Contains(strings.ToLower(err.Error()), "no provider") {
			return "", 0, err
		}
		log.Printf("provider remove: provider=%s Magpie delete: %v", id, err)
	}
	for _, user := range users {
		payload, _ := json.Marshal(map[string]string{"agent": agent, "user": user})
		if _, err := call(ctx, "POST", "/api/login/forget", payload); err != nil {
			// The cloud removal deletes it all the same.
			log.Printf("provider remove: provider=%s sign-out through Magpie failed: %v", id, err)
			continue
		}
		forgotten++
	}
	return agent, forgotten, nil
}

// providerFault gives a failed provider operation its reason, such as
// Magpie's word on a rejected key. A plain error reaches the Providers tab
// as the daemon's generic "control operation failed", and the tab then says
// only that the action could not be completed.
func providerFault(err error) error {
	message := strings.Join(strings.Fields(err.Error()), " ")
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || message == "" {
		message = "Providers are unavailable"
	}
	return &control.Fault{Code: "provider_failed", Message: message, Cause: err}
}

func shouldRefreshCatalogAfterProviderCall(method, path string, result json.RawMessage) bool {
	if method == "POST" {
		if strings.HasPrefix(path, "/api/provider/") || strings.HasPrefix(path, "/api/login/") || strings.HasPrefix(path, "/api/keys/") || strings.HasSuffix(path, "/callback") {
			return true
		}
	}
	if method == "GET" && strings.HasPrefix(path, "/api/signin/") {
		var st struct {
			State string `json:"state"`
		}
		return json.Unmarshal(result, &st) == nil && st.State == "done"
	}
	return false
}

// refreshCloudModelCatalog fetches the live cloud Magpie /v1/models list over
// the resident channel and publishes an updated model_catalog runtime event.
// When providersJSON is present (from GET /api/providers), it also builds
// model display metadata so Macs without local Magpie get names and accounts.
func refreshCloudModelCatalog(ctx context.Context, s *daemonServices, c *controlplane.Controller, providersJSON json.RawMessage) {
	if s == nil || c == nil {
		return
	}
	life, _, epoch, ok := s.account.Session()
	if !ok || life.Err() != nil {
		return
	}
	s.mu.Lock()
	channel, currentEpoch, runtimeID, home := s.channel, s.epoch, s.config.RuntimeID, s.home
	s.mu.Unlock()
	if channel == nil || currentEpoch != epoch || runtimeID == "" {
		return
	}
	opCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stop := context.AfterFunc(life, cancel)
	defer stop()
	transport := channel.peekAlive()
	if transport == nil {
		var err error
		transport, err = channel.get(opCtx)
		if err != nil {
			return
		}
	}
	if transport == nil || !transport.Supports("model_catalog") {
		return
	}
	raw, err := transport.Operate(opCtx, cloudops.Operation{Kind: "model_catalog"})
	if err != nil {
		return
	}
	var models []string
	if json.Unmarshal(raw, &models) != nil {
		return
	}
	modelsJSON, err := json.Marshal(models)
	if err != nil {
		return
	}
	catalog := buildGatewayCatalogFromProviders(providersJSON)
	if len(catalog) == 0 {
		catCtx, catCancel := context.WithTimeout(opCtx, 2*time.Second)
		catalog, _ = setup.LocalGatewayCatalog(catCtx, home)
		catCancel()
	}
	event := map[string]string{
		"type":       "model_catalog",
		"models":     string(modelsJSON),
		"runtime_id": runtimeID,
	}
	if len(catalog) > 0 {
		if catJSON, err := json.Marshal(catalog); err == nil {
			event["catalog"] = string(catJSON)
		}
	}
	c.RecordEvent(epoch, event)
}

func buildGatewayCatalogFromProviders(raw json.RawMessage) []setup.GatewayModelItem {
	if len(raw) == 0 {
		return nil
	}
	var resp struct {
		Providers []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Off     bool   `json:"off"`
			Account *struct {
				User string `json:"user"`
			} `json:"account"`
			Models []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				On   bool   `json:"on"`
			} `json:"models"`
		} `json:"providers"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return nil
	}
	var items []setup.GatewayModelItem
	for _, p := range resp.Providers {
		if p.Off || p.ID == "" {
			continue
		}
		account := ""
		if p.Account != nil {
			account = p.Account.User
		}
		group := p.Name
		if group == "" {
			group = p.ID
		}
		for _, m := range p.Models {
			if !m.On || m.ID == "" {
				continue
			}
			id := m.ID
			if !strings.Contains(id, "/") {
				id = p.ID + "/" + id
			}
			name := m.Name
			if name == "" {
				name = m.ID
			}
			items = append(items, setup.GatewayModelItem{
				ID:       id,
				Name:     name,
				Group:    group,
				Provider: p.ID,
				Account:  account,
			})
		}
	}
	return items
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
