package magpieweb

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
)

// RPC keeps the existing OAuth callback bridge when the resident transport is
// a Fenbase authenticated RPC connection instead of an SSH socket.
type RPC func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)
type rpcTransport struct{ call RPC }

func (rpcTransport) CloseIdleConnections() {}
func (t rpcTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	var err error
	if r.Body != nil {
		body, err = io.ReadAll(io.LimitReader(r.Body, 8<<20))
		if err != nil {
			return nil, err
		}
	}
	data, err := t.call(r.Context(), r.Method, r.URL.Path, body)
	status := http.StatusOK
	if err != nil {
		status = http.StatusBadGateway
		data, _ = json.Marshal(map[string]string{"error": err.Error()})
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(data)), Request: r}, nil
}
func (s *Local) RPCURL(ctx context.Context, call RPC, valid func() bool) (string, error) {
	return s.url(ctx, rpcTransport{call}, valid)
}
