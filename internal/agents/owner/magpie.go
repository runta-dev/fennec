package owner

import (
	"fennec/internal/board"
	"fennec/internal/telemetry"

	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The owner agent is bound to Magpie (FEN-314): every model call it makes
// goes to the cloud computer's Magpie gateway, never to Anthropic, a
// subscription login or another provider. This is enforced here, not in
// configuration:
//
//   - the endpoint is the constant MagpieURL; nothing reads it from the
//     environment or settings, and checkMagpieURL refuses anything that is
//     not plain http to 127.0.0.1:3425/v1, at the runner's start and before
//     every call;
//   - the HTTP client ignores proxy settings, follows no redirects, and its
//     dialer refuses to connect anywhere but 127.0.0.1:3425;
//   - before its first call (and after Magpie was unreachable) it checks the
//     listener is Magpie: /v1/models must list the model with Magpie's
//     magpie_label;
//   - there is no other model path: the owner agent no longer starts Claude
//     Code. When Magpie can't be reached the run fails visibly and is
//     retried later (Runner.Run); it never switches upstream.

// MagpieURL is Magpie's OpenAI-compatible API on the cloud computer, the
// only endpoint the owner agent may call.
const MagpieURL = "http://127.0.0.1:3425/v1"

// magpieAddr is the one address the client dials.
const magpieAddr = "127.0.0.1:3425"

// The owner agent's models are Magpie routes, picked per run (model.go,
// FEN-485, FEN-650): one per provider Magpie lists, in the person's order.

// callTimeout bounds one model call.
const callTimeout = 10 * time.Minute

// ErrNotMagpie is an endpoint, or a listener, that is not Magpie.
var ErrNotMagpie = errors.New("not the Magpie gateway")

// errUnavailable is Magpie not answering: not running, or not yet up.
var errUnavailable = errors.New("Magpie is unavailable")

// errNoModel is Magpie answering with none of the owner's models: no agent
// account or API key it can use has reached the cloud computer (FEN-902).
// The runner keeps the messages, tells the person to sign in, and tries
// again until a sign-in arrives.
var errNoModel error = noModelError{}

type noModelError struct{}

func (noModelError) Error() string         { return "Magpie has no model the owner agent can use" }
func (noModelError) TelemetryKind() string { return "no_model" }

// checkMagpieURL accepts only Magpie's endpoint.
func checkMagpieURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Host != magpieAddr || strings.TrimRight(u.Path, "/") != "/v1" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%w: the owner agent may only call %s, not %q", ErrNotMagpie, MagpieURL, raw)
	}
	return nil
}

// Magpie is the owner agent's model client.
type Magpie struct {
	serviceEndpoint string
	serviceToken    string
	authorize       func() error
	// url is MagpieURL; tests set another one to check it is refused.
	url string
	// models are the models the owner agent may run on before Magpie's
	// list is read (FEN-485); afterwards one per provider of the list
	// (options, FEN-650). nil is model alone.
	models []string
	// options are the models of Magpie's list the owner agent may run on,
	// one per provider (board.ModelOptions); set with listed.
	options atomic.Pointer[[]string]
	// order is the providers in the person's order (board ModelOrder,
	// read per run); nil is board.DefaultModelOrder.
	order func() []string
	// model is the one a call without a model of its own uses, and the
	// only one when models is nil.
	model  string
	client *http.Client
	// verified is set once the listener proved to be Magpie.
	verified atomic.Bool
	// listed are the models Magpie's /v1/models names, with their names
	// and pricing (FEN-420), read with the check that the listener is
	// Magpie; nil until then.
	listed atomic.Pointer[map[string]listedModel]
	// down are the models whose call failed, and when (FEN-485).
	downMu sync.Mutex
	down   map[string]time.Time
	// current is the model the last run took.
	current atomic.Pointer[string]
	// noted is the model last recorded for Settings (Runner.noteModel).
	noted atomic.Pointer[string]
}

// listedModel is one model of Magpie's list.
type listedModel struct {
	name   string
	prices *Prices
	input  float64 // dollars per input token
}

// NewMagpie is the client the thread service's runner uses.
func NewMagpie() *Magpie {
	return &Magpie{url: MagpieURL, models: OwnerModels, model: OwnerModels[0], client: magpieClient(magpieDial)}
}

