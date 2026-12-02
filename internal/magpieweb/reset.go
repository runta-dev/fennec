package magpieweb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"time"
)

func (c *Cloud) ResetCodex(ctx context.Context, home, account, credit string) (string, error) {
	if account == "" || credit == "" {
		return "", errors.New("account and reset credit are required")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return c.Dial(ctx, home)
	}, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 35 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	body, _ := json.Marshal(map[string]string{"provider": "codex", "user": account, "credit": credit})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://magpie/api/usage/codex-reset", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("reset result could not be read")
	}
	defer res.Body.Close()
	var out struct {
		Code string `json:"code"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out) != nil || out.Code == "" {
		return "", errors.New("reset result could not be read")
	}
	return out.Code, nil
}
