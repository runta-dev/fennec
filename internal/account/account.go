// Package account owns the device-login lifecycle. Tokens never appear in snapshots.
package account

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/telemetry"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Credentials interface {
	Read(context.Context) (string, error)
	Write(context.Context, string) error
	Delete(context.Context) error
}

var ErrNotFound = errors.New("credential not found")

type Snapshot struct {
	EmailCode      bool      `json:"email_code,omitempty"`
	EmailVerifying bool      `json:"email_verifying,omitempty"`
	Revision       uint64    `json:"revision"`
	Epoch          uint64    `json:"epoch"`
	Status         string    `json:"status"`
	UserCode       string    `json:"user_code,omitempty"`
	URL            string    `json:"verification_url,omitempty"`
	ExpiresAt      time.Time `json:"expires_at,omitempty"`
	Error          string    `json:"error,omitempty"`
	// Detail is what the sign-in provider said about Error, when it said
	// anything (Supabase's error_description); never a token.
	Detail string `json:"detail,omitempty"`
	// PollError says why the last token poll got no answer while Status is
	// "authorizing": "network" (Runta was not reached) or "server" (Runta
	// answered 5xx, 429 or 408). Polling goes on; it is empty again once a
	// poll is answered, so a waiting screen can say what is wrong (FEN-1282).
	PollError string `json:"poll_error,omitempty"`
}

type Manager struct {
	native *nativeAttempt
	// login is the sign-in in progress, timed for telemetry (FEN-785).
	login         loginTiming
	mu            sync.Mutex
	credentialsMu sync.Mutex
	// Credential operations are serialized with epoch changes to prevent stale
	// authorization responses from restoring credentials after logout.
	credentials Credentials
	endpoint    string
	dashboard   string
	http        *http.Client
	parent      context.Context
	session     context.Context
	cancel      context.CancelFunc
	state       Snapshot
	token       string
	// machine is the paired self-hosted computer while Status is StatusPaired.
	machine  string
	changed  chan struct{}
	revision uint64

	// forgetRejected also deletes a credential the server rejected (the
	// iPhone), so it can't come back signed in at the next launch.
	forgetRejected bool

	// The signed-in identity (/v2/me), shared by profile and billing.
	meMu             sync.Mutex
	meCache          meEntry
	noticeDismissals map[string]map[string]bool
	noticePath       string
	planMutation     sync.Mutex

	// onlineCheck probes local route availability before starting sign-in (FEN-1085).
	onlineCheck func() bool
}

func New(ctx context.Context, credentials Credentials, endpoint string) *Manager {
	trimmed := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	return &Manager{
		parent:      ctx,
		credentials: credentials,
		endpoint:    trimmed,
		dashboard:   deriveDashboardURL(trimmed),
		http:        &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		state:       Snapshot{Status: "signed_out"},
		changed:     make(chan struct{}),
	}
}

func deriveDashboardURL(endpoint string) string {
	parsed, err := url.Parse(endpoint)
	if err == nil && parsed.Scheme == "https" && strings.HasPrefix(parsed.Hostname(), "api.") {
		zone := strings.TrimPrefix(parsed.Hostname(), "api.")
		if zone != "" {
			return "https://dashboard." + zone
		}
	}
	return "https://dashboard.runta.com"
}

func (m *Manager) Endpoint() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.endpoint
}

func (m *Manager) DashboardURL() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dashboard != "" {
		return m.dashboard
	}
	return deriveDashboardURL(m.endpoint)
}

