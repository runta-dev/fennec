// Package runta implements the Runtime REST API, independently of Cloud Agents.
package runta

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fennec/internal/launchprofile"
	"fennec/internal/telemetry"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// PurposeShared marks the account's default shared Fennec cloud computer.
	PurposeShared = "shared-v1"
	// PurposeIsolated marks an independent Fennec cloud computer created by the user.
	// Existing clients only query PurposeShared in EnsureShared, so independent
	// computers never collide with or disrupt the user's primary machine.
	PurposeIsolated = "isolated-v1"
)

// IsFennecRuntime reports whether r is a Fennec-managed Runta cloud computer.
func IsFennecRuntime(r Runtime) bool {
	p := r.Environment["FENNEC_PURPOSE"]
	return p == PurposeShared || p == PurposeIsolated
}

// Legacy Fennec runtime shape without a plan: 2-8 vCPU, 4-16 GiB memory, 50 GiB disk. An
// idle machine holds 2 vCPU and 4 GiB and bursts with its load up to the
// limits. SharedRuntimeMaxVCPUs is sent as limits.vcpus; an API that predates
// dynamic vCPU rejects that field, so creation falls back to a fixed
// fixedSharedRuntimeVCPUs runtime (see sharedCreateIntents), since a fixed
// machine cannot burst.
const (
	SharedRuntimeVCPUs             = 2
	SharedRuntimeMaxVCPUs          = 8
	SharedRuntimeBaselineMemoryMiB = 4096
	SharedRuntimeMaxMemoryMiB      = 16384
	SharedRuntimeDiskGiB           = 50

	// fixedSharedRuntimeVCPUs sizes a runtime on an API without dynamic vCPU,
	// and is the baseline of runtimes created with the earlier 4-8 vCPU
	// default; memory reconciliation still applies to them.
	fixedSharedRuntimeVCPUs = 4
)

type Runtime struct {
	Resources   *RuntimeResources `json:"resources"`
	Secrets     []json.RawMessage `json:"secret_configuration"`
	Revision    uint64            `json:"revision"`
	ID          string            `json:"id"`
	Name        string            `json:"display_name"`
	Owner       string            `json:"owner_user_id"`
	Status      string            `json:"status"`
	Degraded    bool              `json:"degraded"`
	SSHEnabled  bool              `json:"ssh_enabled"`
	ErrorCode   string            `json:"error_code"`
	Environment map[string]string `json:"environment_variables"`
	// TLSPassthroughHosts are tunnelled to the original destination by the
	// egress gateway instead of intercepted.
	TLSPassthroughHosts []string `json:"tls_passthrough_hosts"`
}
type RuntimeResources struct {
	Current struct {
		VCPUs           uint32 `json:"vcpus"`
		Memory          uint64 `json:"memory_mib"`
		ObservedDiskGiB uint32 `json:"observed_disk_gib"`
	} `json:"current"`
	Requests struct {
		Memory  uint64 `json:"memory_mib"`
		VCPUs   uint32 `json:"vcpus"`
		DiskGiB uint32 `json:"disk_gib"`
	} `json:"requests"`
	Limits struct {
		VCPUs  uint32 `json:"vcpus"`
		Memory uint64 `json:"memory_mib"`
	} `json:"limits"`
}

type Client struct {
	SharedAllowed      func(owner string) error
	CreationGeneration func(owner string) string
	// RetireCreation durably advances the generation before a replacement POST.
	RetireCreation  func(owner, generation string) error
	Endpoint, Token string
	HTTP            *http.Client
	PollInterval    time.Duration
	NoSSHNoDelay    bool
	// RetainSSHHome opts the daemon's initial connection into a private local
	// carrier that survives daemon replacement. Recovery can still dial fresh.
	RetainSSHHome string
	// CreateShape sizes a newly created shared runtime (the plan's machine).
	// The zero value means LegacyShape.
	CreateShape        Shape
	ResolveCreateShape func(context.Context) Shape
}

// APIError is a non-2xx answer. Code is the Runta JSON error code ("" when the
// body was not a Runta error envelope, e.g. a proxy or CDN error page).
type APIError struct {
	Status  int
	Code    string
	message string
}

