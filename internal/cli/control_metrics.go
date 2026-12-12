package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/account"
	"fennec/internal/cloudops"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/runta"
	r "fennec/internal/runtime"
	"fennec/internal/terminalstream"
	"time"
)

func copyMetricsMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		switch s := v.(type) {
		case []float64:
			out[k] = append([]float64(nil), s...)
		default:
			out[k] = v
		}
	}
	return out
}

// metricsDemandWindow is how long after the UI's last metrics call it counts
// as watching (1 s samples); metricsIdleRefresh is how often the cache is
// refreshed while nobody watches (FEN-468: every 2 s, the idle daemon's most
// frequent cloud call).
const (
	metricsDemandWindow     = 8 * time.Second
	metricsIdleRefresh      = 10 * time.Second
	metricsAPIActiveRefresh = 15 * time.Second
	metricsAPIIdleRefresh   = time.Minute
	// metricsAPIInlineWait is how long a metrics answer waits for the Runta
	// API's resource limits; metricsAPIBudget is how long that request may
	// keep going after the answer left without it. On a slow network 1.5 s
	// was the whole budget, so the request timed out on nearly every round
	// (FEN-1358).
	metricsAPIInlineWait = 1500 * time.Millisecond
	metricsAPIBudget     = 10 * time.Second
)

type runtimeMetricsAPIRefresh struct {
	principal    account.Principal
	runtimeID    string
	pending      bool
	succeededAt  time.Time
	retryAt      time.Time
	failureDelay time.Duration
}

func (s *daemonServices) beginMetricsAPIRefresh(now time.Time, principal account.Principal, runtimeID string) *runtimeMetricsAPIRefresh {
	s.metricsAPIMu.Lock()
	defer s.metricsAPIMu.Unlock()
	refresh := s.metricsRefresh
	if refresh == nil || refresh.principal != principal || refresh.runtimeID != runtimeID {
		refresh = &runtimeMetricsAPIRefresh{principal: principal, runtimeID: runtimeID}
		s.metricsRefresh = refresh
		s.metricsRuntimeID = ""
	}
	interval := metricsAPIActiveRefresh
	if s.metricsDemandAt.IsZero() || now.Sub(s.metricsDemandAt) > metricsDemandWindow {
		interval = metricsAPIIdleRefresh
	}
	if refresh.pending || now.Before(refresh.retryAt) || (!refresh.succeededAt.IsZero() && now.Sub(refresh.succeededAt) < interval) {
		return nil
	}
	refresh.pending = true
	return refresh
}

func (refresh *runtimeMetricsAPIRefresh) finish(now time.Time, success bool) {
	refresh.pending = false
	if success {
		refresh.succeededAt = now
		refresh.retryAt = time.Time{}
		refresh.failureDelay = 0
		return
	}
	refresh.failureDelay = min(max(refresh.failureDelay*2, 5*time.Second), time.Minute)
	refresh.retryAt = now.Add(refresh.failureDelay)
}

// runMetricsCollector keeps recent CPU/Memory/Network samples warm in the
// control plane whenever the resident channel is connected, so opening the UI
// or switching to Account renders a complete curve immediately without delay.
func (s *daemonServices) runMetricsCollector(ctx context.Context, epoch uint64) {
	// A timer, not a 1 s ticker: while nobody watches, the loop sleeps until
	// the next idle refresh, and a UI call wakes it at once (FEN-468).
	wake := s.metricsWakeChan()
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		next := s.collectMetricsOnce(ctx, epoch)
		if next < 0 {
			return
		}
		timer.Reset(next)
	}
}

// metricsWakeChan is signalled when the UI asks for metrics after a quiet
// spell, so the collector goes back to 1 s samples without waiting.
func (s *daemonServices) metricsWakeChan() chan struct{} {
	s.metricsAPIMu.Lock()
	defer s.metricsAPIMu.Unlock()
	if s.metricsWake == nil {
		s.metricsWake = make(chan struct{}, 1)
	}
	return s.metricsWake
}

// collectMetricsOnce refreshes the cache if it should and returns when to run
// again (negative: stop).
func (s *daemonServices) collectMetricsOnce(ctx context.Context, epoch uint64) time.Duration {
	if s.network != nil && !s.network.Online() {
		return time.Second
	}
	_, principal, curEpoch, ok := s.account.Session()
	if !ok || curEpoch != epoch {
		return -1
	}
	s.mu.Lock()
	ready, channel, runtimeID := s.brokerReady, s.channel, s.config.RuntimeID
	s.mu.Unlock()
	if !ready || channel == nil || runtimeID == "" {
		return time.Second
	}
	transport := channel.peekAlive()
	if transport == nil || !transport.Supports("system_metrics") {
		return time.Second
	}
	opCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	_, _ = s.fetchMetricsFromTransport(opCtx, transport, principal, runtimeID)
	cancel()
	s.metricsAPIMu.Lock()
	activeUI := !s.metricsDemandAt.IsZero() && time.Since(s.metricsDemandAt) <= metricsDemandWindow
	s.metricsAPIMu.Unlock()
	if activeUI {
		return time.Second
	}
	return metricsIdleRefresh
}

