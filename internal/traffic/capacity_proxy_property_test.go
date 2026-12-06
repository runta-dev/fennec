package traffic

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/rand"
	"net/http"
	"net/http/httptrace"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A measurement whose peer chain has any certificate issued by the HTTPS
// egress proxy is rejected wherever that certificate sits, and sets no SSH
// budget.
func TestPropertyCapacityRejectsAnyProxyIssuedChain(t *testing.T) {
	proptest.Run(t, 50, func(t *testing.T, r *rand.Rand) {
		var chain []*x509.Certificate
		proxied := false
		for i := 0; i < 1+r.Intn(4); i++ {
			var issuer string
			switch r.Intn(4) {
			case 0:
				issuer = "Runta Egress CA"
				proxied = true
			case 1:
				issuer = "runta-egress-gateway-intermediate:" + proptest.Word(r, 8)
				proxied = true
			default:
				issuer = proptest.Pick(r, "R3", "ISRG Root X1", "Runta Egress", "runta-egress-gateway", "GTS CA 1C3") + proptest.Word(r, 3)
			}
			chain = append(chain, &x509.Certificate{Issuer: pkix.Name{CommonName: issuer}})
		}
		monitor := NewCapacityMonitor()
		applied := false
		monitor.SetTarget(func(Config) error { applied = true; return nil })
		monitor.client = &http.Client{Transport: capacityTransport(func(request *http.Request) (*http.Response, error) {
			httptrace.ContextClientTrace(request.Context()).WroteRequest(httptrace.WroteRequestInfo{})
			// Slower than 1 GiB/s, so the measurement is in range.
			time.Sleep(200 * time.Microsecond)
			return &http.Response{StatusCode: 204, Header: make(http.Header), Body: http.NoBody,
				TLS: &tls.ConnectionState{PeerCertificates: chain}}, nil
		})}
		_, err := monitor.Detect(context.Background(), DefaultCapacityConfig())
		if (err != nil) != proxied || applied == proxied {
			t.Fatalf("chain proxied %v: err %v, budget applied %v", proxied, err, applied)
		}
		if proxied && monitor.Detected() != 0 {
			t.Fatalf("a proxied measurement reported %d B/s", monitor.Detected())
		}
	})
}
