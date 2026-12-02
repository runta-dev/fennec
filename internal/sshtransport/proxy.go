package sshtransport

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const ProxyHandshakeTimeout = 20 * time.Second

// ProxyError describes an HTTP CONNECT proxy dial or tunnel establishment failure.
// It never includes proxy credentials and does not implement net.Error so
// callers report explicit proxy rejections rather than silently bypassing them.
type ProxyError struct {
	Proxy      string
	Target     string
	StatusCode int
	Status     string
	Err        error
}

func (e *ProxyError) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("HTTP CONNECT proxy %s rejected %s: %s", e.Proxy, e.Target, e.Status)
	}
	return fmt.Sprintf("HTTP CONNECT proxy %s failed for %s: %v", e.Proxy, e.Target, e.Err)
}

// ResolveProxy returns the HTTP CONNECT proxy URL for address, or (nil, nil)
// when no proxy applies. Explicit NO_PROXY/no_proxy entries bypass all proxy
// settings; otherwise FENNEC_SSH_PROXY takes precedence over ambient
// HTTPS_PROXY/https_proxy/ALL_PROXY/all_proxy (which also bypass loopback).
func ResolveProxy(address string) (*url.URL, error) {
	return resolveProxy(address, os.Getenv)
}

// HasProxy reports whether an HTTP CONNECT proxy applies to address.
func HasProxy(address string) bool {
	u, err := ResolveProxy(address)
	return err == nil && u != nil
}

// ProxyHostPort returns the proxy's host:port without credentials.
func ProxyHostPort(u *url.URL) string {
	if u == nil {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// ProxyScope returns a digest of the resolved proxy for address, or "" when no
// proxy applies. Retained workers include this digest in their namespace so
// changing proxy settings never reuses a worker with a stale transport, while
// keeping proxy credentials out of configuration files.
func ProxyScope(address string) string {
	u, err := ResolveProxy(address)
	if err != nil || u == nil {
		return ""
	}
	sum := sha256.Sum256([]byte(u.String()))
	return hex.EncodeToString(sum[:12])
}

func resolveProxy(address string, getenv func(string) string) (*url.URL, error) {
	if matchesNoProxyEntries(address, firstEnv(getenv, "NO_PROXY", "no_proxy")) {
		return nil, nil
	}
	if raw := strings.TrimSpace(getenv("FENNEC_SSH_PROXY")); raw != "" {
		return parseExplicitHTTPProxy(raw)
	}
	if isLoopbackAddress(address) {
		return nil, nil
	}
	if raw := firstEnv(getenv, "HTTPS_PROXY", "https_proxy"); raw != "" {
		return parseAmbientHTTPProxy(raw)
	}
	if raw := firstEnv(getenv, "ALL_PROXY", "all_proxy"); raw != "" {
		return parseAmbientHTTPProxy(raw)
	}
	return nil, nil
}

func webSocketProxy(req *http.Request) (*url.URL, error) {
	return webSocketProxyWithEnv(req, os.Getenv)
}

func webSocketProxyWithEnv(req *http.Request, getenv func(string) string) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	target := requestTargetHostPort(req.URL)
	u, err := resolveProxy(target, getenv)
	if err != nil {
		return nil, err
	}
	if u != nil {
		log.Printf("SSH transport: dialing %s via HTTP CONNECT proxy %s", target, ProxyHostPort(u))
	}
	return u, nil
}

func requestTargetHostPort(u *url.URL) string {
	if u == nil {
		return ""
	}
	host := u.Hostname()
	if host == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https", "wss":
			port = "443"
		case "http", "ws":
			port = "80"
		default:
			return host
		}
	}
	return net.JoinHostPort(host, port)
}

func firstEnv(getenv func(string) string, names ...string) string {
	for _, name := range names {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			return v
		}
	}
	return ""
}

func parseExplicitHTTPProxy(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return nil, fmt.Errorf("invalid FENNEC_SSH_PROXY: expected http://host[:port]")
	}
	if !strings.EqualFold(u.Scheme, "http") {
		return nil, fmt.Errorf("unsupported FENNEC_SSH_PROXY scheme %q: expected http", u.Scheme)
	}
	if port := u.Port(); port != "" {
		if _, err := net.LookupPort("tcp", port); err != nil {
			return nil, fmt.Errorf("invalid FENNEC_SSH_PROXY port")
		}
	}
	return u, nil
}

func parseAmbientHTTPProxy(raw string) (*url.URL, error) {
	candidate := raw
	if !strings.Contains(candidate, "://") {
		candidate = "http://" + candidate
	}
	u, err := url.Parse(candidate)
	if err != nil || u.Hostname() == "" {
		return nil, nil
	}
	// Ambient ALL_PROXY/HTTPS_PROXY may specify a non-HTTP scheme such as
	// socks5://; ignore unsupported ambient schemes rather than breaking
	// unrelated environments.
	if !strings.EqualFold(u.Scheme, "http") {
		return nil, nil
	}
	return u, nil
}

func splitNormalizedHostPort(address string) (string, string) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		host = strings.Trim(address, "[]")
		port = ""
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), ".")), port
}