// refreshMetricsAPI reads the computer's resource requests and limits from the
// Runta API for the resource card. Nobody waits for it beyond
// metricsAPIInlineWait, so it is recorded as a background request.
func (s *daemonServices) refreshMetricsAPI(ctx context.Context, refresh *runtimeMetricsAPIRefresh, client *runta.Client, runtimeID string) {
	apiCtx, cancel := context.WithTimeout(runta.WithBackground(ctx), metricsAPIBudget)
	rt, err := client.Get(apiCtx, runtimeID)
	cancel()
	s.metricsAPIMu.Lock()
	defer s.metricsAPIMu.Unlock()
	success := err == nil && rt.Resources != nil
	refresh.finish(time.Now(), success)
	if !success || s.metricsRefresh != refresh {
		return
	}
	s.metricsRuntimeID = runtimeID
	s.metricsMinMiB = rt.Resources.Requests.Memory
	s.metricsCurMiB = rt.Resources.Current.Memory
	s.metricsMaxMiB = rt.Resources.Limits.Memory
	// The card shows the machine's ceiling (e.g. 8 vCPU · 16 GiB): with
	// dynamic vCPU the limit is what a burst can use; fixed runtimes
	// report no vCPU limit, so fall back to the request.
	s.metricsVCPUs = int(rt.Resources.Limits.VCPUs)
	if s.metricsVCPUs <= 0 {
		s.metricsVCPUs = int(rt.Resources.Requests.VCPUs)
	}
}

func (s *daemonServices) fetchMetricsFromTransport(opCtx context.Context, transport *terminalstream.Transport, principal account.Principal, runtimeID string) (map[string]any, bool) {
	raw, err := transport.Operate(opCtx, cloudops.Operation{Kind: "system_metrics"})
	if err != nil {
		return nil, false
	}
	var metrics r.SystemMetrics
	if json.Unmarshal(raw, &metrics) != nil {
		return nil, false
	}
	// What the guest itself runs on; the Runta API's limit can be ahead of it
	// until the next restart (a plan's new size).
	guestVCPUs := metrics.VCPUs
	// A Runta computer has a known shape; a self-hosted one reports only what
	// the terminal service measures.
	if _, isRunta := principal.RuntaToken(); isRunta {
		metrics.MemoryMinMiB = runta.SharedRuntimeBaselineMemoryMiB
		if metrics.MemoryMaxMiB == 0 {
			metrics.MemoryMaxMiB = runta.SharedRuntimeMaxMemoryMiB
		}
	}
	// Resource requests and limits come from the Runta API; a self-hosted
	// computer reports only what the terminal service measures.
	if token, isRunta := principal.RuntaToken(); isRunta {
		if refresh := s.beginMetricsAPIRefresh(time.Now(), principal, runtimeID); refresh != nil {
			// The request outlives this answer: the card keeps the limits it
			// has (or the defaults) and picks the new ones up on a later
			// sample, instead of losing them to opCtx.
			done := make(chan struct{})
			go func() {
				defer close(done)
				s.refreshMetricsAPI(context.WithoutCancel(opCtx), refresh, runta.NewClient(s.home, token), runtimeID)
			}()
			wait := time.NewTimer(metricsAPIInlineWait)
			select {
			case <-done:
			case <-wait.C:
			case <-opCtx.Done():
			}
			wait.Stop()
		}
	}
	s.metricsAPIMu.Lock()
	if s.metricsRuntimeID == runtimeID {
		if s.metricsMinMiB > 0 {
			metrics.MemoryMinMiB = s.metricsMinMiB
		}
		if s.metricsCurMiB > 0 {
			metrics.MemoryCurrentMiB = s.metricsCurMiB
		}
		if s.metricsMaxMiB > 0 {
			metrics.MemoryMaxMiB = s.metricsMaxMiB
		}
		if s.metricsVCPUs > 0 && guestVCPUs <= 0 {
			metrics.VCPUs = s.metricsVCPUs
		}
	}
	payload := map[string]any{
		"ready":              true,
		"runtime_id":         runtimeID,
		"cpu_percent":        metrics.CPUPercent,
		"vcpus":              metrics.VCPUs,
		"guest_vcpus":        guestVCPUs,
		"configured_vcpus":   s.metricsVCPUs,
		"memory_used_mib":    metrics.MemoryUsedMiB,
		"memory_used_bytes":  metrics.MemoryUsedBytes,
		"memory_current_mib": metrics.MemoryCurrentMiB,
		"memory_min_mib":     metrics.MemoryMinMiB,
		"memory_max_mib":     metrics.MemoryMaxMiB,
		"disk_used_bytes":    metrics.DiskUsedBytes,
		"disk_total_bytes":   metrics.DiskTotalBytes,
		"net_rx_bytes":       metrics.NetRxBytes,
		"net_tx_bytes":       metrics.NetTxBytes,
		"net_rx_bps":         metrics.NetRxBPS,
		"net_tx_bps":         metrics.NetTxBPS,
		"sampled_unix_ms":    metrics.SampledUnixMS,
	}
	if len(metrics.CPUHistory) > 0 {
		payload["cpu_history"] = append([]float64(nil), metrics.CPUHistory...)
	}
	if len(metrics.MemHistory) > 0 {
		payload["mem_history"] = append([]float64(nil), metrics.MemHistory...)
	}
	s.metricsCache = payload
	s.metricsCacheAt = time.Now()
	out := copyMetricsMap(payload)
	s.metricsAPIMu.Unlock()
	return out, true
}