// candidates are the models a run may take.
func (m *Magpie) candidates() []string {
	if m.serviceEndpoint != "" {
		return []string{m.model}
	}
	if len(m.models) > 0 {
		if o := m.options.Load(); o != nil && len(*o) > 0 {
			return *o
		}
		return m.models
	}
	return []string{m.model}
}

// orderNow is the person's model order now.
func (m *Magpie) orderNow() []string {
	if m.order == nil {
		return nil
	}
	return m.order()
}

// state is what the model choice knows of a model: whether Magpie lists it
// (unknown before the first check: taken as listed) and whether it failed
// lately.
func (m *Magpie) state(model string, now time.Time) modelState {
	var s modelState
	if l := m.listed.Load(); l != nil {
		_, ok := (*l)[model]
		s.unlisted = !ok
	}
	m.downMu.Lock()
	at, ok := m.down[model]
	m.downMu.Unlock()
	s.down = ok && now.Sub(at) < modelDownFor
	return s
}

// failed passes a model over for modelDownFor.
func (m *Magpie) failed(model string, now time.Time) {
	m.downMu.Lock()
	defer m.downMu.Unlock()
	if m.down == nil {
		m.down = map[string]time.Time{}
	}
	m.down[model] = now
}

// choose is the model for a run, by the quota u (model.go).
func (m *Magpie) choose(u *Usage, now time.Time) modelChoice {
	c := chooseModel(m.candidates(), m.orderNow(), func(id string) modelState { return m.state(id, now) }, u, now)
	if c.Model == "" {
		c.Model = m.model
	}
	m.current.Store(&c.Model)
	return c
}

// Current is the model the last run took; before any, the first choice.
func (m *Magpie) Current() string {
	if m == nil {
		return ""
	}
	if c := m.current.Load(); c != nil {
		return *c
	}
	if o := orderedModels(m.candidates(), m.orderNow()); len(o) > 0 {
		return o[0]
	}
	return m.model
}

// pricesFor is a model's pricing as Magpie lists it; nil when it lists
// none (or before the first check).
func (m *Magpie) pricesFor(model string) *Prices {
	if l := m.listed.Load(); l != nil {
		return (*l)[model].prices
	}
	return nil
}

// inputPrice is a model's listed dollars per input token; 0 unknown.
func (m *Magpie) inputPrice(model string) float64 {
	if l := m.listed.Load(); l != nil {
		return (*l)[model].input
	}
	return 0
}

// nameOf is a model's name as Magpie lists it, else its id.
func (m *Magpie) nameOf(model string) string {
	if l := m.listed.Load(); l != nil {
		if d := (*l)[model]; d.name != "" {
			return d.name
		}
	}
	return model
}

// magpieDial is the client's only way to connect: to Magpie.
func magpieDial(ctx context.Context, network, addr string) (net.Conn, error) {
	if addr != magpieAddr {
		return nil, fmt.Errorf("%w: refusing to connect to %s", ErrNotMagpie, addr)
	}
	return (&net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, network, addr)
}

func magpieClient(dial func(ctx context.Context, network, addr string) (net.Conn, error)) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:               nil, // never through HTTP(S)_PROXY
			DialContext:         dial,
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     5 * time.Minute,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("%w: refusing a redirect away from Magpie", ErrNotMagpie)
		},
	}
}

// Check is the start-up check: the client is bound to Magpie.
func (m *Magpie) Check() error {
	if m == nil || m.client == nil {
		return fmt.Errorf("%w: no Magpie client", ErrNotMagpie)
	}
	if m.serviceEndpoint != "" {
		return m.authorize()
	}
	return checkMagpieURL(m.url)
}

