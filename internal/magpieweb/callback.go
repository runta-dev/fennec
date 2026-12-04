package magpieweb

import (
	"bytes"
	"encoding/json"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// callbackBridge listens on the Mac's loopback port for any observed cloud
// Magpie sign-in whose authorization URL redirects to localhost/127.0.0.1
// (Claude Code, Codex, ChatGPT API, Gemini/Antigravity, plugins), then hands
// the callback to the authenticated cloud sign-in API over the resident tunnel.
type callbackBridge struct {
	mu        sync.Mutex
	listeners map[string]*portListener
	flows     map[string]callbackFlow
	origin    string
	transport http.RoundTripper
	valid     func() bool
}

type portListener struct {
	servers []*http.Server
}

type callbackFlow struct {
	id           string
	token        string
	port         string
	redirectHost string
	path         string
	actualPath   string
	state        string
	expires      time.Time
}

type callbackTarget struct {
	port         string
	redirectHost string
	path         string
	state        string
}

func (pl *portListener) close() {
	for _, srv := range pl.servers {
		srv.Close()
	}
}

func (b *callbackBridge) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for port, pl := range b.listeners {
		pl.close()
		delete(b.listeners, port)
	}
	b.flows = nil
}

func (b *callbackBridge) pruneLocked(now time.Time) {
	for key, flow := range b.flows {
		if !now.Before(flow.expires) {
			delete(b.flows, key)
		}
	}
	b.closeUnusedListenersLocked()
}

func (b *callbackBridge) closeUnusedListenersLocked() {
	if len(b.listeners) == 0 {
		return
	}
	used := make(map[string]bool, len(b.flows))
	for _, flow := range b.flows {
		used[flow.port] = true
	}
	for port, pl := range b.listeners {
		if !used[port] {
			pl.close()
			delete(b.listeners, port)
		}
	}
}

func (b *callbackBridge) removeByID(id string) {
	if id == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for key, flow := range b.flows {
		if flow.id == id {
			delete(b.flows, key)
		}
	}
	b.closeUnusedListenersLocked()
}

func (b *callbackBridge) ensureListenerLocked(port string) error {
	if b.listeners != nil {
		if _, ok := b.listeners[port]; ok {
			return nil
		}
	}
	ln4, err := net.Listen("tcp4", "127.0.0.1:"+port)
	if err != nil {
		return err
	}
	srv4 := &http.Server{Handler: http.HandlerFunc(b.redirect), ReadHeaderTimeout: 5 * time.Second}
	servers := []*http.Server{srv4}
	go srv4.Serve(ln4)
	if ln6, err6 := net.Listen("tcp6", "[::1]:"+port); err6 == nil {
		srv6 := &http.Server{Handler: http.HandlerFunc(b.redirect), ReadHeaderTimeout: 5 * time.Second}
		servers = append(servers, srv6)
		go srv6.Serve(ln6)
	}
	if b.listeners == nil {
		b.listeners = make(map[string]*portListener)
	}
	b.listeners[port] = &portListener{servers: servers}
	return nil
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func parseUnprivilegedPort(s string) (string, bool) {
	if s == "" || len(s) > 5 {
		return "", false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1024 || n > 65535 {
		return "", false
	}
	return strconv.Itoa(n), true
}

func parseLoopbackCallbackURL(raw string) (port, host, path string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || !isLoopbackHost(u.Hostname()) {
		return "", "", "", false
	}
	p, ok := parseUnprivilegedPort(u.Port())
	if !ok {
		return "", "", "", false
	}
	path = u.Path
	if path == "" {
		path = "/"
	}
	return p, u.Host, path, true
}

func parseCallbackTarget(rawURL string) (callbackTarget, bool) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return callbackTarget{}, false
	}
	target, ok := extractCallbackTarget(u, 2)
	if !ok {
		return callbackTarget{}, false
	}
	if target.state == "" {
		target.state = u.Query().Get("state")
	}
	return target, true
}