func isLoopbackAddress(address string) bool {
	host, _ := splitNormalizedHostPort(address)
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func matchesNoProxyEntries(address, noProxy string) bool {
	if strings.TrimSpace(noProxy) == "" {
		return false
	}
	host, port := splitNormalizedHostPort(address)
	if host == "" {
		return false
	}
	ip := net.ParseIP(host)
	for _, entry := range strings.Split(noProxy, ",") {
		p := strings.ToLower(strings.TrimSpace(entry))
		if p == "" {
			continue
		}
		if p == "*" {
			return true
		}
		if strings.Contains(p, "/") {
			if _, cidr, err := net.ParseCIDR(p); err == nil && ip != nil && cidr.Contains(ip) {
				return true
			}
			continue
		}
		entryHost := p
		entryPort := ""
		if h, pt, splitErr := net.SplitHostPort(p); splitErr == nil {
			entryHost = h
			entryPort = pt
		} else {
			entryHost = strings.Trim(p, "[]")
		}
		if entryPort != "" && port != "" && entryPort != port {
			continue
		}
		if entryIP := net.ParseIP(entryHost); entryIP != nil {
			if ip != nil && entryIP.Equal(ip) {
				return true
			}
			continue
		}
		entryHost = strings.TrimSuffix(entryHost, ".")
		if entryHost == "" {
			continue
		}
		if strings.HasPrefix(entryHost, ".") {
			trimmed := strings.TrimPrefix(entryHost, ".")
			if host == trimmed || strings.HasSuffix(host, entryHost) {
				return true
			}
		} else if host == entryHost || strings.HasSuffix(host, "."+entryHost) {
			return true
		}
	}
	return false
}

// DialTCP opens a TCP stream to address, tunneling through an HTTP CONNECT
// proxy when configured by environment variables and dialing directly otherwise.
func DialTCP(ctx context.Context, address string, noDelay bool) (net.Conn, error) {
	proxyURL, err := ResolveProxy(address)
	if err != nil {
		return nil, err
	}
	if proxyURL != nil {
		return dialViaProxy(ctx, address, proxyURL, noDelay)
	}
	return dialDirectTCP(ctx, address, noDelay)
}

func dialDirectTCP(ctx context.Context, address string, noDelay bool) (net.Conn, error) {
	raw, err := (&net.Dialer{Timeout: ProxyHandshakeTimeout, KeepAlive: 15 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	configureTCPConn(raw, noDelay)
	return raw, nil
}

func configureTCPConn(conn net.Conn, noDelay bool) {
	if unwrapped, ok := conn.(interface{ Underlying() net.Conn }); ok {
		conn = unwrapped.Underlying()
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(noDelay)
		_ = tcp.SetKeepAlive(true)
		_ = tcp.SetKeepAlivePeriod(15 * time.Second)
	}
}

func dialViaProxy(ctx context.Context, address string, proxyURL *url.URL, noDelay bool) (net.Conn, error) {
	if address == "" || strings.ContainsAny(address, "\r\n \t") {
		return nil, fmt.Errorf("invalid SSH target address")
	}
	proxyAddr := ProxyHostPort(proxyURL)
	log.Printf("SSH transport: dialing %s via HTTP CONNECT proxy %s", address, proxyAddr)

	dialer := &net.Dialer{Timeout: ProxyHandshakeTimeout, KeepAlive: 15 * time.Second}
	raw, err := dialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &ProxyError{Proxy: proxyAddr, Target: address, Err: err}
	}
	configureTCPConn(raw, noDelay)

	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(ProxyHandshakeTimeout)
	}
	_ = raw.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { raw.Close() })

	var req strings.Builder
	req.WriteString("CONNECT ")
	req.WriteString(address)
	req.WriteString(" HTTP/1.1\r\nHost: ")
	req.WriteString(address)
	req.WriteString("\r\n")
	if proxyURL.User != nil {
		user := proxyURL.User.Username()
		pass, _ := proxyURL.User.Password()
		req.WriteString("Proxy-Authorization: Basic ")
		req.WriteString(base64.StdEncoding.EncodeToString([]byte(user + ":" + pass)))
		req.WriteString("\r\n")
	}
	req.WriteString("\r\n")

	if _, err := io.WriteString(raw, req.String()); err != nil {
		stop()
		raw.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &ProxyError{Proxy: proxyAddr, Target: address, Err: err}
	}

	br := bufio.NewReader(raw)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	stopped := stop()
	if err != nil || !stopped || ctx.Err() != nil {
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		raw.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil {
			err = context.Canceled
		}
		return nil, &ProxyError{Proxy: proxyAddr, Target: address, Err: err}
	}
	resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw.Close()
		return nil, &ProxyError{
			Proxy:      proxyAddr,
			Target:     address,
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
		}
	}

	_ = raw.SetDeadline(time.Time{})
	if n := br.Buffered(); n > 0 {
		peek, err := br.Peek(n)
		if err != nil {
			raw.Close()
			return nil, &ProxyError{Proxy: proxyAddr, Target: address, Err: err}
		}
		buf := make([]byte, n)
		copy(buf, peek)
		return &bufferedConn{Conn: raw, buffered: buf}, nil
	}
	return raw, nil
}

type bufferedConn struct {
	net.Conn
	buffered []byte
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	if len(c.buffered) > 0 {
		n := copy(p, c.buffered)
		c.buffered = c.buffered[n:]
		if len(c.buffered) == 0 {
			c.buffered = nil
		}
		return n, nil
	}
	return c.Conn.Read(p)
}

func (c *bufferedConn) Underlying() net.Conn {
	return c.Conn
}

func (c *bufferedConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}
