package formvault

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/publichttp"
	"net/http"
	"net/netip"
	"time"
)

func restrictedClient() *http.Client        { return publichttp.Client(30 * time.Second) }
func publicAddress(address netip.Addr) bool { return publichttp.PublicAddress(address) }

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
