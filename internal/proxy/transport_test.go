package proxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"nexus/internal/loadbalancer"
	"nexus/internal/resilience"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func fixture(p resilience.Policy, n int, f roundTrip) (*httputil.ReverseProxy, []*loadbalancer.Backend) {
	var bs []*loadbalancer.Backend
	for i := range n {
		b := loadbalancer.NewBackend(fmt.Sprintf("http://localhost:%d", 8081+i), nil, 1)
		b.Breaker.Configure(p)
		bs = append(bs, b)
	}
	h := NewRoute("users", "/api", p, bs, loadbalancer.NewRoundRobin(bs)).(*httputil.ReverseProxy)
	tr := h.Transport.(*transport)
	tr.base = f
	tr.delay = func(int) time.Duration { return 0 }
	return h, bs
}

type tracked struct {
	io.Reader
	closed int
}

func (b *tracked) Close() error { b.closed++; return nil }
func response(code int, b io.ReadCloser) *http.Response {
	return &http.Response{StatusCode: code, Header: http.Header{"X-Final": {"yes"}}, Body: b, ContentLength: -1}
}

func TestAttempts(t *testing.T) {
	for _, tc := range []struct {
		method  string
		code, n int
	}{
		{"GET", 502, 3}, {"GET", 503, 3}, {"HEAD", 504, 3}, {"GET", 500, 1}, {"GET", 404, 1}, {"GET", 429, 1}, {"POST", 503, 1}, {"PATCH", 503, 1}, {"PUT", 502, 1},
	} {
		var bodies []*tracked
		seen := map[string]bool{}
		h, bs := fixture(resilience.Default(), 4, func(r *http.Request) (*http.Response, error) {
			if seen[r.Host] || r.URL.RequestURI() != "/api/users/1?q=2" || r.Method != tc.method || r.Header.Get("X-API-Key") != "" {
				t.Fatal("rewrite or duplicate", r.URL)
			}
			seen[r.Host] = true
			b := &tracked{Reader: strings.NewReader("final")}
			bodies = append(bodies, b)
			return response(tc.code, b), nil
		})
		req := httptest.NewRequest(tc.method, "/api/api/users/1?q=2", nil)
		req.Header.Set("X-API-Key", "secret")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if len(seen) != tc.n || w.Code != tc.code || w.Header().Get("X-Final") != "yes" || w.Body.String() != "final" {
			t.Fatal(tc, w, len(seen))
		}
		for i, b := range bodies {
			if b.closed != 1 || bs[i].Breaker.Snapshot().InFlight != 0 {
				t.Fatal("cleanup")
			}
		}
	}
}

func TestErrorsAndAdmission(t *testing.T) {
	p := resilience.Default()
	p.FailureThreshold = 1
	p.MaxConcurrentRequests = 1
	calls := 0
	h, bs := fixture(p, 1, func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, &net.OpError{Err: errors.New("refused")}
	})
	check := func(code int) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != code || w.Header().Get("Content-Type") != "application/json" {
			t.Fatal(w)
		}
	}
	b := bs[0]
	b.SetAlive(false)
	check(503)
	b.SetAlive(true)
	slot := b.Breaker.Acquire()
	check(503)
	slot.Release()
	check(502)
	b.SetAlive(true)
	check(503)
	if calls != 1 || b.Breaker.Snapshot().InFlight != 0 {
		t.Fatal(calls)
	}
}

func TestHeaderBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := resilience.Default()
		p.TotalTimeoutMS = 3000
		calls := 0
		h, bs := fixture(p, 3, func(r *http.Request) (*http.Response, error) {
			calls++
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		start := time.Now()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != 504 || calls != 2 || time.Since(start) != 3*time.Second {
			t.Fatal(w.Code, calls, time.Since(start))
		}
		for _, b := range bs {
			if b.Breaker.Snapshot().InFlight != 0 {
				t.Fatal("leak")
			}
		}
	})
}

func TestStreamLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var upstream context.Context
		raw := &tracked{Reader: strings.NewReader("slow")}
		h, bs := fixture(resilience.Default(), 1, func(r *http.Request) (*http.Response, error) {
			upstream = r.Context()
			return response(200, raw), nil
		})
		resp, err := h.Transport.RoundTrip(httptest.NewRequest("GET", "/", nil))
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		if upstream.Err() != nil || bs[0].Breaker.Observe(true).Busy != 1 || bs[0].Breaker.Snapshot().InFlight != 1 || raw.closed != 0 {
			t.Fatal("premature cleanup")
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		resp.Body.Close()
		if string(data) != "slow" || err != nil || upstream.Err() == nil || raw.closed != 1 || bs[0].Breaker.Observe(true).Busy != 0 || bs[0].Breaker.Snapshot().InFlight != 0 {
			t.Fatal("stream cleanup")
		}
	})
}

func TestDisconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	h, bs := fixture(resilience.Default(), 2, func(r *http.Request) (*http.Response, error) {
		cancel()
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	_, err := h.Transport.RoundTrip(httptest.NewRequestWithContext(ctx, "GET", "/", nil))
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, b := range bs {
		if s := b.Breaker.Snapshot(); s.Failures != 0 || s.InFlight != 0 {
			t.Fatal(s)
		}
	}
}

func TestRecoveryOverHTTP(t *testing.T) {
	p := resilience.Default()
	p.OpenTimeoutMS = 100
	p.FailureThreshold = 1
	codes := make(chan int, 3)
	codes <- 500
	codes <- 200
	codes <- 200
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case code := <-codes:
			w.WriteHeader(code)
		default:
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	b := loadbalancer.NewBackend(server.URL, nil, 1)
	b.Breaker.Configure(p)
	bs := []*loadbalancer.Backend{b}
	h := NewRoute("users", "", p, bs, loadbalancer.NewWeightedRoundRobin(bs))
	for i, want := range []int{500, 503, 200, 200} {
		if i == 2 {
			time.Sleep(120 * time.Millisecond)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if w.Code != want {
			t.Fatal(w.Code)
		}
	}
	if b.Breaker.Snapshot().State != resilience.Closed {
		t.Fatal("no recovery")
	}
}
func TestRetryLosesCandidate(t *testing.T) {
	raw := &tracked{Reader: strings.NewReader("original")}
	h, bs := fixture(resilience.Default(), 2, func(r *http.Request) (*http.Response, error) {
		return response(503, raw), nil
	})
	h.Transport.(*transport).delay = func(int) time.Duration { bs[1].SetAlive(false); return 0 }
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 503 || w.Body.String() != "original" || raw.closed != 1 {
		t.Fatal(w.Code, w.Body)
	}
}

func TestCanceledStreamAndReadError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, disconnect := range []bool{true, false} {
			ctx, cancel := context.WithCancel(t.Context())
			raw := &tracked{Reader: io.MultiReader(strings.NewReader(""), brokenReader{})}
			h, bs := fixture(resilience.Default(), 1, func(r *http.Request) (*http.Response, error) { return response(200, raw), nil })
			resp, err := h.Transport.RoundTrip(httptest.NewRequestWithContext(ctx, "GET", "/", nil))
			if err != nil {
				cancel()
				t.Fatal(err)
			}
			if disconnect {
				cancel()
				synctest.Wait()
			} else {
				if _, err = io.ReadAll(resp.Body); err != io.ErrUnexpectedEOF {
					cancel()
					t.Fatal(err)
				}
			}
			if bs[0].Breaker.Snapshot().InFlight != 0 {
				cancel()
				t.Fatal("capacity leaked")
			}
			resp.Body.Close()
			cancel()
			if raw.closed != 1 {
				t.Fatal(raw.closed)
			}
		}
	})
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