func (e *APIError) retiredCreation() bool {
	if e.Status != http.StatusConflict || e.Code != "already_exists" {
		return false
	}
	// Only this explicit refusal proves that the old key cannot create a
	// machine. Generic conflicts and uncertain outcomes must keep their key.
	message := strings.TrimPrefix(e.message, "runtime already exists: ")
	return message == "idempotency key was already consumed by a deleted runtime" ||
		message == "idempotency key was consumed by a deleted runtime"
}

func (e *APIError) Error() string { return fmt.Sprintf("Runta HTTP %d", e.Status) }

// HTTPStatus lets telemetry report the status code without the message.
func (e *APIError) HTTPStatus() int { return e.Status }

// BillingRestricted reports whether err means the account cannot run a cloud
// computer until it adds credits: a refused create/start (HTTP 402 or a
// billing error code) or a runtime that stopped because the balance ran out.
func BillingRestricted(err error) bool {
	if err == nil {
		return false
	}
	var apiError *APIError
	if errors.As(err, &apiError) {
		switch apiError.Code {
		case "balance_exhausted", "billing_restricted", "insufficient_balance", "payment_required":
			return true
		}
		return apiError.Status == http.StatusPaymentRequired
	}
	return strings.Contains(err.Error(), "billing_restricted")
}

var errRetiredCreation = errors.New("creation key belongs to a deleted cloud computer")

// onReachable is called after any Runta API answer, whatever its status: an
// answer proves the network works, so reconnects waiting out a backoff can try
// at once (FEN-1132).
var onReachable atomic.Pointer[func()]

// OnReachable sets the function called after each Runta API answer.
func OnReachable(f func()) {
	if f == nil {
		onReachable.Store(nil)
		return
	}
	onReachable.Store(&f)
}

type readRetryContextKey struct{}

// WithReadRetry lets discovery retry a failed read once within the original
// request budget. Writes and contexts outside discovery keep their behavior.
func WithReadRetry(ctx context.Context) context.Context {
	return context.WithValue(ctx, readRetryContextKey{}, true)
}

// retryableReadFailure excludes API responses and caller cancellation. EOF can
// also mean the connection disappeared while receiving the response body.
func retryableReadFailure(ctx context.Context, err error) bool {
	return ctx.Err() == nil && (isTransportFailure(ctx, err) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF))
}

