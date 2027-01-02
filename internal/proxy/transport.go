package proxy

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"nexus/internal/loadbalancer"
	obs "nexus/internal/observability"
	"nexus/internal/resilience"
)

var (
	errUnavailable = errors.New("no eligible backend")
	errTimeout     = errors.New("upstream timeout")
	shared         = &http.Transport{
		DialContext:           (&net.Dialer{Timeout: time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   2 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: time.Second,
		MaxIdleConns:          256, MaxIdleConnsPerHost: 100,
		ForceAttemptHTTP2: true,
		// The route timer covers response headers too, including policies longer than 2s.
	}
)

type transport struct {
	route           string
	policy          resilience.Policy
	targets         map[*loadbalancer.Backend]*url.URL
	selector        loadbalancer.Selector
	base            http.RoundTripper
	delay           func(int) time.Duration
	lastUnavailable atomic.Int64
	lastFailure     atomic.Int64
	lastRetry       atomic.Int64
}

func (t *transport) pick(used map[*loadbalancer.Backend]bool) (*loadbalancer.Backend, *resilience.Permit) {
	for len(used) < len(t.targets) {
		b := t.selector.Select(used)
		if b == nil {
			break
		}
		used[b] = true
		if permit := b.Acquire(); permit != nil {
			return b, permit
		}
	}
	return nil, nil
}

func (t *transport) alternative(used map[*loadbalancer.Backend]bool) bool {
	for b := range t.targets {
		if !used[b] && b.Eligible() {
			return true
		}
	}
	return false
}

// Rate limit repetitive events per route. Circuit transitions are always logged.
func shouldLog(last *atomic.Int64, interval int64) bool {
	prev := last.Load()
	now := time.Now().Unix()
	return now-prev >= interval && last.CompareAndSwap(prev, now)
}

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	ctx := r.Context()
	end := time.Now().Add(time.Duration(t.policy.TotalTimeoutMS) * time.Millisecond)
	used := make(map[*loadbalancer.Backend]bool)
	retry := resilience.Replayable(r)
	x := obs.From(ctx)
	reason, id := "", ""
	if x != nil {
		id = x.ID
	}
	var resp *http.Response
	var err error
	for attempt := 1; ; attempt++ {
		if ctx.Err() != nil {
			if resp != nil {
				resp.Body.Close()
			}
			if attempt == 1 && r.Body != nil {
				r.Body.Close()
			}
			return nil, ctx.Err()
		}
		b, permit := t.pick(used)
		if b == nil {
			if attempt > 1 {
				return resp, err
			}
			if r.Body != nil {
				r.Body.Close()
			}
			if shouldLog(&t.lastUnavailable, 5) {
				slog.Warn("no eligible backend", "event", "unavailable", "request_id", id, "route", t.route)
			}
			return nil, errUnavailable
		}
		if resp != nil {
			resp.Body.Close()
		} // no draining of unbounded streams
		start := time.Now()
		budget := min(time.Duration(t.policy.AttemptTimeoutMS)*time.Millisecond, end.Sub(start))
		if budget <= 0 {
			permit.Release()
			if r.Body != nil {
				r.Body.Close()
			}
			return nil, errTimeout
		}
		target := t.targets[b]
		var informational atomic.Bool
		if attempt > 1 && x != nil {
			x.Route.Retries.WithLabelValues(reason).Inc()
		}
		resp, err = t.send(r, target, budget, permit, &informational)
		status := 0
		if resp != nil {
			status = resp.StatusCode
			if status == http.StatusSwitchingProtocols && x != nil {
				x.Upgraded = true
			}
		}
		result := resilience.Classify(ctx.Err(), status, err)
		reason = result.Reason
		backendID := "direct"
		if stats := b.Breaker.Stats; stats != nil {
			backendID = stats.ID
			stats.Time.Observe(time.Since(start).Seconds())
			outcome := reason
			if status >= 500 && reason == "response" {
				outcome = "server_error"
			}
			stats.Attempts.WithLabelValues(outcome).Inc()
			if reason == "timeout" {
				stats.Timeouts.Inc()
			}
		}
		if attempt > 1 && x != nil && result.Result == resilience.Success && status >= 200 && status < 400 {
			x.Route.Recovered.Inc()
		}
		permit.Record(result.Result)
		if err != nil {
			permit.Release()
		}
		if ctx.Err() != nil {
			if resp != nil {
				resp.Body.Close()
			}
			return nil, ctx.Err()
		}
		if result.Reason == "timeout" {
			err = errTimeout
		}
		if result.Result != resilience.Success && shouldLog(&t.lastFailure, 1) {
			slog.Warn("upstream attempt", "event", "upstream_failure", "route", t.route, "request_id", id, "backend_id", backendID, "attempt", attempt, "reason", result.Reason, "status", status, "duration_ms", time.Since(start).Milliseconds())
		}
		if informational.Load() || !retry || !result.Retry || attempt > t.policy.MaxRetries || !t.alternative(used) {
			return resp, err
		}
		delay := t.delay(attempt)
		if delay >= time.Until(end) {
			return resp, err
		}
		if shouldLog(&t.lastRetry, 1) {
			slog.Info("retry scheduled", "event", "retry", "request_id", id, "route", t.route, "attempt", attempt+1, "backoff", delay)
		}
		if waitErr := resilience.Wait(ctx, delay); waitErr != nil {
			if resp != nil {
				resp.Body.Close()
			}
			return nil, waitErr
		}
	}
}

// Stop the header timer at RoundTrip return. A normal WithTimeout would also
// cut off reads of a successful streaming response after the deadline.
func (t *transport) send(r *http.Request, target *url.URL, budget time.Duration, p *resilience.Permit, informational *atomic.Bool) (*http.Response, error) {
	ctx, cancel := context.WithCancel(r.Context())
	timer := time.AfterFunc(budget, cancel)
	// ReverseProxy may immediately forward 1xx headers to the downstream.
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{Got1xxResponse: func(int, textproto.MIMEHeader) error { informational.Store(true); return nil }})
	out := r.Clone(ctx)
	out.URL.Scheme, out.URL.Host, out.Host = target.Scheme, target.Host, target.Host
	resp, err := t.base.RoundTrip(out)
	if !timer.Stop() {
		cancel()
		if resp != nil {
			resp.Body.Close()
		}
		return nil, context.DeadlineExceeded
	}
	if err != nil {
		cancel()
		return nil, err
	}
	// Also free capacity if the client disconnects while the consumer is idle.
	stop := context.AfterFunc(r.Context(), p.Release)
	body := &heldBody{ReadCloser: resp.Body, finish: func() { stop(); cancel(); p.Release() }}
	if rw, ok := resp.Body.(io.ReadWriteCloser); ok && resp.StatusCode == 101 {
		resp.Body = struct {
			io.ReadCloser
			io.Writer
		}{body, rw}
	} else {
		resp.Body = body
	}
	return resp, nil
}

type heldBody struct {
	io.ReadCloser
	finish func()
	once   sync.Once
	err    error
}

func (b *heldBody) Read(buf []byte) (int, error) {
	n, err := b.ReadCloser.Read(buf)
	if err != nil {
		b.Close()
	}
	return n, err
}

func (b *heldBody) Close() error {
	b.once.Do(func() { b.err = b.ReadCloser.Close(); b.finish() })
	return b.err
}
