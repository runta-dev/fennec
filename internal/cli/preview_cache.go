package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"sync"

	"fennec/internal/controlplane"
	"fennec/internal/preview"
	"fennec/internal/terminalstream"
)

func installPreviewCache(ctx context.Context, services *daemonServices, controller *controlplane.Controller) {
	var caches sync.Map
	controller.Additional["preview.cache"] = func(_ context.Context, raw json.RawMessage) (any, error) {
		var params struct {
			Session    string `json:"session"`
			Ref        string `json:"ref"`
			Foreground bool   `json:"foreground"`
		}
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		services.mu.Lock()
		owner := services.user
		root := filepath.Join(services.home, ".cache", "fennec", "previews", fmt.Sprintf("%x", []byte(owner)))
		services.mu.Unlock()
		if owner == "" {
			return nil, fmt.Errorf("sign in to Fennec")
		}
		value, _ := caches.LoadOrStore(root, &preview.Cache{Root: root, Client: func(ctx context.Context) (*http.Client, func(), error) {
			transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				services.mu.Lock()
				channel := services.channel
				current := services.user
				services.mu.Unlock()
				if current != owner || channel == nil {
					return nil, fmt.Errorf("cloud computer is connecting")
				}
				resident, err := channel.get(ctx)
				if err != nil {
					return nil, err
				}
				if err = resident.Ready(ctx); err != nil {
					return nil, err
				}
				return resident.DialSocket(ctx, terminalstream.SocketPreview, "")
			}}
			return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, transport.CloseIdleConnections, nil
		}})
		state, err := value.(*preview.Cache).Request(ctx, params.Session, params.Ref, params.Foreground)
		if err == nil && state.Ready && state.Metadata.Kind == "audio" {
			state.Path, err = preview.AudioPlaybackPath(state.Path, root)
		}
		return state, err
	}
}
