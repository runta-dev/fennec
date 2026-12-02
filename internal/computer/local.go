package computer

import (
	"context"
	"embed"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"regexp"
	"strings"
	"time"
)

//go:embed web/index.html web/bundle.js
var assets embed.FS

const DesktopAddress = "127.0.0.1:47824"

func ServeLocal(ctx context.Context, dial func(context.Context) (net.Conn, error)) error {
	listener, err := net.Listen("tcp", DesktopAddress)
	if err != nil {
		return err
	}
	defer listener.Close()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }}
	defer transport.CloseIdleConnections()
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute, Handler: localHandler(transport)}
	stop := context.AfterFunc(ctx, func() { server.Close() })
	defer stop()
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func localHandler(transport http.RoundTripper) http.Handler {
	proxy := &httputil.ReverseProxy{Transport: transport, Director: func(request *http.Request) {
		request.URL.Scheme, request.URL.Host, request.Host = "http", "computer.fennec", "computer.fennec"
		request.Header.Del("Origin")
		request.Header.Del("Cookie")
	}, ErrorHandler: func(writer http.ResponseWriter, _ *http.Request, _ error) { http.Error(writer, "unavailable", 503) }}
	validID := regexp.MustCompile(`^[a-f0-9]{32}$`)
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Host != DesktopAddress || (request.Header.Get("Origin") != "" && request.Header.Get("Origin") != "http://"+DesktopAddress) || request.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(writer, "access denied", 403)
			return
		}
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; connect-src 'self' ws://"+DesktopAddress+"; img-src data:; frame-ancestors 'none'")
		if request.Method != "GET" {
			http.Error(writer, "method not allowed", 405)
			return
		}
		if request.URL.Path == "/vnc" && validID.MatchString(request.URL.Query().Get("id")) {
			proxy.ServeHTTP(writer, request)
			return
		}
		asset := ""
		if strings.HasPrefix(request.URL.Path, "/s/") && validID.MatchString(strings.TrimPrefix(request.URL.Path, "/s/")) {
			asset = "web/index.html"
			writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		} else if request.URL.Path == "/client.js" {
			asset = "web/bundle.js"
			writer.Header().Set("Content-Type", "application/javascript")
		} else {
			http.NotFound(writer, request)
			return
		}
		data, err := assets.ReadFile(asset)
		if err != nil {
			http.Error(writer, "unavailable", 500)
			return
		}
		writer.Write(data)
	})
}