func (s *daemonServices) runtimeMetrics(ctx context.Context, _ json.RawMessage, controller *controlplane.Controller) (any, error) {
	lifecycle, principal, epoch, ok := s.account.Session()
	if !ok {
		return nil, &control.Fault{Code: "login_required", Message: "Sign in to Runta first"}
	}
	s.metricsAPIMu.Lock()
	// The first call after a quiet spell may answer from the idle refresh's
	// copy (the cloud sends its whole recent history with each sample), so
	// opening the UI never waits for the cloud; from then on the collector
	// samples every second again.
	wasIdle := s.metricsDemandAt.IsZero() || time.Since(s.metricsDemandAt) > metricsDemandWindow
	s.metricsDemandAt = time.Now()
	wake := s.metricsWake
	s.metricsAPIMu.Unlock()
	if wasIdle && wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	offline := s.network != nil && !s.network.Online()
	if offline {
		return map[string]any{"ready": false, "status": "offline"}, nil
	}
	s.mu.Lock()
	channel, runtimeID, current := s.channel, s.config.RuntimeID, s.epoch
	s.mu.Unlock()
	notReady := func() map[string]any {
		status := "unknown"
		if runtimeID != "" {
			status = "unavailable"
		}
		if controller != nil {
			if h, ok := controller.Handlers()["runtime.status"]; ok {
				if val, err := h(ctx, nil); err == nil {
					if rt, ok := val.(controlplane.RuntimeState); ok {
						if runtimeID == "" {
							runtimeID = rt.RuntimeID
							if runtimeID != "" {
								status = "unavailable"
							}
						}
						if rt.Stage == "preparing" || rt.Stage == "retrying" {
							status = "connecting"
						}
						if rt.Stage == "failed" && !rt.Retrying && rt.Preparation["status"] != "billing_restricted" {
							status = "setup_failed"
						}
						if rt.Stage == "offline" {
							status = "offline"
						}
					}
				}
			}
		}
		if token, isRunta := principal.RuntaToken(); isRunta && runtimeID == "" && status != "connecting" && status != "offline" {
			queryCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			client := runta.NewClient(s.home, token)
			owner, err := client.CurrentUser(queryCtx)
			if err == nil {
				runtimes, err := client.List(queryCtx)
				if err == nil {
					status, runtimeID = cloudPresenceStatus(runtimes, owner)
				}
			}
		}
		// A self-hosted computer is paired, so it is never "not created", and
		// no Runta listing will ever settle "unknown": without this the
		// Computers tab said "Checking…" for good (FEN-705).
		if _, isRunta := principal.RuntaToken(); !isRunta && status == "unknown" {
			status = "unavailable"
		}
		return map[string]any{"ready": false, "status": status, "runtime_id": runtimeID}
	}
	if channel == nil || runtimeID == "" || current != epoch {
		return notReady(), nil
	}
	s.metricsAPIMu.Lock()
	if age := time.Since(s.metricsCacheAt); s.metricsCache != nil && s.metricsCache["runtime_id"] == runtimeID && (age <= 950*time.Millisecond || wasIdle && age <= metricsIdleRefresh+2*time.Second) {
		fresh := copyMetricsMap(s.metricsCache)
		s.metricsAPIMu.Unlock()
		return fresh, nil
	}
	s.metricsAPIMu.Unlock()

	opCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	stop := context.AfterFunc(lifecycle, cancel)
	defer stop()

	transport, err := channel.get(opCtx)
	if err != nil || transport == nil || !transport.Supports("system_metrics") {
		return notReady(), nil
	}
	if out, ok := s.fetchMetricsFromTransport(opCtx, transport, principal, runtimeID); ok {
		return out, nil
	}
	return notReady(), nil
}

// Only a complete authenticated listing can establish absence. Failed and
// paused machines still exist and must never offer creation as recovery.
func cloudPresenceStatus(runtimes []runta.Runtime, owner string) (string, string) {
	for _, rt := range runtimes {
		if rt.Owner == owner && runta.IsFennecRuntime(rt) && rt.Status != "deleted" {
			return "unavailable", rt.ID
		}
	}
	return "not_created", ""
}
