package updater

import (
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"fennec/internal/telemetry"
)

// One collector per staging operation. Only body reads happen concurrently.
// Bytes include probes and repeated reads, but never bytes reused from disk.
type downloadMetrics struct {
	method, fallback string
	parts            int
	parallelFailed   bool
	size             int64
	bytes            atomic.Int64
	elapsed          time.Duration
	active           time.Time
}

func (m *downloadMetrics) begin(size int64) {
	if m == nil {
		return
	}
	m.method, m.parts, m.fallback = "single", 1, ""
	if size > 0 {
		m.size = size
	}
	m.active = time.Now()
}
func (m *downloadMetrics) stop() {
	if m != nil && !m.active.IsZero() {
		m.elapsed += time.Since(m.active)
		m.active = time.Time{}
	}
}
func (m *downloadMetrics) fallBack(reason string) {
	if m != nil {
		m.method, m.fallback, m.parts = "fallback", reason, 1
	}
}
func (m *downloadMetrics) fields(step string) telemetry.Fields {
	f := telemetry.Fields{"step": step}
	if m == nil || m.method == "" {
		return f
	}
	elapsed := m.elapsed
	if !m.active.IsZero() {
		elapsed += time.Since(m.active)
	}
	f["download_method"], f["download_parts"] = m.method, m.parts
	f["download_bytes"], f["package_bytes"] = m.bytes.Load(), m.size
	f["download_ms"] = elapsed.Milliseconds()
	if m.fallback != "" {
		f["fallback_reason"] = m.fallback
	}
	return f
}

type downloadTransport struct {
	base    http.RoundTripper
	metrics *downloadMetrics
}

func (t downloadTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(r)
	if resp != nil && resp.Body != nil {
		resp.Body = &downloadBody{ReadCloser: resp.Body, metrics: t.metrics}
	}
	return resp, err
}

type downloadBody struct {
	io.ReadCloser
	metrics *downloadMetrics
}

func (b *downloadBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.metrics.bytes.Add(int64(n))
	return n, err
}

// The cached-file check happens before StepVerify. Exclude its hash work too.
func (m *downloadMetrics) cachedSHA256(path string) string {
	if m == nil {
		return fileSHA256(path)
	}
	active := !m.active.IsZero()
	m.stop()
	sum := fileSHA256(path)
	if active {
		m.active = time.Now()
	}
	return sum
}
