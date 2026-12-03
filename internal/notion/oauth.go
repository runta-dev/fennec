package notion

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// OAuthMetadata is the subset of RFC 8414 metadata used for Notion MCP OAuth.
type OAuthMetadata struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	RegistrationEndpoint  string `json:"registration_endpoint"`
}

// OAuthFlowOptions configures StartOAuthFlow.
type OAuthFlowOptions struct {
	ConfigPath string
	Issuer     string
	MCPURL     string
	Port       int
	Timeout    time.Duration
	HTTPClient *http.Client
	OnAuthURL  func(authURL, callbackURL string, expiresAt time.Time)
}

// DiscoverOAuthMetadata fetches /.well-known/oauth-authorization-server from issuer.
func DiscoverOAuthMetadata(ctx context.Context, client *http.Client, issuer string) (OAuthMetadata, error) {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	issuer = strings.TrimRight(strings.TrimSpace(issuer), "/")
	if issuer == "" {
		issuer = DefaultOAuthIssuer
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/oauth-authorization-server", nil)
	if err != nil {
		return OAuthMetadata{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return OAuthMetadata{}, fmt.Errorf("notion oauth discovery: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return OAuthMetadata{}, fmt.Errorf("notion oauth discovery: status %d", resp.StatusCode)
	}
	var meta OAuthMetadata
	if err := json.Unmarshal(body, &meta); err != nil {
		return OAuthMetadata{}, fmt.Errorf("notion oauth discovery: decode: %w", err)
	}
	if meta.AuthorizationEndpoint == "" || meta.TokenEndpoint == "" {
		return OAuthMetadata{}, errors.New("notion oauth discovery: missing authorization_endpoint or token_endpoint")
	}
	return meta, nil
}

// RegisterOAuthClient performs RFC 7591 dynamic client registration.
func RegisterOAuthClient(ctx context.Context, client *http.Client, regEndpoint, redirectURI string) (clientID, clientSecret string, err error) {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	payload := map[string]any{
		"client_name":                "Fennec",
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, regEndpoint, bytes.NewReader(raw))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("notion oauth register: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("notion oauth register: status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var reg struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.Unmarshal(body, &reg); err != nil {
		return "", "", fmt.Errorf("notion oauth register: decode: %w", err)
	}
	if strings.TrimSpace(reg.ClientID) == "" {
		return "", "", errors.New("notion oauth register: empty client_id")
	}
	return strings.TrimSpace(reg.ClientID), strings.TrimSpace(reg.ClientSecret), nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

func exchangeOAuthToken(ctx context.Context, client *http.Client, tokenEndpoint string, form url.Values) (tokenResponse, error) {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("notion oauth token: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var tr tokenResponse
	_ = json.Unmarshal(body, &tr)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if tr.Error == "invalid_grant" || resp.StatusCode == http.StatusUnauthorized {
			return tr, &AuthError{Reason: "oauth token rejected: " + strings.TrimSpace(tr.Error+" "+tr.ErrorDesc)}
		}
		return tr, fmt.Errorf("notion oauth token: status %d: %s", resp.StatusCode, strings.TrimSpace(tr.Error+" "+tr.ErrorDesc))
	}
	if strings.TrimSpace(tr.AccessToken) == "" {
		return tr, errors.New("notion oauth token: empty access_token")
	}
	return tr, nil
}

// StartOAuthFlow initiates a PKCE OAuth 2.1 authorization flow against Notion MCP,
// starts a local 127.0.0.1 callback listener, waits for the user to approve,
// exchanges the authorization code, and saves the resulting config.
func StartOAuthFlow(ctx context.Context, opts OAuthFlowOptions) (Config, error) {
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	issuer := strings.TrimRight(strings.TrimSpace(opts.Issuer), "/")
	if issuer == "" {
		issuer = DefaultOAuthIssuer
	}
	mcpURL := strings.TrimRight(strings.TrimSpace(opts.MCPURL), "/")
	if mcpURL == "" {
		mcpURL = DefaultMCPURL
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}

	meta, err := DiscoverOAuthMetadata(ctx, client, issuer)
	if err != nil {
		return Config{}, err
	}
	if meta.RegistrationEndpoint == "" {
		return Config{}, errors.New("notion oauth: server does not expose registration_endpoint")
	}

	addr := fmt.Sprintf("127.0.0.1:%d", opts.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return Config{}, fmt.Errorf("notion oauth: listen %s: %w", addr, err)
	}
	defer ln.Close()

	redirectURI := fmt.Sprintf("http://%s/callback", ln.Addr().String())
	clientID, clientSecret, err := RegisterOAuthClient(ctx, client, meta.RegistrationEndpoint, redirectURI)
	if err != nil {
		return Config{}, err
	}

	verifier, err := randomURLSafe(32)
	if err != nil {
		return Config{}, err
	}
	state, err := randomURLSafe(24)
	if err != nil {
		return Config{}, err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	authURL := meta.AuthorizationEndpoint + "?" + q.Encode()

	type callbackResult struct {
		code string
		err  error
	}
	resultCh := make(chan callbackResult, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if errParam := strings.TrimSpace(query.Get("error")); errParam != "" {
			desc := strings.TrimSpace(query.Get("error_description"))
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<html><body><h2>Notion authorization failed</h2><p>You can close this tab and return to Fennec.</p></body></html>")
			select {
			case resultCh <- callbackResult{err: fmt.Errorf("notion oauth callback error: %s %s", errParam, desc)}:
			default:
			}
			return
		}
		gotState := strings.TrimSpace(query.Get("state"))
		code := strings.TrimSpace(query.Get("code"))
		if gotState != state || code == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<html><body><h2>Invalid authorization response</h2><p>Please retry from Fennec.</p></body></html>")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "<html><body><h2>Notion connected to Fennec</h2><p>Authorization succeeded. You can close this tab and return to Fennec.</p></body></html>")
		select {
		case resultCh <- callbackResult{code: code}:
		default:
		}
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		_ = srv.Serve(ln)
	}()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	expiresAt := time.Now().Add(timeout)
	if opts.OnAuthURL != nil {
		opts.OnAuthURL(authURL, redirectURI, expiresAt)
	}

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var cb callbackResult
	select {
	case cb = <-resultCh:
	case <-waitCtx.Done():
		return Config{}, errors.New("notion oauth: timed out waiting for user authorization")
	}
	if cb.err != nil {
		return Config{}, cb.err
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", cb.code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", clientID)
	form.Set("code_verifier", verifier)
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	tr, err := exchangeOAuthToken(ctx, client, meta.TokenEndpoint, form)
	if err != nil {
		return Config{}, err
	}

	// Preserve existing watch targets if a config already exists.
	existing, _ := LoadConfig(opts.ConfigPath)
	existing.AuthMode = AuthModeMCPOAuth
	existing.MCPURL = mcpURL
	existing.OAuthIssuer = issuer
	existing.ClientID = clientID
	existing.ClientSecret = clientSecret
	existing.AccessToken = tr.AccessToken
	if tr.RefreshToken != "" {
		existing.RefreshToken = tr.RefreshToken
	}
	if tr.ExpiresIn > 0 {
		existing.ExpiresAt = time.Now().UTC().Add(time.Duration(tr.ExpiresIn) * time.Second).Format(time.RFC3339)
	} else {
		existing.ExpiresAt = ""
	}

	if opts.ConfigPath != "" {
		if err := SaveConfig(opts.ConfigPath, existing); err != nil {
			return Config{}, err
		}
	}
	return existing, nil
}

// RefreshOAuthToken exchanges cfg.RefreshToken for a fresh access token and persists cfg.
func RefreshOAuthToken(ctx context.Context, client *http.Client, cfg Config, configPath string) (Config, error) {
	if strings.TrimSpace(cfg.RefreshToken) == "" {
		return cfg, &AuthError{Reason: "no refresh_token available"}
	}
	if strings.TrimSpace(cfg.ClientID) == "" {
		return cfg, &AuthError{Reason: "no oauth client_id available"}
	}
	meta, err := DiscoverOAuthMetadata(ctx, client, cfg.OAuthIssuer)
	if err != nil {
		return cfg, err
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", cfg.RefreshToken)
	form.Set("client_id", cfg.ClientID)
	if cfg.ClientSecret != "" {
		form.Set("client_secret", cfg.ClientSecret)
	}
	tr, err := exchangeOAuthToken(ctx, client, meta.TokenEndpoint, form)
	if err != nil {
		return cfg, err
	}
	cfg.AccessToken = tr.AccessToken
	if tr.RefreshToken != "" {
		cfg.RefreshToken = tr.RefreshToken
	}
	if tr.ExpiresIn > 0 {
		cfg.ExpiresAt = time.Now().UTC().Add(time.Duration(tr.ExpiresIn) * time.Second).Format(time.RFC3339)
	}
	if configPath != "" {
		if err := SaveConfig(configPath, cfg); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

func randomURLSafe(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