func (c *Client) request(ctx context.Context, method, path string, body any, key string, out any) error {
	stage := "api.other"
	switch {
	case path == "/v2/me":
		stage = "api.identity"
	case path == "/v2/ssh-keys":
		stage = "api.device_keys"
	case path == "/v2/ssh-host-key":
		stage = "api.host_key"
	case strings.HasSuffix(path, "/ssh-keys"):
		stage = "api.runtime_keys"
	case strings.HasPrefix(path, "/v2/runtimes/"):
		stage = "api.runtime"
	}
	defer launchprofile.Begin(stage)()
	retry, _ := ctx.Value(readRetryContextKey{}).(bool)
	retry = retry && method == http.MethodGet
	if retry {
		// Share the existing HTTP timeout across both attempts and backoff;
		// a caller's earlier deadline still wins.
		budget := 30 * time.Second
		if c.HTTP != nil {
			budget = c.HTTP.Timeout
		}
		if budget > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, budget)
			defer cancel()
		}
	}
	for attempt := 0; ; attempt++ {
		started := time.Now()
		err := c.send(ctx, method, path, body, key, out)
		recordRequest(ctx, stage, started, err)
		if !retry || attempt > 0 || !retryableReadFailure(ctx, err) {
			return err
		}
		timer := time.NewTimer(200 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (c *Client) send(ctx context.Context, method, path string, body any, key string, out any) error {
	endpoint := strings.TrimRight(c.Endpoint, "/")
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid API endpoint")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")) {
		return fmt.Errorf("HTTPS required")
	}
	var data []byte
	if body != nil {
		data, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	client := c.HTTP
	var usedTransport *http.Transport
	if client == nil {
		usedTransport = currentAPITransport()
		client = &http.Client{
			Transport:     usedTransport,
			Timeout:       30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
	}
	response, err := client.Do(req)
	if err != nil {
		if usedTransport != nil && isTransportFailure(ctx, err) {
			resetAPITransportIfSame(usedTransport)
		}
		return err
	}
	defer response.Body.Close()
	if reached := onReachable.Load(); reached != nil {
		(*reached)()
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		apiError := &APIError{Status: response.StatusCode}
		var envelope struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&envelope) == nil {
			apiError.Code = envelope.Error.Code
			apiError.message = envelope.Error.Message
		}
		return apiError
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(out)
}
func (c *Client) CurrentUser(ctx context.Context) (string, error) {
	var response struct {
		Data struct {
			ID string `json:"user_id"`
		} `json:"data"`
	}
	if err := c.request(ctx, "GET", "/v2/me", nil, "", &response); err != nil {
		return "", err
	}
	if response.Data.ID == "" {
		return "", fmt.Errorf("missing user identity")
	}
	// Signed-in telemetry carries the account ID (FEN-785, schema 2) and routes
	// by the active Runta backend environment (FEN-886).
	telemetry.SetUser(response.Data.ID)
	telemetry.SetEnv(c.Endpoint)
	return response.Data.ID, nil
}
func (c *Client) Get(ctx context.Context, id string) (Runtime, error) {
	if id == "" {
		return Runtime{}, fmt.Errorf("runtime identity required")
	}
	var response struct {
		Data Runtime `json:"data"`
	}
	err := c.request(ctx, "GET", "/v2/runtimes/"+url.PathEscape(id), nil, "", &response)
	if err == nil && response.Data.ID != id {
		return Runtime{}, fmt.Errorf("runtime response identity mismatch")
	}
	return response.Data, err
}
func (c *Client) List(ctx context.Context) ([]Runtime, error) {
	var all []Runtime
	cursor := ""
	seen := map[string]bool{}
	for {
		path := "/v2/runtimes?limit=100"
		if cursor != "" {
			path += "&after=" + url.QueryEscape(cursor)
		}
		var response struct {
			Data       []Runtime `json:"data"`
			Pagination struct {
				More bool   `json:"has_more"`
				Next string `json:"next_cursor"`
			} `json:"pagination"`
		}
		if err := c.request(ctx, "GET", path, nil, "", &response); err != nil {
			return nil, err
		}
		all = append(all, response.Data...)
		if !response.Pagination.More {
			return all, nil
		}
		cursor = response.Pagination.Next
		if cursor == "" || seen[cursor] {
			return nil, fmt.Errorf("invalid pagination cursor")
		}
		seen[cursor] = true
	}
}

// EnsureShared uses authenticated ownership, a versioned purpose marker and a
// stable create idempotency key. This does not claim permanent cross-device
// uniqueness beyond the server's idempotency retention contract.
func (c *Client) EnsureShared(ctx context.Context) (Runtime, error) {
	type listing struct {
		runtimes []Runtime
		err      error
	}
	listed := make(chan listing, 1)
	go func() { runtimes, err := c.List(ctx); listed <- listing{runtimes, err} }()
	user, err := c.CurrentUser(ctx)
	if err != nil {
		return Runtime{}, err
	}
	if c.SharedAllowed != nil {
		if err := c.SharedAllowed(user); err != nil {
			return Runtime{}, err
		}
	}
	result := <-listed
	if result.err != nil {
		return Runtime{}, result.err
	}
	runtimes := result.runtimes
	var matches []Runtime
	var terminalIDs []string
	for _, r := range runtimes {
		if r.Owner == user && r.Environment["FENNEC_PURPOSE"] == "shared-v1" {
			if r.Status == "deleted" || r.Status == "deleting" || r.Status == "crashed" {
				if r.ID != "" {
					terminalIDs = append(terminalIDs, r.ID)
				}
				continue
			}
			matches = append(matches, r)
		}
	}
	if len(matches) > 1 {
		return Runtime{}, fmt.Errorf("multiple Fennec runtimes require reconciliation")
	}
	if len(matches) == 1 {
		if matches[0].ID == "" {
			return Runtime{}, fmt.Errorf("Fennec runtime response is missing identity")
		}
		if matches[0].Status == "failed" || matches[0].Status == "error" {
			return matches[0], nil
		}
		return c.reconcileSharedResources(ctx, matches[0], user), nil
	}
	baseSeed := "fennec/shared-v1/" + user
	seed := baseSeed
	if c.CreationGeneration != nil {
		if gen := strings.TrimSpace(c.CreationGeneration(user)); gen != "" {
			seed += "/after-" + gen
		}
	}
	if seed == baseSeed && len(terminalIDs) > 0 {
		seed += "/skip-" + strings.Join(terminalIDs, ",")
	}
	created, err := c.createShared(ctx, user, seed)
	if errors.Is(err, errRetiredCreation) && c.RetireCreation != nil {
		// createShared has just reconciled the full list and found no owned
		// Fennec runtime. Derive the next generation from the refused seed so
		// concurrent devices converge; persist before POST so a lost response
		// or daemon restart retries the same replacement, not a new machine.
		digest := sha256.Sum256([]byte("retired:" + seed))
		generation := hex.EncodeToString(digest[:])
		if err := c.RetireCreation(user, generation); err != nil {
			return Runtime{}, fmt.Errorf("persist replacement creation identity: %w", err)
		}
		seed = baseSeed + "/after-" + generation
		// One recovery per preparation, never an unbounded creation loop.
		created, err = c.createShared(ctx, user, seed)
	}
	if err == nil && (created.Status == "deleted" || created.Status == "deleting") && created.ID != "" {
		// The server replayed an earlier creation under this key whose runtime
		// has since been deleted; derive a fresh key from that runtime.
		created, err = c.createShared(ctx, user, seed+"/after-"+created.ID)
	}
	if err != nil {
		return Runtime{}, err
	}
	var response struct {
		Data Runtime `json:"data"`
	}
	response.Data = created
	if response.Data.ID != "" && response.Data.Owner == user && response.Data.Environment == nil {
		// Environment fields are optional in the API envelope. Verify an omitted
		// marker through readback rather than treating creation as fully verified.
		response.Data, err = c.Get(ctx, response.Data.ID)
	}
	if err == nil && (response.Data.ID == "" || response.Data.Owner != user || response.Data.Environment["FENNEC_PURPOSE"] != "shared-v1") {
		return Runtime{}, fmt.Errorf("runtime ownership or purpose response mismatch")
	}
	return response.Data, err
}

// createShared POSTs the shared runtime, newest API shape first (see
// sharedCreateIntents). The Idempotency-Key digests seed and body, so retries
// of one logical creation reuse it.
func (c *Client) createShared(ctx context.Context, user, seed string) (_ Runtime, resultErr error) {
	done := telemetry.BeginOnboarding("allocating", "")
	defer func() { done(resultErr) }()
	var response struct {
		Data Runtime `json:"data"`
	}
	var err error
	createShape := c.CreateShape
	if c.ResolveCreateShape != nil {
		createShape = c.ResolveCreateShape(ctx)
	}
	intents := sharedCreateIntents(createShape)
	for i, body := range intents {
		var encodedIntent []byte
		if encodedIntent, err = json.Marshal(body); err != nil {
			return Runtime{}, err
		}
		digest := sha256.Sum256(append([]byte(seed+"\x00"), encodedIntent...))
		response.Data = Runtime{}
		err = c.request(ctx, "POST", "/v2/runtimes", body, "fennec-"+hex.EncodeToString(digest[:]), &response)
		var apiError *APIError
		if errors.As(err, &apiError) && apiError.Status == http.StatusConflict {
			// Another device may have created the shared runtime since our list.
			// Reconcile by ownership before considering an explicitly retired key.
			current, listErr := c.List(ctx)
			if listErr != nil {
				return Runtime{}, fmt.Errorf("runtime creation conflict; reconciliation failed: %w", listErr)
			}
			var candidate *Runtime
			for _, r := range current {
				if r.Owner != user || r.Environment["FENNEC_PURPOSE"] != "shared-v1" {
					continue
				}
				if r.ID == "" || candidate != nil {
					return Runtime{}, fmt.Errorf("runtime creation conflict; ambiguous Fennec runtime identity")
				}
				copy := r
				candidate = &copy
			}
			if candidate != nil {
				return *candidate, nil
			}
			if apiError.retiredCreation() {
				return Runtime{}, errors.Join(errRetiredCreation, err)
			}
		}
		// A validation rejection means the API predates a requested field
		// (limits.vcpus for dynamic vCPU, then disk_gib); a rejected request
		// creates nothing, so retry with the next older shape.
		if errors.As(err, &apiError) && (apiError.Status == http.StatusBadRequest || apiError.Status == http.StatusUnprocessableEntity) && i+1 < len(intents) {
			continue
		}
		if err != nil {
			return Runtime{}, err
		}
		break
	}
	return response.Data, nil
}

// sharedCreateIntents lists Fennec runtime creation bodies, newest API shape
// first: dynamic 2-8 vCPU, then fixed 4 vCPU for an API without limits.vcpus,
// then without disk_gib for an API that cannot size the overlay. Each shape has
// its own idempotency key because the key digests the body.
func sharedCreateIntents(create Shape) []map[string]any {
	return createIntents(create, "Fennec", PurposeShared)
}

func createIntents(create Shape, name, purpose string) []map[string]any {
	if create == (Shape{}) {
		create = LegacyShape
	}
	displayName := strings.TrimSpace(name)
	if displayName == "" {
		displayName = "Fennec"
	}
	if len(displayName) > 64 {
		displayName = displayName[:64]
	}
	shape := func(dynamicVCPU, disk bool) map[string]any {
		vcpus := fixedSharedRuntimeVCPUs
		if dynamicVCPU {
			vcpus = int(create.VCPUs)
		}
		requests := map[string]any{"vcpus": vcpus, "memory_mib": create.MemoryMiB}
		if disk {
			requests["disk_gib"] = create.DiskGiB
		}
		limits := map[string]any{"memory_mib": create.MaxMemoryMiB}
		if dynamicVCPU {
			limits["vcpus"] = create.MaxVCPUs
		}
		return map[string]any{
			"name":                  displayName,
			"environment_variables": map[string]string{"FENNEC_PURPOSE": purpose},
			"resources":             map[string]any{"requests": requests, "limits": limits},
		}
	}
	return []map[string]any{shape(true, true), shape(false, true), shape(false, false)}
}

// ListFennec returns all non-deleted Fennec cloud computers owned by the
// authenticated user, with the primary shared computer first.
func (c *Client) ListFennec(ctx context.Context) (string, []Runtime, error) {
	type listing struct {
		runtimes []Runtime
		err      error
	}
	listed := make(chan listing, 1)
	go func() { runtimes, err := c.List(ctx); listed <- listing{runtimes, err} }()
	user, err := c.CurrentUser(ctx)
	if err != nil {
		return "", nil, err
	}
	result := <-listed
	if result.err != nil {
		return "", nil, result.err
	}
	var out []Runtime
	for _, r := range result.runtimes {
		if r.Owner != user || !IsFennecRuntime(r) {
			continue
		}
		if r.Status == "deleted" || r.Status == "deleting" {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		pi := out[i].Environment["FENNEC_PURPOSE"] == PurposeShared
		pj := out[j].Environment["FENNEC_PURPOSE"] == PurposeShared
		if pi != pj {
			return pi
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return user, out, nil
}

// CreateIsolated provisions a new independent Fennec cloud computer without
// affecting the account's primary shared-v1 computer.
func (c *Client) CreateIsolated(ctx context.Context, name string) (Runtime, error) {
	user, err := c.CurrentUser(ctx)
	if err != nil {
		return Runtime{}, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return Runtime{}, err
	}
	seed := "fennec/isolated-v1/" + user + "/" + hex.EncodeToString(nonce[:])
	return c.createIsolated(ctx, user, name, seed)
}

func (c *Client) RecreateIsolated(ctx context.Context, previous Runtime) (Runtime, error) {
	user, err := c.CurrentUser(ctx)
	if err != nil {
		return Runtime{}, err
	}
	if previous.ID == "" || previous.Owner != user || previous.Environment["FENNEC_PURPOSE"] != PurposeIsolated {
		return Runtime{}, fmt.Errorf("replacement runtime ownership or purpose mismatch")
	}
	return c.createIsolated(ctx, user, previous.Name, "fennec/isolated-v1/"+user+"/after-"+previous.ID)
}

func (c *Client) createIsolated(ctx context.Context, user, name, seed string) (Runtime, error) {
	var err error
	createShape := c.CreateShape
	if c.ResolveCreateShape != nil {
		createShape = c.ResolveCreateShape(ctx)
	}
	intents := createIntents(createShape, name, PurposeIsolated)
	var response struct {
		Data Runtime `json:"data"`
	}
	for i, body := range intents {
		encodedIntent, marshalErr := json.Marshal(body)
		if marshalErr != nil {
			return Runtime{}, marshalErr
		}
		digest := sha256.Sum256(append([]byte(seed+"\x00"), encodedIntent...))
		response.Data = Runtime{}
		err = c.request(ctx, "POST", "/v2/runtimes", body, "fennec-iso-"+hex.EncodeToString(digest[:]), &response)
		var apiError *APIError
		if errors.As(err, &apiError) && (apiError.Status == http.StatusBadRequest || apiError.Status == http.StatusUnprocessableEntity) && i+1 < len(intents) {
			continue
		}
		if err != nil {
			return Runtime{}, err
		}
		break
	}
	created := response.Data
	if created.ID != "" && created.Owner == user && created.Environment == nil {
		created, err = c.Get(ctx, created.ID)
		if err != nil {
			return Runtime{}, err
		}
	}
	if created.ID == "" || created.Owner != user || created.Environment["FENNEC_PURPOSE"] != PurposeIsolated {
		return Runtime{}, fmt.Errorf("runtime ownership or purpose response mismatch")
	}
	return created, nil
}

// RuntimeGone reports whether runtime id, owned by owner, was permanently
// deleted. It must never mistake a temporary condition for a deletion:
// production deploys may pause machines briefly, and the Mac's network may be
// down, so a lost connection says nothing about existence.
//
// Deletion requires two independent authoritative answers from the API:
//  1. GET /v2/runtimes/{id} returns a Runta 404 with error code "not_found",
//     or status deleted/deleting; and
//  2. the same token still belongs to owner, and owner's complete runtime
//     listing has no live entry for id.
//
// Any running, paused, stopped, suspended, provisioning or failed machine
// exists (false, nil). Every other outcome is unknown and returned as an error:
// timeouts, 5xx, 401/403, a bare 404 without the Runta error envelope (a
// CDN/proxy page or a route missing mid-deploy), an identity change, or a
// listing that still shows the machine.
func (c *Client) RuntimeGone(ctx context.Context, owner, id string) (bool, error) {
	if owner == "" || id == "" {
		return false, fmt.Errorf("runtime owner and identity required")
	}
	r, err := c.Get(ctx, id)
	var apiError *APIError
	switch {
	case errors.As(err, &apiError) && apiError.Status == http.StatusNotFound:
		if apiError.Code != "not_found" {
			return false, err
		}
	case err != nil:
		return false, err
	case r.Status != "deleted" && r.Status != "deleting":
		return false, nil
	}
	current, err := c.CurrentUser(ctx)
	if err != nil {
		return false, err
	}
	if current != owner {
		return false, fmt.Errorf("runtime owner changed")
	}
	runtimes, err := c.List(ctx)
	if err != nil {
		return false, err
	}
	for _, listed := range runtimes {
		if listed.ID == id && listed.Status != "deleted" && listed.Status != "deleting" {
			return false, fmt.Errorf("runtime %s still listed as %q", id, listed.Status)
		}
	}
	return true, nil
}

// RuntimeState is the part of a runtime's state that preparation telemetry
// may report (FEN-1031): never its ID, owner or address.
type RuntimeState struct {
	Status     string
	Degraded   bool
	SSHEnabled bool
}

func StateOf(r Runtime) RuntimeState {
	return RuntimeState{Status: r.Status, Degraded: r.Degraded, SSHEnabled: r.SSHEnabled}
}

// ReadyWaitError is a WaitReady failure with how long it waited and the last
// state it read (nil when no read succeeded). Error and Unwrap are the
// underlying error's, so existing checks see the same error.
type ReadyWaitError struct {
	Waited time.Duration
	Last   *RuntimeState
	Err    error
}

func (e *ReadyWaitError) Error() string { return e.Err.Error() }
func (e *ReadyWaitError) Unwrap() error { return e.Err }

// Resolve phases: finding or creating the runtime, starting or resuming it,
// waiting until it runs with SSH enabled, and preparing and dialing SSH.
const (
	ResolveDiscover  = "discover"
	ResolveStart     = "start"
	ResolveWaitReady = "wait_ready"
	ResolveSSH       = "ssh"
)

// ResolveError says which phase of resolving the cloud computer failed, how
// long that phase ran and the last runtime state seen (nil when none).
type ResolveError struct {
	Phase   string
	Elapsed time.Duration
	Last    *RuntimeState
	Err     error
}

func (e *ResolveError) Error() string { return e.Err.Error() }
func (e *ResolveError) Unwrap() error { return e.Err }

// Runtime state reasons: the controlled set of causes a RuntimeStateError
// names. They are not raw API text, so they are safe to count.
const (
	RuntimeReasonStopped = "stopped" // shutdown or stopped, and no start is pending
	RuntimeReasonPaused  = "paused"  // paused or suspended, and no resume is pending
	RuntimeReasonFailed  = "failed"  // failed, error, crashed or unavailable
	RuntimeReasonDeleted = "deleted" // deleted or deleting
	RuntimeReasonBilling = "billing" // Runta refuses to run it until billing is settled
)

// RuntimeStateError is a WaitReady failure caused by the runtime's own state
// rather than by reading it: the runtime will not become ready without
// another action. Status is the status Runta reported and ErrorCode its error
// code, both kept on this device; telemetry gets only TelemetryKind (FEN-1313).
type RuntimeStateError struct {
	Status    string
	ErrorCode string
	Reason    string
}

func (e *RuntimeStateError) Error() string {
	switch e.Reason {
	case RuntimeReasonBilling:
		// BillingRestricted matches this text.
		return "billing_restricted: " + e.ErrorCode
	case RuntimeReasonStopped:
		return "runtime stopped; explicit start required"
	case RuntimeReasonPaused:
		return "runtime paused; explicit resume required"
	}
	if e.ErrorCode != "" {
		return fmt.Sprintf("runtime %s (%s)", e.Status, e.ErrorCode)
	}
	return "runtime " + e.Status
}

// TelemetryKind is the telemetry error value: billing for a billing hold,
// otherwise unavailable.
func (e *RuntimeStateError) TelemetryKind() string {
	if e.Reason == RuntimeReasonBilling {
		return "billing"
	}
	return "unavailable"
}

// runtimeStateError is the error for a runtime status that cannot become
// ready by itself, or nil for a status that can (running, starting,
// provisioning, creating and any status this client does not know).
func runtimeStateError(r Runtime) *RuntimeStateError {
	reason := ""
	switch r.Status {
	case "failed", "error", "crashed", "unavailable":
		reason = RuntimeReasonFailed
	case "deleted", "deleting":
		reason = RuntimeReasonDeleted
	case "shutdown", "stopped":
		reason = RuntimeReasonStopped
	case "paused", "suspended":
		reason = RuntimeReasonPaused
	default:
		return nil
	}
	if r.ErrorCode == "balance_exhausted" || r.ErrorCode == "billing_restricted" {
		reason = RuntimeReasonBilling
	}
	return &RuntimeStateError{Status: r.Status, ErrorCode: r.ErrorCode, Reason: reason}
}

// WaitReady waits, for at most 10 minutes, until the runtime runs healthy
// with SSH enabled. A runtime that is stopped, paused, failed or deleted
// fails at once with a *RuntimeStateError, because nothing is starting it.
func (c *Client) WaitReady(ctx context.Context, id string, emit func(Runtime)) error {
	return c.waitReady(ctx, id, emit, false)
}

// WaitReadyAfterStart is WaitReady for a runtime whose Start or Resume this
// caller has just had accepted. Runta accepts the request before the
// runtime's status moves, so the first reads can still say stopped or paused
// (FEN-1312: about 400 ms after an accepted start). Those reads are waited
// through, inside the same 10 minutes, until the status first moves on. After
// that, or when the status is failed, deleted or held for billing, it fails
// at once like WaitReady. It never sends Start or Resume itself.
func (c *Client) WaitReadyAfterStart(ctx context.Context, id string, emit func(Runtime)) error {
	return c.waitReady(ctx, id, emit, true)
}

func (c *Client) waitReady(ctx context.Context, id string, emit func(Runtime), startPending bool) (resultErr error) {
	done := telemetry.BeginOnboarding("resolve_wait_ready", "")
	defer func() { done(resultErr) }()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	started := time.Now()
	var last *RuntimeState
	fail := func(err error) error {
		return &ReadyWaitError{Waited: time.Since(started), Last: last, Err: err}
	}
	for {
		r, err := c.Get(ctx, id)
		if err != nil && !retryableReadFailure(ctx, err) {
			return fail(err)
		}
		if err == nil {
			state := StateOf(r)
			last = &state
			if emit != nil {
				emit(r)
			}
			if r.Status == "running" && !r.Degraded && r.SSHEnabled {
				return nil
			}
			if stateErr := runtimeStateError(r); stateErr == nil {
				// The status moved on from stopped or paused, so a later
				// stopped or paused is a real one.
				startPending = false
			} else if !startPending || (stateErr.Reason != RuntimeReasonStopped && stateErr.Reason != RuntimeReasonPaused) {
				return fail(stateErr)
			}
		}
		// A transient read failure preserves the last observed state and the
		// pending-start grace period, then uses the usual polling delay.
		interval := c.PollInterval
		if interval <= 0 {
			if time.Since(started) < 12*time.Second {
				interval = 300 * time.Millisecond
			} else {
				interval = time.Second
			}
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fail(ctx.Err())
		case <-timer.C:
		}
	}
}
func (c *Client) Start(ctx context.Context, id string) (resultErr error) {
	done := telemetry.BeginOnboarding("resolve_start", "")
	defer func() { done(resultErr) }()
	r, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	return c.request(ctx, "POST", fmt.Sprintf("/v2/runtimes/%s/start?expected_revision=%d", url.PathEscape(id), r.Revision), nil, "", nil)
}
func (c *Client) Resume(ctx context.Context, id string) (resultErr error) {
	done := telemetry.BeginOnboarding("resolve_start", "")
	defer func() { done(resultErr) }()
	r, err := c.Get(ctx, id)
	if err != nil {
		return err
	}
	return c.request(ctx, "POST", fmt.Sprintf("/v2/runtimes/%s/resume?expected_revision=%d", url.PathEscape(id), r.Revision), nil, "", nil)
}

// reconcileSharedResources patches an existing Fennec runtime (for example a
// legacy fixed 2c4g or fixed 2c16g machine) to 4 GiB baseline / 16 GiB max
// dynamic memory scaling so idle memory automatically drops back to 4 GiB.
// vCPU and disk are left alone: changing them needs a restart or full
// shutdown, so existing runtimes get the 2-8 vCPU / 50 GiB shape on recreate.
func (c *Client) reconcileSharedResources(ctx context.Context, r Runtime, expectedOwner string) Runtime {
	if HasShape(r, StarterShape) || HasShape(r, ProShape) {
		return r
	}
	if r.ID == "" || r.Resources == nil || r.Status == "deleting" || r.Status == "deleted" {
		return r
	}
	if v := r.Resources.Requests.VCPUs; v != SharedRuntimeVCPUs && v != fixedSharedRuntimeVCPUs {
		return r
	}
	if r.Resources.Requests.Memory == SharedRuntimeBaselineMemoryMiB && r.Resources.Limits.Memory == SharedRuntimeMaxMemoryMiB {
		return r
	}
	rev := r.Revision
	if rev == 0 {
		fresh, err := c.Get(ctx, r.ID)
		if err != nil || fresh.Revision == 0 {
			return r
		}
		r = fresh
		rev = fresh.Revision
		if HasShape(r, StarterShape) || HasShape(r, ProShape) {
			return r
		}
		if r.Resources != nil && r.Resources.Requests.Memory == SharedRuntimeBaselineMemoryMiB && r.Resources.Limits.Memory == SharedRuntimeMaxMemoryMiB {
			return r
		}
	}
	patchBody := map[string]any{
		"resources": map[string]any{
			"requests": map[string]any{"memory_mib": SharedRuntimeBaselineMemoryMiB},
			"limits":   map[string]any{"memory_mib": SharedRuntimeMaxMemoryMiB},
		},
	}
	var updated struct {
		Data Runtime `json:"data"`
	}
	err := c.request(ctx, http.MethodPatch, fmt.Sprintf("/v2/runtimes/%s?expected_revision=%d", url.PathEscape(r.ID), rev), patchBody, "", &updated)
	if err != nil {
		return r
	}
	if updated.Data.ID == r.ID && updated.Data.Owner == expectedOwner {
		if updated.Data.Environment == nil {
			updated.Data.Environment = r.Environment
		}
		return updated.Data
	}
	return r
}
