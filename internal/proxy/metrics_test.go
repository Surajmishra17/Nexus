package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	obs "nexus/internal/observability"
	"nexus/internal/resilience"
)

func TestGateMetrics(t *testing.T) {
	p := resilience.Default()
	p.MaxConcurrentRequests = 1
	p.FailureThreshold = 1
	failure := error(context.Canceled)
	h, bs := fixture(p, 1, func(*http.Request) (*http.Response, error) { return nil, failure })
	b := bs[0]
	stats := obs.NewBackend("demo")
	b.Breaker.Stats = stats
	call := func() { h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil)) }
	slot := b.Acquire()
	call()
	slot.Release()
	call()
	if testutil.ToFloat64(stats.Rejected) != 1 || testutil.ToFloat64(stats.Timeouts) != 0 {
		t.Fatal("rejection or cancellation")
	}
	failure = context.DeadlineExceeded
	call()
	before := b.Breaker.Snapshot()
	if b.Breaker.Observe(true).Circuit != 1 || b.Breaker.Snapshot() != before || testutil.ToFloat64(stats.Transitions.WithLabelValues("CLOSED", "OPEN")) != 1 || testutil.ToFloat64(stats.Timeouts) != 1 {
		t.Fatal("timeout and transition")
	}
}
