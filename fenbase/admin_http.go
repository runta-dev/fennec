package fenbase

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

// The administrator dashboard is served by the Fenbase listener itself at
// /admin/. The browser signs in with the same SCRAM-SHA-256 exchange as the
// protocol (WebCrypto computes the proof, the password never leaves the
// page), then holds a short-lived HttpOnly cookie. /admin/api/status returns
// Server.AdminStatus, the same value as the admin.status operation.

//go:embed admin
var adminAssets embed.FS

const (
	adminCookie       = "fenbase_admin"
	adminSessionTTL   = 12 * time.Hour
	adminChallengeTTL = time.Minute
	adminMaxPending   = 64
)

type adminLogin struct {
	user    string
	epoch   uint64
	expires time.Time
}

type adminPending struct {
	user     string
	exchange challenge
	expires  time.Time
}

type adminWeb struct {
	mu       sync.Mutex
	sessions map[string]adminLogin
	pending  map[string]adminPending
}

func (server *Server) adminWebState() *adminWeb {
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.adminWeb == nil {
		server.adminWeb = &adminWeb{sessions: map[string]adminLogin{}, pending: map[string]adminPending{}}
	}
	return server.adminWeb
}

func (server *Server) serveAdmin(writer http.ResponseWriter, request *http.Request) {
	header := writer.Header()
	header.Set("Cache-Control", "no-store")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Frame-Options", "DENY")
	header.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	switch request.URL.Path {
	case "/admin":
		http.Redirect(writer, request, "/admin/", http.StatusMovedPermanently)
	case "/admin/api/auth/begin":
		server.adminAuthBegin(writer, request)
	case "/admin/api/auth/final":
		server.adminAuthFinal(writer, request)
	case "/admin/api/logout":
		server.adminLogout(writer, request)
	case "/admin/api/status":
		if request.Method != http.MethodGet {
			adminError(writer, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if _, err := server.adminRequester(request); err != nil {
			adminError(writer, http.StatusUnauthorized, err.Error())
			return
		}
		adminJSON(writer, http.StatusOK, server.AdminStatus())
	default:
		name := strings.TrimPrefix(request.URL.Path, "/admin/")
		if name == "" {
			name = "index.html"
		}
		if request.Method != http.MethodGet && request.Method != http.MethodHead || strings.Contains(name, "/") {
			http.NotFound(writer, request)
			return
		}
		data, err := adminAssets.ReadFile("admin/" + name)
		if err != nil {
			http.NotFound(writer, request)
			return
		}
		header.Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
		writer.Write(data)
	}
}

func adminJSON(writer http.ResponseWriter, code int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(code)
	json.NewEncoder(writer).Encode(value)
}

func adminError(writer http.ResponseWriter, code int, message string) {
	adminJSON(writer, code, map[string]string{"error": message})
}

// adminPost accepts only same-origin JSON POSTs. Requiring a JSON content
// type forces a CORS preflight for any cross-site page, which this server
// never answers, and the Origin check covers browsers that send it.
func adminPost(writer http.ResponseWriter, request *http.Request, value any) bool {
	if request.Method != http.MethodPost {
		adminError(writer, http.StatusMethodNotAllowed, "method not allowed")
		return false
	}
	if mediaType, _, _ := mime.ParseMediaType(request.Header.Get("Content-Type")); mediaType != "application/json" {
		adminError(writer, http.StatusUnsupportedMediaType, "JSON required")
		return false
	}
	if origin := request.Header.Get("Origin"); origin != "" {
		parsed, err := url.Parse(origin)
		if err != nil || parsed.Host != request.Host {
			adminError(writer, http.StatusForbidden, "cross-origin request")
			return false
		}
	}
	if value != nil && json.NewDecoder(io.LimitReader(request.Body, 4096)).Decode(value) != nil {
		adminError(writer, http.StatusBadRequest, "invalid request")
		return false
	}
	return true
}

func (server *Server) adminAuthBegin(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Username string `json:"username"`
		First    string `json:"first"`
	}
	if !adminPost(writer, request, &input) {
		return
	}
	user, exists := userByName(server.Store.Snapshot(), input.Username)
	if !exists || !allowedHBA(server.Config.HBA, request.RemoteAddr, input.Username, "") {
		adminError(writer, http.StatusUnauthorized, "authentication failed")
		return
	}
	exchange, err := beginSCRAM(input.Username, input.First, user.Verifier)
	if err != nil {
		adminError(writer, http.StatusBadRequest, "authentication failed")
		return
	}
	web := server.adminWebState()
	web.mu.Lock()
	now := time.Now()
	for id, pending := range web.pending {
		if now.After(pending.expires) {
			delete(web.pending, id)
		}
	}
	if len(web.pending) >= adminMaxPending {
		web.mu.Unlock()
		adminError(writer, http.StatusServiceUnavailable, "too many sign-in attempts; try again shortly")
		return
	}
	id := randomToken()
	web.pending[id] = adminPending{user: user.ID, exchange: exchange, expires: now.Add(adminChallengeTTL)}
	web.mu.Unlock()
	adminJSON(writer, http.StatusOK, map[string]string{"id": id, "server": exchange.server})
}

func (server *Server) adminAuthFinal(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		ID    string `json:"id"`
		Final string `json:"final"`
	}
	if !adminPost(writer, request, &input) {
		return
	}
	web := server.adminWebState()
	web.mu.Lock()
	pending, exists := web.pending[input.ID]
	delete(web.pending, input.ID)
	web.mu.Unlock()
	if !exists || time.Now().After(pending.expires) {
		adminError(writer, http.StatusUnauthorized, "authentication failed")
		return
	}
	signature, err := pending.exchange.finish(input.Final)
	if err != nil {
		adminError(writer, http.StatusUnauthorized, "authentication failed")
		return
	}
	user, exists := server.Store.Snapshot().Users[pending.user]
	if !exists {
		adminError(writer, http.StatusUnauthorized, "authentication failed")
		return
	}
	if !user.Admin {
		adminError(writer, http.StatusForbidden, errAdminRequired.Error())
		return
	}
	token := randomToken()
	web.mu.Lock()
	now := time.Now()
	for known, login := range web.sessions {
		if now.After(login.expires) {
			delete(web.sessions, known)
		}
	}
	web.sessions[token] = adminLogin{user: user.ID, epoch: user.Epoch, expires: now.Add(adminSessionTTL)}
	web.mu.Unlock()
	http.SetCookie(writer, &http.Cookie{Name: adminCookie, Value: token, Path: "/admin/", MaxAge: int(adminSessionTTL.Seconds()), HttpOnly: true, Secure: request.TLS != nil, SameSite: http.SameSiteStrictMode})
	adminJSON(writer, http.StatusOK, map[string]string{"server": signature, "user": user.Name})
}