func extractCallbackTarget(u *url.URL, depth int) (callbackTarget, bool) {
	q := u.Query()
	state := q.Get("state")
	for _, key := range []string{"redirect_uri", "auth_callback_url", "callback"} {
		for _, v := range q[key] {
			if port, host, path, ok := parseLoopbackCallbackURL(v); ok {
				return callbackTarget{port: port, redirectHost: host, path: path, state: state}, true
			}
		}
	}
	for _, vs := range q {
		for _, v := range vs {
			if port, host, path, ok := parseLoopbackCallbackURL(v); ok {
				return callbackTarget{port: port, redirectHost: host, path: path, state: state}, true
			}
		}
	}
	for k, vs := range q {
		if !strings.Contains(strings.ToLower(k), "port") {
			continue
		}
		for _, v := range vs {
			if port, ok := parseUnprivilegedPort(v); ok {
				return callbackTarget{port: port, redirectHost: "127.0.0.1:" + port, state: state}, true
			}
		}
	}
	if depth > 1 {
		for _, vs := range q {
			for _, v := range vs {
				nested, err := url.Parse(v)
				if err != nil || (nested.Scheme != "https" && nested.Scheme != "http") || nested.Host == "" {
					continue
				}
				if target, ok := extractCallbackTarget(nested, depth-1); ok {
					if target.state == "" {
						target.state = state
					}
					return target, true
				}
			}
		}
	}
	return callbackTarget{}, false
}

