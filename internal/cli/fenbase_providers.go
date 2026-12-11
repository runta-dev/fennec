package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/fenbaselink"
	"fennec/internal/magpieweb"
)

func (h *fenbaseControl) providers(ctx, life context.Context, link *fenbaselink.Link, raw json.RawMessage) (any, error) {
	var request struct {
		Method string          `json:"method"`
		Path   string          `json:"path"`
		Body   json.RawMessage `json:"body"`
	}
	if json.Unmarshal(raw, &request) != nil || !magpieweb.ProviderRequestAllowed(request.Method, request.Path, request.Body) {
		return nil, errors.New("unsupported provider operation")
	}
	h.panelMu.Lock()
	if h.panel == nil || h.panelLink != link {
		if h.panel != nil {
			h.panel.Close()
		}
		h.panel, h.panelLink = &magpieweb.Local{}, link
	}
	panel := h.panel
	valid := func() bool { return h.isEnabled() && h.current() == link && life.Err() == nil }
	_, err := panel.RPCURL(life, func(ctx context.Context, method, path string, body json.RawMessage) (json.RawMessage, error) {
		if !valid() {
			return nil, errors.New("provider context changed")
		}
		var result json.RawMessage
		err := link.Call(ctx, "magpie.providers", "", map[string]any{"method": method, "path": path, "body": body}, &result)
		return result, err
	}, valid)
	h.panelMu.Unlock()
	if err != nil {
		return nil, err
	}
	return panel.Call(ctx, request.Method, request.Path, request.Body)
}
