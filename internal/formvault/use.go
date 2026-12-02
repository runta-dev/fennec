package formvault

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"time"
)

func restrictedClient() *http.Client {
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, ErrInvalid
		}
		addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(addresses) == 0 {
			return nil, ErrUnavailable
		}
		for _, address := range addresses {
			if !publicAddress(address.Unmap()) {
				return nil, ErrInvalid
			}
		}
		return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, net.JoinHostPort(addresses[0].String(), port))
	}
	return &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func publicAddress(address netip.Addr) bool {
	if !address.IsGlobalUnicast() || address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() {
		return false
	}
	for _, block := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32", "64:ff9b::/96", "2002::/16"} {
		if netip.MustParsePrefix(block).Contains(address) {
			return false
		}
	}
	return true
}

func (vault *Vault) Use(ctx context.Context, reference string, scope Scope) (int, error) {
	grant, err := vault.take(ctx, reference, scope)
	if err != nil {
		return 0, err
	}
	defer clear(grant.Secret)
	if grant.Target.Validate() != nil {
		return 0, ErrInvalid
	}
	var body []byte
	if grant.Target.JSONField != "" || len(grant.Target.Body) > 0 {
		if grant.Target.Body == nil {
			grant.Target.Body = map[string]string{}
		}
		if grant.Target.JSONField != "" {
			grant.Target.Body[grant.Target.JSONField] = string(grant.Secret)
		}
		body, err = json.Marshal(grant.Target.Body)
		if err != nil {
			return 0, ErrInvalid
		}
		defer clear(body)
	}
	request, err := http.NewRequestWithContext(ctx, grant.Target.Method, grant.Target.URL, bytes.NewReader(body))
	if err != nil {
		return 0, ErrInvalid
	}
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	if grant.Target.Header != "" {
		request.Header.Set(grant.Target.Header, grant.Target.Prefix+string(grant.Secret))
		defer request.Header.Del(grant.Target.Header)
	}
	defer clear(grant.Target.Body)
	response, err := vault.client.Do(request)
	if err != nil {
		return 0, ErrUnavailable
	}
	response.Body.Close()
	return response.StatusCode, nil
}
