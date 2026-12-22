package magpieweb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"time"
)

var providerPath = regexp.MustCompile(`^/api/(providers|plugin-signin(/prompt)?|signin(/[a-zA-Z0-9_-]+(/(callback|cancel))?)?|login/(switch|forget|on|off)|provider/(on|off|save|delete|show)|keys/(use|remove|add))$`)

// ProviderRequestAllowed limits the requests forwarded to the provider panel.
func ProviderRequestAllowed(method, path string, body json.RawMessage) bool {
	if (method != "GET" && method != "POST") || !providerPath.MatchString(path) {
		return false
	}
	if path == "/api/signin/export" || path == "/api/signin/import" || path == "/api/signin/claude-token" {
		return false
	}
	return ProviderSaveAllowed(path, body)
}

func ProviderSaveAllowed(path string, body json.RawMessage) bool {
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

func (c *Cloud) ProviderCall(ctx context.Context, home, method, path string, body json.RawMessage) (json.RawMessage, error) {
	if !ProviderRequestAllowed(method, path, body) {
		return nil, errors.New("unsupported provider operation")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return c.Dial(ctx, home) }, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, method, "http://magpie"+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Transport: transport, Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(request)
	if err != nil {
		return nil, errors.New("providers are unavailable")
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, errors.New("unable to read provider response")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if message := extractMagpieError(data); message != "" {
			return nil, errors.New(message)
		}
		return nil, errors.New("unable to update provider")
	}
	if response.StatusCode == http.StatusNoContent {
		return json.RawMessage(`{}`), nil
	}
	if !json.Valid(data) {
		return nil, errors.New("invalid provider response")
	}
	return data, nil
}
