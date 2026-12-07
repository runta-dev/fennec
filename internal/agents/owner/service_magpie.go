package owner

import (
	"errors"
	"net/http"
	"net/url"
	"time"
)

func NewServiceMagpie(endpoint, token, model string, authorize func() error) (*Magpie, error) {
	address, err := url.Parse(endpoint)
	if err != nil || address.Host == "" || address.User != nil || address.RawQuery != "" || address.Fragment != "" || authorize == nil || token == "" || model == "" {
		return nil, errors.New("invalid scoped Magpie configuration")
	}
	if address.Scheme != "https" && !(address.Scheme == "http" && (address.Hostname() == "localhost" || address.Hostname() == "127.0.0.1")) {
		return nil, errors.New("scoped Magpie requires HTTPS")
	}
	if err := authorize(); err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{Transport: transport, Timeout: 5 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("Magpie redirects refused") }}
	return &Magpie{serviceEndpoint: endpoint, serviceToken: token, authorize: authorize, model: model, models: []string{model}, client: client}, nil
}
