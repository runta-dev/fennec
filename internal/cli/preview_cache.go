package cli

import (
	"context"
	"encoding/json"
	"errors"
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
	cacheFor := func(expectedRuntime string) (*preview.Cache, error) {
		services.mu.Lock()
		owner, runtime := services.user, services.config.RuntimeID
		root := filepath.Join(services.home, ".cache", "fennec", "previews", fmt.Sprintf("%x", []byte(owner)))
		services.mu.Unlock()
		if owner == "" {
			return nil, fmt.Errorf("sign in to Fennec")
		}
		if expectedRuntime != "" && expectedRuntime != runtime {
			return nil, fmt.Errorf("cloud computer changed")
		}
		value, _ := caches.LoadOrStore(root+"\x00"+runtime, &preview.Cache{Root: root, Client: func(ctx context.Context) (*http.Client, func(), error) {
			transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				services.mu.Lock()
				channel := services.channel
				current := services.user == owner && services.config.RuntimeID == runtime
				services.mu.Unlock()
				if !current || channel == nil {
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
		return value.(*preview.Cache), nil
	}
	controller.Additional["preview.sandbox"] = func(call context.Context, raw json.RawMessage) (any, error) {
		var params struct {
			Session   string `json:"session"`
			Runtime   string `json:"runtime_id"`
			Path      string `json:"path"`
			Thumbnail bool   `json:"thumbnail"`
		}
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		cache, err := cacheFor(params.Runtime)
		if err != nil {
			return nil, err
		}
		meta, err := cache.ResolveSandbox(call, params.Session, params.Path, params.Thumbnail)
		if errors.Is(err, preview.ErrTooLarge) {
			return map[string]bool{"too_large": true}, nil
		}
		return meta, err
	}
	controller.Additional["preview.cache"] = func(call context.Context, raw json.RawMessage) (any, error) {
		var params struct {
			Session    string `json:"session"`
			Runtime    string `json:"runtime_id"`
			Ref        string `json:"ref"`
			Foreground bool   `json:"foreground"`
			Thumbnail  bool   `json:"thumbnail"`
		}
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		cache, err := cacheFor(params.Runtime)
		if err != nil {
			return nil, err
		}
		state, err := cache.Request(ctx, params.Session, params.Ref, params.Foreground)
		if err == nil && state.Ready && params.Thumbnail {
			return struct {
				preview.CachedPreview
				WebP []byte `json:"thumbnail,omitempty"`
			}{state, preview.QuickLook(call, state)}, nil
		}
		if err == nil && state.Ready && state.Metadata.Kind == "audio" {
			state.Path, err = preview.AudioPlaybackPath(state.Path, cache.Root)
		}
		return state, err
	}
}
