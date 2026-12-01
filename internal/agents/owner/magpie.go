package owner

import (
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
	"strings"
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

// OwnerModel is the owner agent's model, a Magpie route: the same model the
// Claude Code owner agent ran through Magpie before (FEN-314 keeps it).
const OwnerModel = "claude/claude-opus-5-5"

// callTimeout bounds one model call.
const callTimeout = 10 * time.Minute

// ErrNotMagpie is an endpoint, or a listener, that is not Magpie.
var ErrNotMagpie = errors.New("not the Magpie gateway")

// errUnavailable is Magpie not answering: not running, or not yet up.
var errUnavailable = errors.New("Magpie is unavailable")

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
	// url is MagpieURL; tests set another one to check it is refused.
	url    string
	model  string
	client *http.Client
	// verified is set once the listener proved to be Magpie.
	verified atomic.Bool
	// prices is the model's pricing as Magpie lists it (FEN-420), read
	// with the check that the listener is Magpie.
	prices atomic.Pointer[Prices]
	// quota caches Magpie's reading of the subscriptions (FEN-471).
	quota usageCache
}

// NewMagpie is the client the queue service's runner uses.
func NewMagpie() *Magpie {
	return &Magpie{url: MagpieURL, model: OwnerModel, client: magpieClient(magpieDial)}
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
	return checkMagpieURL(m.url)
}

func (m *Magpie) request(ctx context.Context, method, path string, body []byte) (*http.Request, error) {
	if err := checkMagpieURL(m.url); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(m.url, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer magpie")
	return req, nil
}

// unavailable wraps an error of reaching Magpie at all.
func unavailable(err error) error {
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" && !errors.Is(err, ErrNotMagpie) {
		return fmt.Errorf("%w: %v", errUnavailable, err)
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
			ID      string       `json:"id"`
			Label   string       `json:"magpie_label"`
			Pricing listedPrices `json:"pricing"`
		} `json:"data"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&list) != nil {
		return fmt.Errorf("%w: %s did not answer like Magpie (%s)", ErrNotMagpie, MagpieURL, resp.Status)
	}
	for _, d := range list.Data {
		if d.ID == m.model && d.Label != "" {
			if p, ok := d.Pricing.prices(); ok {
				m.prices.Store(&p)
			}
			m.verified.Store(true)
			return nil
		}
	}
	return fmt.Errorf("%w: %s lists no Magpie model %s", ErrNotMagpie, MagpieURL, m.model)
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
	return m.chatIn(ctx, "", messages, tools, sent)
}

func (m *Magpie) chatIn(ctx context.Context, session string, messages []chatMessage, tools []map[string]any, sent func(time.Time)) (chatReply, error) {
	var reply chatReply
	if err := m.verify(ctx); err != nil {
		return reply, err
	}
	body, err := json.Marshal(map[string]any{"model": m.model, "messages": messages, "tools": tools, "max_tokens": 16000})
	if err != nil {
		return reply, err
	}
	for attempt := 0; ; attempt++ {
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
				return reply, fmt.Errorf("Magpie's answer: %v", err)
			}
			if reply.Error != nil {
				return reply, errors.New(reply.Error.Message)
			}
			if len(reply.Choices) == 0 {
				return reply, errors.New("Magpie's answer has no choices")
			}
			return reply, nil
		}
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		if !retry || attempt >= 2 {
			return reply, fmt.Errorf("Magpie: %s: %s", resp.Status, oneLine(string(data), 300))
		}
		sent = nil
		select {
		case <-ctx.Done():
			return reply, ctx.Err()
		case <-time.After(time.Duration(1+attempt*3) * time.Second):
		}
	}
}