// SetEndpoint switches the active Runta API and Dashboard origins and restores
// any saved credential for that environment under a fresh session epoch.
func (m *Manager) SetEndpoint(ctx context.Context, endpoint, dashboard string) error {
	trimmed := strings.TrimRight(strings.TrimSpace(endpoint), "/")
	dash := strings.TrimRight(strings.TrimSpace(dashboard), "/")
	if dash == "" {
		dash = deriveDashboardURL(trimmed)
	}
	m.credentialsMu.Lock()
	defer m.credentialsMu.Unlock()
	m.mu.Lock()
	if m.endpoint == trimmed && m.dashboard == dash {
		m.mu.Unlock()
		return nil
	}
	m.endpoint = trimmed
	m.dashboard = dash
	// A paired self-hosted computer does not depend on the Runta environment.
	if m.state.Status == StatusPaired {
		m.mu.Unlock()
		return nil
	}
	_, epoch := m.resetLocked("restoring")
	m.mu.Unlock()

	token, err := m.credentials.Read(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Epoch != epoch {
		return nil
	}
	if errors.Is(err, ErrNotFound) || token == "" {
		m.state.Status = "signed_out"
		m.notifyLocked()
		return nil
	}
	if err != nil {
		m.state.Status = "signed_out"
		m.state.Error = "credentials_unavailable"
		m.notifyLocked()
		return err
	}
	m.state.Status = "authorized"
	m.token = token
	m.notifyLocked()
	return nil
}
func (m *Manager) notifyLocked() {
	m.revision++
	m.state.Revision = m.revision
	close(m.changed)
	m.changed = make(chan struct{})
}
func (m *Manager) Snapshot() Snapshot { m.mu.Lock(); defer m.mu.Unlock(); return m.state }
func (m *Manager) Token() (string, uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.token, m.state.Epoch
}
func (m *Manager) Changes() <-chan struct{} { m.mu.Lock(); defer m.mu.Unlock(); return m.changed }
func (m *Manager) resetLocked(status string) (context.Context, uint64) {
	m.native = nil
	if m.cancel != nil {
		m.cancel()
	}
	ctx, cancel := context.WithCancel(m.parent)
	m.session = ctx
	m.cancel = cancel
	m.state = Snapshot{Epoch: m.state.Epoch + 1, Status: status}
	// Signed out or signing in again: events stop carrying the old account.
	telemetry.SetUser("")
	m.token = ""
	m.machine = ""
	m.notifyLocked()
	return ctx, m.state.Epoch
}

// Session returns the principal-scoped context, invalidated by logout, unpairing
// or replacement, with the active principal and its epoch. Only daemon code may
// use a principal's token; it must never enter a public response.
func (m *Manager) Session() (context.Context, Principal, uint64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	principal, ok := m.principalLocked()
	return m.session, principal, m.state.Epoch, ok
}
func (m *Manager) Restore(ctx context.Context) error {
	m.credentialsMu.Lock()
	defer m.credentialsMu.Unlock()
	m.mu.Lock()
	if m.state.Status != "signed_out" {
		m.mu.Unlock()
		return nil
	}
	_, epoch := m.resetLocked("restoring")
	m.mu.Unlock()
	token, err := m.credentials.Read(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Epoch != epoch {
		return nil
	}
	if errors.Is(err, ErrNotFound) {
		m.state.Status = "signed_out"
		m.notifyLocked()
		return nil
	}
	if err != nil {
		m.state.Status = "signed_out"
		m.state.Error = "credentials_unavailable"
		m.notifyLocked()
		return err
	}
	if token == "" {
		m.state.Status = "signed_out"
		m.notifyLocked()
		return ErrNotFound
	}
	m.state.Status = "authorized"
	m.token = token
	m.notifyLocked()
	return nil
}
func (m *Manager) Logout(ctx context.Context) error {
	m.credentialsMu.Lock()
	defer m.credentialsMu.Unlock()
	if err := m.credentials.Delete(ctx); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Signing out of Runta removes its credential but does not unpair a
	// self-hosted computer; only Unpair ends that principal.
	if m.state.Status == StatusPaired {
		return nil
	}
	m.resetLocked("signed_out")
	return nil
}
func (m *Manager) Login() Snapshot {
	state, _ := m.LoginMethod("")
	return state
}

// LoginMethod selects a hosted sign-in method without changing the device
// credential protocol. The dashboard performs PKCE/OTP and organization consent.
func (m *Manager) LoginMethod(method string) (Snapshot, error) {
	if method != "" && method != "google" && method != "github" && method != "email" {
		return m.Snapshot(), errors.New("unsupported sign-in method")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Status == StatusPaired {
		return m.state, ErrSelfHostedPaired
	}
	if m.state.Status == "authorizing" || m.state.Status == "authorized" {
		return m.state, nil
	}
	ctx, epoch := m.resetLocked("authorizing")
	m.beginLoginLocked(epoch, method)
	go m.authorizeMethod(ctx, epoch, method)
	return m.state, nil
}

// Reauthenticate starts a new device flow even when a cached token left the
// public state authorized. Preserve the stored credential until replacement
// succeeds; cancellation or refusal must not erase uninstall recovery access.
func (m *Manager) Reauthenticate(requests ...context.Context) Snapshot {
	m.mu.Lock()
	if m.state.Status == "authorizing" || m.state.Status == StatusPaired {
		state := m.state
		m.mu.Unlock()
		return state
	}
	epochAtRequest := m.state.Epoch
	m.mu.Unlock()
	request := m.parent
	if len(requests) > 0 {
		request = requests[0]
	}
	for !m.credentialsMu.TryLock() {
		select {
		case <-request.Done():
			return m.Snapshot()
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer m.credentialsMu.Unlock()
	if request.Err() != nil {
		return m.Snapshot()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Status == "authorizing" || m.state.Epoch != epochAtRequest {
		return m.state
	}
	ctx, epoch := m.resetLocked("authorizing")
	go m.authorize(ctx, epoch)
	return m.state
}

// RejectCredential invalidates only the session that made the rejected request.
// A late 401 must never sign out a newer login, even if a server reused a token.
func (m *Manager) RejectCredential(token string, epoch uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Status != "authorized" || m.state.Epoch != epoch || m.token != token {
		return
	}
	m.resetLocked("signed_out")
	m.state.Error = "session_expired"
	m.notifyLocked()
	if m.forgetRejected {
		go m.forgetCredential()
	}
}

// ForgetRejectedCredentials makes a rejected credential leave storage too.
func (m *Manager) ForgetRejectedCredentials() {
	m.mu.Lock()
	m.forgetRejected = true
	m.mu.Unlock()
}

// forgetCredential deletes the stored credential unless a new sign-in has
// started or finished since it was rejected.
func (m *Manager) forgetCredential() {
	m.credentialsMu.Lock()
	defer m.credentialsMu.Unlock()
	m.mu.Lock()
	idle := m.token == "" && m.state.Status == "signed_out"
	m.mu.Unlock()
	if idle {
		_ = m.credentials.Delete(context.Background())
	}
}

// CancelAuthorization drains credential writes before stopping an outstanding
// login. Uninstall must not leave a late device-flow response recreating the
// Keychain item after local credentials have been removed.
func (m *Manager) CancelAuthorization(ctx context.Context) error {
	for !m.credentialsMu.TryLock() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer m.credentialsMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Status == "authorizing" {
		m.endLoginLocked(m.state.Epoch, "canceled")
		m.resetLocked("signed_out")
	}
	return nil
}
func (m *Manager) fail(epoch uint64, code string) { m.failDetail(epoch, code, "") }

// FailLogin ends the sign-in in progress with code and detail, for failures
// only the app sees (the sign-in window's error, a callback it can't use).
// Unlike CancelAuthorization, which reports a plain sign-out, the error stays
// in the state the app watches, so it is shown rather than overwritten.
func (m *Manager) FailLogin(code, detail string) {
	m.mu.Lock()
	epoch, active := m.state.Epoch, m.state.Status == "authorizing"
	m.mu.Unlock()
	if active {
		m.failDetail(epoch, code, detail)
	}
}

func (m *Manager) failDetail(epoch uint64, code, detail string) {
	if len(detail) > 300 {
		detail = detail[:300]
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Epoch != epoch {
		return
	}
	m.endLoginLocked(epoch, code)
	m.state.Status = "signed_out"
	m.native = nil
	m.state.Error = code
	m.state.Detail = detail
	m.state.UserCode = ""
	m.state.URL = ""
	m.state.EmailCode = false
	m.state.EmailVerifying = false
	m.notifyLocked()
}
func (m *Manager) post(ctx context.Context, path string, body any, out any) (int, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	m.mu.Lock()
	endpoint := m.endpoint
	m.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint+"/v2/auth/device/"+path, bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := m.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	return response.StatusCode, json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(out)
}

// SetOnlineCheck configures an optional local route probe used to fail
// non-loopback sign-in attempts immediately when the system has no network
// route (FEN-1085).
func (m *Manager) SetOnlineCheck(fn func() bool) {
	m.mu.Lock()
	m.onlineCheck = fn
	m.mu.Unlock()
}

func (m *Manager) endpointReachable() bool {
	m.mu.Lock()
	check := m.onlineCheck
	endpoint := m.endpoint
	m.mu.Unlock()
	if check == nil || isLoopbackEndpoint(endpoint) {
		return true
	}
	return check()
}

func isLoopbackEndpoint(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// authorizationTimeout bounds the initial device-code request so starting
// sign-in while packets are dropped or DNS stalls reports a network error in a
// few seconds instead of waiting 20 s (FEN-1085). Token polling keeps the
// longer client timeout and survives drops until the code expires (FEN-662).
var authorizationTimeout = 5 * time.Second

func (m *Manager) authorize(ctx context.Context, epoch uint64) {
	m.authorizeMethod(ctx, epoch, "")
}

func (m *Manager) authorizeMethod(ctx context.Context, epoch uint64, method string) {
	if !m.endpointReachable() {
		m.fail(epoch, "network_unavailable")
		return
	}
	var authorization struct {
		Data struct {
			DeviceCode string    `json:"device_code"`
			UserCode   string    `json:"user_code"`
			URL        string    `json:"verification_uri_complete"`
			Interval   float64   `json:"interval"`
			ExpiresAt  time.Time `json:"expires_at"`
		} `json:"data"`
	}
	appURL := m.DashboardURL()
	wantDash, _ := url.Parse(appURL)
	wantHost := "dashboard.runta.com"
	if wantDash != nil && wantDash.Host != "" {
		wantHost = wantDash.Host
	}
	reqCtx, reqCancel := context.WithTimeout(ctx, authorizationTimeout)
	status, err := m.post(reqCtx, "authorization", map[string]string{"client_id": "runta_crew", "device_name": "Fennec", "app_url": appURL}, &authorization)
	reqCancel()
	if ctx.Err() != nil {
		return
	}
	if err != nil && (status == 0 || errors.Is(err, context.DeadlineExceeded)) {
		// The request never reached Runta (no internet, DNS, timeout):
		// say so instead of a generic failed sign-in (FEN-662, FEN-1085).
		m.fail(epoch, "network_unavailable")
		return
	}
	data := authorization.Data
	link, parseErr := url.Parse(data.URL)
	if err != nil || status < 200 || status >= 300 || data.DeviceCode == "" || data.UserCode == "" || parseErr != nil || link.Scheme != "https" || link.Host != wantHost || link.User != nil {
		m.fail(epoch, "authorization_failed")
		return
	}
	expiry := data.ExpiresAt
	limit := time.Now().Add(10 * time.Minute)
	if expiry.IsZero() || expiry.After(limit) {
		expiry = limit
	}
	ctx, cancel := context.WithDeadline(ctx, expiry)
	defer cancel()
	m.mu.Lock()
	if m.state.Epoch != epoch {
		m.mu.Unlock()
		return
	}
	m.state.UserCode = data.UserCode
	m.state.URL = data.URL
	if method != "" {
		query := link.Query()
		query.Set("method", method)
		link.RawQuery = query.Encode()
		m.state.URL = link.String()
	}
	m.state.ExpiresAt = expiry
	m.notifyLocked()
	m.mu.Unlock()
	m.pollToken(ctx, epoch, data.DeviceCode, time.Duration(data.Interval*float64(time.Second)))
}

// Redeem signs in with a device code another signed-in client started and the
// user approved (Fennec's Mac panel shows it as a QR code). It polls the same
// token endpoint as Login and reports through the same snapshot states.
func (m *Manager) Redeem(deviceCode string) Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if deviceCode == "" || m.state.Status == "authorized" || m.state.Status == StatusPaired {
		return m.state
	}
	ctx, epoch := m.resetLocked("authorizing")
	go func() {
		// Device authorizations live 15 minutes on the server.
		ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		// The code may already be approved in the browser: check once right away.
		m.pollTokenFrom(ctx, epoch, deviceCode, 0, 0)
	}()
	return m.state
}

// setPollError publishes why token polls for epoch go unanswered ("" once
// one is answered), only when that changes.
func (m *Manager) setPollError(epoch uint64, kind string) {
	m.mu.Lock()
	if m.state.Epoch == epoch && m.state.Status == "authorizing" && m.state.PollError != kind {
		m.state.PollError = kind
		m.notifyLocked()
	}
	m.mu.Unlock()
}

// minPollInterval is the server's minimum between token polls (a variable
// so tests can poll faster).
var minPollInterval = 5 * time.Second

func (m *Manager) pollToken(ctx context.Context, epoch uint64, deviceCode string, interval time.Duration) {
	if interval < minPollInterval {
		interval = minPollInterval
	}
	m.pollTokenFrom(ctx, epoch, deviceCode, interval, interval)
}

// pollTokenFrom waits first before the first request, then interval (at
// least the server's 5 seconds) between requests.
func (m *Manager) pollTokenFrom(ctx context.Context, epoch uint64, deviceCode string, first, interval time.Duration) {
	if interval < minPollInterval {
		interval = minPollInterval
	}
	m.loginPolling(epoch)
	wait := first
	for {
		timer := time.NewTimer(wait)
		wait = interval
		select {
		case <-ctx.Done():
			timer.Stop()
			m.fail(epoch, "authorization_expired")
			return
		case <-timer.C:
		}
		var response struct {
			Token    string  `json:"access_token"`
			Error    string  `json:"error"`
			Interval float64 `json:"interval"`
		}
		status, err := m.post(ctx, "token", map[string]string{"device_code": deviceCode}, &response)
		if err != nil {
			// The code's deadline can pass while this request is in flight;
			// that is the same expiry as one between polls (FEN-633), not
			// a failed sign-in.
			if ctx.Err() != nil {
				m.fail(epoch, "authorization_expired")
				return
			}
			// A dropped connection (Wi-Fi blip, waking from sleep) while the
			// person approves in the browser: keep the code and poll again
			// until it expires, instead of ending the sign-in (FEN-662).
			if status == 0 || errors.Is(err, context.DeadlineExceeded) || (status < 500 && errors.Is(err, io.ErrUnexpectedEOF)) {
				m.setLoginTimeoutReason(epoch, loginTimeoutPollNetwork)
				m.setPollError(epoch, "network")
			} else {
				m.setLoginTimeoutReason(epoch, loginTimeoutOther)
				m.setPollError(epoch, "server")
			}
			continue
		}
		m.loginPollAnswered(epoch)
		if status >= 500 || status == http.StatusTooManyRequests || status == http.StatusRequestTimeout {
			m.setLoginTimeoutReason(epoch, loginTimeoutOther)
			m.setPollError(epoch, "server")
			continue
		}
		m.setPollError(epoch, "")
		if status >= 200 && status < 300 && response.Token != "" {
			m.credentialsMu.Lock()
			defer m.credentialsMu.Unlock()
			m.mu.Lock()
			if m.state.Epoch != epoch || ctx.Err() != nil {
				m.mu.Unlock()
				return
			}
			m.mu.Unlock()
			if err := saveLoginCredentials(ctx, m.credentials, response.Token); err != nil {
				m.fail(epoch, "credential_save_failed")
				return
			}
			m.mu.Lock()
			m.token = response.Token
			m.state = Snapshot{Epoch: epoch, Status: "authorized"}
			m.endLoginLocked(epoch, "")
			m.notifyLocked()
			m.mu.Unlock()
			return
		}
		switch response.Error {
		case "approved_access_required", "access_approval_required":
			m.fail(epoch, "access_approval_required")
			return
		case "account_access_blocked":
			m.fail(epoch, "account_access_blocked")
			return
		case "authorization_pending":
			m.setLoginTimeoutReason(epoch, loginTimeoutCodeExpired)
		case "slow_down":
			m.setLoginTimeoutReason(epoch, loginTimeoutCodeExpired)
			interval += 5 * time.Second
			if hinted := time.Duration(response.Interval * float64(time.Second)); hinted > interval {
				interval = hinted
			}
			wait = interval
		case "access_denied":
			m.fail(epoch, "access_denied")
			return
		case "expired_token":
			m.setLoginTimeoutReason(epoch, loginTimeoutCodeExpired)
			m.fail(epoch, "authorization_expired")
			return
		default:
			m.fail(epoch, "authorization_failed")
			return
		}
	}
}