func (server *Server) adminLogout(writer http.ResponseWriter, request *http.Request) {
	if !adminPost(writer, request, nil) {
		return
	}
	if cookie, err := request.Cookie(adminCookie); err == nil {
		web := server.adminWebState()
		web.mu.Lock()
		delete(web.sessions, cookie.Value)
		web.mu.Unlock()
	}
	http.SetCookie(writer, &http.Cookie{Name: adminCookie, Value: "", Path: "/admin/", MaxAge: -1, HttpOnly: true, Secure: request.TLS != nil, SameSite: http.SameSiteStrictMode})
	adminJSON(writer, http.StatusOK, map[string]bool{"ok": true})
}

// adminRequester re-checks the signed-in user on every request: a deleted
// user, a credential change (new epoch), a lost administrator flag or an HBA
// rule that no longer admits the address ends the dashboard session.
func (server *Server) adminRequester(request *http.Request) (User, error) {
	cookie, err := request.Cookie(adminCookie)
	if err != nil || cookie.Value == "" {
		return User{}, errors.New("sign in required")
	}
	web := server.adminWebState()
	web.mu.Lock()
	var login adminLogin
	found := false
	for token, candidate := range web.sessions {
		if subtle.ConstantTimeCompare([]byte(token), []byte(cookie.Value)) == 1 {
			login, found = candidate, true
		}
	}
	if found && time.Now().After(login.expires) {
		delete(web.sessions, cookie.Value)
		found = false
	}
	web.mu.Unlock()
	if !found {
		return User{}, errors.New("sign in required")
	}
	user, exists := server.Store.Snapshot().Users[login.user]
	if !exists || user.Epoch != login.epoch || !user.Admin || !allowedHBA(server.Config.HBA, request.RemoteAddr, user.Name, "") {
		web.mu.Lock()
		delete(web.sessions, cookie.Value)
		web.mu.Unlock()
		return User{}, errors.New("sign in required")
	}
	return user, nil
}