func (m *Magpie) request(ctx context.Context, method, path string, body []byte) (*http.Request, error) {
	if err := m.Check(); err != nil {
		return nil, err
	}
	endpoint, token := m.url, "magpie"
	if m.serviceEndpoint != "" {
		endpoint, token = m.serviceEndpoint, m.serviceToken
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(endpoint, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	return req, nil
}

// unavailable wraps an error of reaching Magpie at all.
func unavailable(err error) error {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" && !errors.Is(err, ErrNotMagpie) {
		return fmt.Errorf("%w: %w", errUnavailable, err)
	}
	return err
}

// verify checks the listener is Magpie, once until it next goes away. It
// also opens the kept-alive connection the first call reuses.
func (m *Magpie) verify(ctx context.Context) error {
	if m.verified.Load() {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := m.request(cctx, "GET", "/models", nil)
	if err != nil {
		return err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return unavailable(err)
	}
	defer resp.Body.Close()
	var list struct {
		Data []struct {
			board.MagpieModel
			Pricing listedPrices `json:"pricing"`
		} `json:"data"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&list) != nil {
		return fmt.Errorf("%w: %s did not answer like Magpie (%s)", ErrNotMagpie, MagpieURL, resp.Status)
	}
	listed := map[string]listedModel{}
	var models []board.MagpieModel
	for _, d := range list.Data {
		models = append(models, d.MagpieModel)
		if d.Label == "" {
			continue
		}
		lm := listedModel{name: d.Name}
		lm.input, _ = strconv.ParseFloat(d.Pricing.Prompt, 64)
		if p, ok := d.Pricing.prices(); ok {
			if implicitCache(d.ID) {
				p.Write, p.Write1h = 1, 1
			}
			lm.prices = &p
		}
		listed[d.ID] = lm
	}
	var options []string
	for _, o := range board.ModelOptions(models) {
		options = append(options, o.Model)
	}
	m.options.Store(&options)
	for _, id := range m.candidates() {
		if _, ok := listed[id]; ok {
			m.listed.Store(&listed)
			m.verified.Store(true)
			return nil
		}
	}
	return fmt.Errorf("%w: %w: %s lists none of the models %s", errNoModel, ErrNotMagpie, MagpieURL, strings.Join(m.candidates(), ", "))
}

// chatMessage is one message of the OpenAI chat format.
type chatMessage struct {
	Role       string     `json:"role"`
	Content    any        `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatReply struct {
	Usage   *chatUsage `json:"usage"`
	Choices []struct {
		Message struct {
			Content   *string    `json:"content"`
			ToolCalls []toolCall `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    string `json:"code"`
	} `json:"error"`
}

// chatUsage is the usage Magpie returns on chat completions: prompt_tokens
// counts input, cache read and cache write together.
type chatUsage struct {
	Prompt     int `json:"prompt_tokens"`
	Completion int `json:"completion_tokens"`
	Details    struct {
		Cached     int `json:"cached_tokens"`
		CacheWrite int `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details"`
}

// Calls is the usage of model calls, in tokens.
type Calls struct {
	Calls      int `json:"calls"`
	Input      int `json:"input"` // not read from or written to the cache
	CacheRead  int `json:"cache_read"`
	CacheWrite int `json:"cache_write"`
	Output     int `json:"output"`
	ToolCalls  int `json:"tool_calls"`
}

// Add counts one call's usage.
func (c *Calls) Add(u *chatUsage, tools int) {
	c.Calls++
	c.ToolCalls += tools
	if u == nil {
		return
	}
	c.CacheRead += u.Details.Cached
	c.CacheWrite += u.Details.CacheWrite
	c.Input += max(0, u.Prompt-u.Details.Cached-u.Details.CacheWrite)
	c.Output += u.Completion
}

// Plus is c and d together.
func (c Calls) Plus(d Calls) Calls {
	return Calls{c.Calls + d.Calls, c.Input + d.Input, c.CacheRead + d.CacheRead, c.CacheWrite + d.CacheWrite, c.Output + d.Output, c.ToolCalls + d.ToolCalls}
}

// Prompt is every prompt token of the calls.
func (c Calls) Prompt() int { return c.Input + c.CacheRead + c.CacheWrite }

// chat makes one model call through Magpie. sent, when set, gets the
// moment the request was written to the connection. session, when set,
// names the owner agent's conversation to Magpie (X-Magpie-Session): it
// keeps the conversation on one account, whose cache it wrote, and tells
// its calls apart in Magpie's usage log.
func (m *Magpie) chat(ctx context.Context, messages []chatMessage, tools []map[string]any, sent func(time.Time)) (chatReply, error) {
	return m.chatIn(ctx, "", "", messages, tools, sent)
}

// chatIn is chat on model ("" is m.model) in a named conversation.
func (m *Magpie) chatIn(ctx context.Context, model, session string, messages []chatMessage, tools []map[string]any, sent func(time.Time)) (chatReply, error) {
	var reply chatReply
	if err := m.verify(ctx); err != nil {
		return reply, err
	}
	if model == "" {
		model = m.model
	}
	if l := m.listed.Load(); l != nil {
		if _, ok := (*l)[model]; !ok {
			return reply, &modelError{model: model, err: fmt.Errorf("Magpie lists no model %s", model)}
		}
	}
	body, err := json.Marshal(map[string]any{"model": model, "messages": messages, "tools": tools, "max_tokens": 16000})
	if err != nil {
		return reply, err
	}
	for attempt := 0; ; attempt++ {
		attemptStarted := time.Now()
		cctx, cancel := context.WithTimeout(ctx, callTimeout)
		if sent != nil {
			cctx = httptrace.WithClientTrace(cctx, &httptrace.ClientTrace{WroteRequest: func(httptrace.WroteRequestInfo) { sent(time.Now()) }})
		}
		req, err := m.request(cctx, "POST", "/chat/completions", body)
		if err != nil {
			cancel()
			return reply, err
		}
		if session != "" {
			req.Header.Set("X-Magpie-Session", session)
		}
		resp, err := m.client.Do(req)
		if err != nil {
			cancel()
			if err = unavailable(err); errors.Is(err, errUnavailable) {
				m.verified.Store(false) // check it again when it is back
			}
			return reply, err
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		cancel()
		if err != nil {
			return reply, err
		}
		if resp.StatusCode == http.StatusOK {
			if err := json.Unmarshal(data, &reply); err != nil {
				return reply, &modelError{model: model, err: fmt.Errorf("Magpie's answer: %v", err)}
			}
			if reply.Error != nil {
				code := reply.Error.Code
				if code == "" {
					code = reply.Error.Type
				}
				return reply, &modelError{model: model, code: code, err: errors.New(reply.Error.Message)}
			}
			if len(reply.Choices) == 0 {
				return reply, &modelError{model: model, err: errors.New("Magpie's answer has no choices")}
			}
			return reply, nil
		}
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		if !retry || attempt >= 2 {
			return reply, &modelError{model: model, status: resp.StatusCode, err: fmt.Errorf("Magpie: %s: %s", resp.Status, oneLine(string(data), 300))}
		}
		delay := time.Duration(1+attempt*3) * time.Second
		for _, trace := range tracesIn(ctx).snapshot() {
			fields := trace.Fields()
			fields["attempts"], fields["retry_delay_ms"] = attempt+1, delay.Milliseconds()
			telemetry.Lifecycle("owner_model_retry", attemptStarted, &modelError{status: resp.StatusCode, err: errors.New("provider retry")}, fields)
		}
		sent = nil
		select {
		case <-ctx.Done():
			return reply, ctx.Err()
		case <-time.After(delay):
		}
	}
}

// modelError is a call Magpie answered with an error for the model (its
// accounts out of allowance, signed out, refusing): another model may
// answer (FEN-485). Reaching Magpie at all is errUnavailable instead.
type modelError struct {
	model  string
	status int
	code   string
	err    error
}

func (e *modelError) TelemetryKind() string {
	switch strings.ToLower(strings.TrimSpace(e.code)) {
	case "insufficient_quota", "quota_exceeded", "billing_hard_limit_reached":
		return "quota"
	case "authentication_error", "invalid_api_key", "unauthorized":
		return "auth"
	case "rate_limit_exceeded", "rate_limit_error":
		return "rate_limited"
	}
	if e.status != 0 {
		return telemetry.StatusKind(e.status)
	}
	return "provider"
}

func (e *modelError) Error() string { return e.err.Error() }
func (e *modelError) Unwrap() error { return e.err }

// implicitCache reports whether a model's provider caches prompts by
// itself, with no charge to write the cache (FEN-485): Codex (OpenAI)
// bills new prompt tokens as input and reports no cache writes.
func implicitCache(model string) bool { return providerOf(model) == "codex" }
