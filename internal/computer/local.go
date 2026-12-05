package computer

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

//go:embed web/index.html web/bundle.js
var assets embed.FS

func ServeLocal(ctx context.Context, home string, dial func(context.Context) (net.Conn, error)) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	address, token := listener.Addr().String(), rand.Text()
	endpoint := "http://" + address + "/" + token
	directory := filepath.Join(home, ".config", "fennec", "ipc")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, ".computer-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(endpoint)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	path := filepath.Join(directory, "computer.endpoint")
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	defer func() {
		if current, err := os.ReadFile(path); err == nil && string(current) == endpoint {
			os.Remove(path)
		}
	}()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }}
	defer transport.CloseIdleConnections()
	server := &http.Server{ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute, Handler: localHandler(transport, address, token)}
	stop := context.AfterFunc(ctx, func() { server.Close() })
	defer stop()
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func localHandler(transport http.RoundTripper, address, token string) http.Handler {
	proxy := &httputil.ReverseProxy{Transport: transport, Director: func(request *http.Request) {
		request.URL.Scheme, request.URL.Host, request.Host = "http", "computer.fennec", "computer.fennec"
		request.Header.Del("Origin")
		request.Header.Del("Cookie")
	}, ErrorHandler: func(writer http.ResponseWriter, _ *http.Request, _ error) { http.Error(writer, "unavailable", 503) }}
	validID := regexp.MustCompile(`^[a-f0-9]{32}$`)
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Host != address || (request.Header.Get("Origin") != "" && request.Header.Get("Origin") != "http://"+address) || request.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(writer, "access denied", 403)
			return
		}
		provided, path, found := strings.Cut(strings.TrimPrefix(request.URL.Path, "/"), "/")
		if !found || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			http.Error(writer, "access denied", 403)
			return
		}
		request.URL.Path = "/" + path
		request.URL.RawPath = ""
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; connect-src 'self' ws://"+address+"; img-src data:; frame-ancestors 'none'")
		if request.Method != "GET" {
			http.Error(writer, "method not allowed", 405)
			return
		}
		if request.URL.Path == "/view-status" && validID.MatchString(request.URL.Query().Get("id")) {
			viewStatus(writer, request, transport)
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

// viewStatus answers the page's /view-status for screen id. FEN-987: a
// cloud browser service started before /view-status existed (64fe6aeb)
// keeps running across terminal upgrades and answers it 404 even for a
// live screen; the page reads 404 as "ended" and leaves an empty box. Such
// a service still answers /status for its screens, so ask that before
// passing the 404 on. A current service has no record on either path for
// an unknown screen, so its 404 still ends the page.
func viewStatus(writer http.ResponseWriter, request *http.Request, transport http.RoundTripper) {
	id := request.URL.Query().Get("id")
	client := &http.Client{Transport: transport}
	get := func(path string) (int, []byte, error) {
		outbound, err := http.NewRequestWithContext(request.Context(), "GET", "http://computer.fennec"+path+"?id="+id, nil)
		if err != nil {
			return 0, nil, err
		}
		response, err := client.Do(outbound)
		if err != nil {
			return 0, nil, err
		}
		defer response.Body.Close()
		body, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
		return response.StatusCode, body, err
	}
	status, body, err := get("/view-status")
	if err != nil {
		http.Error(writer, "unavailable", 503)
		return
	}
	if status == http.StatusNotFound {
		var record struct {
			State string `json:"state"`
		}
		if legacy, legacyBody, err := get("/status"); err == nil && legacy == http.StatusOK && json.Unmarshal(legacyBody, &record) == nil && record.State == "active" {
			status, body = http.StatusOK, []byte(`{"state":"active"}`+"\n")
		}
	}
	if status == http.StatusOK {
		writer.Header().Set("Content-Type", "application/json")
	}
	writer.WriteHeader(status)
	writer.Write(body)
}
