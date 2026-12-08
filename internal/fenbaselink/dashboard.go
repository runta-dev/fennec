package fenbaselink

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync"
	"time"
)

// DashboardForward owns a loopback HTTP entrance and its restricted SSH client.
// Close it when the command/session ends. Done reports gateway or server failure.
type DashboardForward struct {
	URL   string
	Done  <-chan error
	close func()
}

func (f *DashboardForward) Close() { f.close() }

func ForwardDashboard(ctx context.Context, settings Settings) (*DashboardForward, error) {
	target, err := settings.Target()
	if err != nil {
		return nil, err
	}
	endpoint, err := url.Parse(target.Endpoint)
	if err != nil {
		return nil, err
	}
	connectCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client, err := DialSSH(connectCtx, settings)
	if err != nil {
		return nil, fmt.Errorf("connect dashboard SSH gateway: %w", err)
	}
	transport := &http.Transport{
		DialContext:           client.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
	}
	if endpoint.Scheme == "ws" {
		endpoint.Scheme = "http"
	} else {
		endpoint.Scheme = "https"
	}
	endpoint.Path = "/admin/"
	// Check the actual dashboard before printing an address or opening a browser.
	request, _ := http.NewRequestWithContext(connectCtx, http.MethodGet, endpoint.String(), nil)
	response, err := transport.RoundTrip(request)
	if err == nil {
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			err = fmt.Errorf("HTTP %d", response.StatusCode)
		}
	}
	if err != nil {
		transport.CloseIdleConnections()
		client.Close()
		return nil, fmt.Errorf("reach dashboard at %s through SSH: %w", endpoint.Host, err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		transport.CloseIdleConnections()
		client.Close()
		return nil, fmt.Errorf("listen for dashboard: %w", err)
	}
	localHost := listener.Addr().String()
	endpoint.Path = ""
	proxy := httputil.NewSingleHostReverseProxy(endpoint)
	proxy.Transport = transport
	// Keep the browser's Host and Origin together for the dashboard CSRF check.
	// TLS is verified by Transport against the remote endpoint, not localhost.
	proxy.ModifyResponse = func(r *http.Response) error {
		cookies := r.Cookies()
		r.Header.Del("Set-Cookie")
		for _, cookie := range cookies {
			cookie.Secure = false
			r.Header.Add("Set-Cookie", cookie.String())
		}
		return nil
	}
	done := make(chan error, 1)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		if r.Context().Err() != nil {
			return
		} // A browser navigation is not a gateway failure.
		http.Error(w, "Dashboard SSH connection failed; restart fen admin dashboard.", http.StatusBadGateway)
		select {
		case done <- fmt.Errorf("dashboard SSH forwarding failed: %w", err):
		default:
		}
	}
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != localHost {
			http.Error(w, "invalid dashboard host", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	})}
	var once sync.Once
	closed := make(chan struct{})
	forward := &DashboardForward{URL: "http://" + localHost + "/admin/", Done: done}
	forward.close = func() {
		once.Do(func() { close(closed); server.Close(); transport.CloseIdleConnections(); client.Close() })
	}
	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			select {
			case done <- err:
			default:
			}
		}
		forward.Close()
	}()
	go func() {
		err := client.Wait()
		select {
		case <-closed:
			return
		default:
		}
		select {
		case done <- fmt.Errorf("dashboard SSH gateway disconnected: %v", err):
		default:
		}
		forward.Close()
	}()
	go func() {
		select {
		case <-ctx.Done():
			forward.Close()
		case <-closed:
		}
	}()
	return forward, nil
}