func (b *callbackBridge) observe(r *http.Response) error {
	if r.Request.Method == http.MethodPost && strings.HasPrefix(r.Request.URL.Path, "/api/signin/") && strings.HasSuffix(r.Request.URL.Path, "/cancel") {
		if r.StatusCode >= 200 && r.StatusCode < 300 {
			id := strings.TrimSuffix(strings.TrimPrefix(r.Request.URL.Path, "/api/signin/"), "/cancel")
			if unescaped, err := url.PathUnescape(id); err == nil {
				id = unescaped
			}
			b.removeByID(id)
		}
		return nil
	}
	if r.StatusCode != 200 || (r.Request.URL.Path != "/api/signin" && r.Request.URL.Path != "/api/plugin-signin" && !strings.HasPrefix(r.Request.URL.Path, "/api/signin/")) {
		return nil
	}
	if r.Header.Get("Content-Encoding") != "" {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(data))
	if err != nil {
		return err
	}
	var st struct {
		ID       string `json:"id"`
		URL      string `json:"url"`
		State    string `json:"state"`
		PasteKey bool   `json:"pasteKey"`
	}
	if json.Unmarshal(data, &st) != nil || st.ID == "" {
		return nil
	}
	if st.State != "waiting" {
		b.removeByID(st.ID)
		return nil
	}
	if st.PasteKey {
		return nil
	}
	target, ok := parseCallbackTarget(st.URL)
	if !ok {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	b.pruneLocked(now)
	var key, tok string
	if target.state != "" && target.path != "" {
		key = "state:" + target.state
		if existing, exists := b.flows[key]; exists && existing.id == st.ID && existing.port == target.port && existing.path == target.path {
			return nil
		}
	} else {
		for _, existing := range b.flows {
			if existing.id == st.ID && existing.port == target.port && existing.path == target.path && existing.state == target.state {
				return nil
			}
		}
		tok, err = token()
		if err != nil {
			return nil
		}
		key = "token:" + tok
	}
	if err := b.ensureListenerLocked(target.port); err != nil {
		// Preserve Magpie's manual paste fallback if another app owns the port.
		return nil
	}
	if b.flows == nil {
		b.flows = make(map[string]callbackFlow)
	}
	b.flows[key] = callbackFlow{
		id:           st.ID,
		token:        tok,
		port:         target.port,
		redirectHost: target.redirectHost,
		path:         target.path,
		state:        target.state,
		expires:      now.Add(10 * time.Minute),
	}
	time.AfterFunc(10*time.Minute+time.Second, func() {
		b.mu.Lock()
		b.pruneLocked(time.Now())
		b.mu.Unlock()
	})
	return nil
}

func (b *callbackBridge) matchRedirect(port, path, state string) (key string, flow callbackFlow, pathKnown bool, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	b.pruneLocked(now)
	if !b.valid() {
		return "", callbackFlow{}, false, false
	}
	if state != "" {
		if f, exists := b.flows["state:"+state]; exists && f.port == port && (f.path == "" || f.path == path) {
			return "state:" + state, f, true, true
		}
	}
	for k, f := range b.flows {
		if !strings.HasPrefix(k, "token:") || f.port != port {
			continue
		}
		if f.path != "" && f.path != path {
			continue
		}
		if f.state != "" && f.state != state {
			pathKnown = true
			continue
		}
		f.actualPath = path
		b.flows[k] = f
		return k, f, true, true
	}
	for _, f := range b.flows {
		if f.port == port && (f.path == "" || f.path == path) {
			pathKnown = true
			break
		}
	}
	return "", callbackFlow{}, pathKnown, false
}

func (b *callbackBridge) lookupComplete(r *http.Request) (string, callbackFlow, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	b.pruneLocked(now)
	if !b.valid() {
		return "", callbackFlow{}, false
	}
	var key string
	if r.URL.Path == "/auth/callback" {
		state := r.URL.Query().Get("state")
		if state == "" {
			return "", callbackFlow{}, false
		}
		key = "state:" + state
	} else if strings.HasPrefix(r.URL.Path, "/auth/callback/") {
		tok := strings.TrimPrefix(r.URL.Path, "/auth/callback/")
		if tok == "" || strings.Contains(tok, "/") {
			return "", callbackFlow{}, false
		}
		key = "token:" + tok
	} else {
		return "", callbackFlow{}, false
	}
	f, ok := b.flows[key]
	return key, f, ok && now.Before(f.expires)
}

func (b *callbackBridge) redirect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	host, port, err := net.SplitHostPort(r.Host)
	if r.Method != http.MethodGet || err != nil || !isLoopbackHost(host) {
		http.NotFound(w, r)
		return
	}
	key, f, pathKnown, ok := b.matchRedirect(port, r.URL.Path, r.URL.Query().Get("state"))
	if !ok {
		if pathKnown || r.URL.Path == "/auth/callback" || r.URL.Path == "/callback" || r.URL.Path == "/oauth-callback" || r.URL.Path == "/oauth2callback" {
			http.Error(w, "Sign-in expired. Start again from Fennec.", 403)
			return
		}
		http.NotFound(w, r)
		return
	}
	dest := b.origin + "/auth/callback"
	if strings.HasPrefix(key, "token:") {
		dest += "/" + url.PathEscape(f.token)
	}
	if r.URL.RawQuery != "" {
		dest += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

func (b *callbackBridge) complete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	key, f, ok := b.lookupComplete(r)
	if r.Method != http.MethodGet || !ok {
		http.Error(w, "Sign-in expired. Start again from Fennec.", 403)
		return
	}
	callbackPath := f.path
	if callbackPath == "" {
		callbackPath = f.actualPath
	}
	if callbackPath == "" {
		callbackPath = "/"
	}
	callbackURL := "http://" + f.redirectHost + callbackPath
	if r.URL.RawQuery != "" {
		callbackURL += "?" + r.URL.RawQuery
	}
	data, _ := json.Marshal(map[string]string{"URL": callbackURL})
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, "http://magpie/api/signin/"+url.PathEscape(f.id)+"/callback", bytes.NewReader(data))
	if err != nil {
		http.Error(w, "Could not complete sign-in", 502)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := b.transport.RoundTrip(req)
	if err != nil {
		http.Error(w, "Could not complete sign-in. Try again from Fennec.", 502)
		return
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 16<<10))
		msg := extractMagpieError(body)
		if msg == "" {
			if desc := strings.TrimSpace(r.URL.Query().Get("error_description")); desc != "" {
				msg = desc
			} else if code := strings.TrimSpace(r.URL.Query().Get("error")); code != "" {
				msg = code
			}
		}
		if r.URL.Query().Get("error") != "" {
			b.mu.Lock()
			delete(b.flows, key)
			b.closeUnusedListenersLocked()
			b.mu.Unlock()
		}
		if msg == "" {
			msg = "Sign-in was not accepted. Try again from Fennec."
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, "<!doctype html><title>Sign-in failed</title><p>"+html.EscapeString(msg)+"</p>")
		return
	}
	b.mu.Lock()
	delete(b.flows, key)
	b.closeUnusedListenersLocked()
	b.mu.Unlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, "<!doctype html><title>Signed in</title><p>Signed in. You can close this tab and return to Fennec.</p>")
}

func extractMagpieError(data []byte) string {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return ""
	}
	var payload struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &payload) == nil {
		if msg := strings.TrimSpace(payload.Error); msg != "" {
			return truncateMagpieError(msg)
		}
		if msg := strings.TrimSpace(payload.Message); msg != "" {
			return truncateMagpieError(msg)
		}
	}
	if strings.HasPrefix(trimmed, "<") {
		return ""
	}
	return truncateMagpieError(trimmed)
}

func truncateMagpieError(msg string) string {
	msg = strings.Join(strings.Fields(msg), " ")
	if len(msg) > 400 {
		return msg[:400] + "..."
	}
	return msg
}
