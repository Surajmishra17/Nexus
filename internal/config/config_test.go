package config

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	obs "nexus/internal/observability"
	"nexus/internal/resilience"
)

func fixture() Snapshot {
	return Snapshot{0, []Plan{{1, "free", 10, 2}}, []Route{{1, resilience.Default(), "users", "GET", "/api/users/{id}", "/api", "users:read", "round_robin", []Backend{{"http://localhost:8081", 1}}}}}
}

func TestValidation(t *testing.T) {
	if err := Validate(fixture()); err != nil {
		t.Fatal(err)
	}
	reject := func(s Snapshot) {
		t.Helper()
		if Validate(s) == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	for _, url := range []string{"ftp://localhost:80", "https://:443", "http://user:pass@localhost:80", "http://localhost:99999", "http://example.org:80", "http://127.0.0.1:80/path", "http://localhost:80?x"} {
		s := fixture()
		s.Routes[0].Backends[0].URL = url
		reject(s)
	}
	for _, v := range []float64{0, -1, math.NaN(), math.Inf(1), 1e8} {
		s := fixture()
		s.Plans[0].Refill = v
		reject(s)
	}
	for _, v := range []int{0, -1, 1000001} {
		s := fixture()
		s.Plans[0].Capacity = v
		reject(s)
		s = fixture()
		s.Routes[0].Backends[0].Weight = v
		reject(s)
	}
	for _, change := range []func(*Route){
		func(r *Route) { r.Policy.AttemptTimeoutMS = 7000 },
		func(r *Route) { r.Algorithm = "random" },
		func(r *Route) { r.Method = "BAD" },
		func(r *Route) { r.Path = "/api/{x}/{x}" },
		func(r *Route) { r.Path = "/health"; r.Prefix = "" },
		func(r *Route) { r.Prefix = "/ap" },
		func(r *Route) { r.Backends = append(r.Backends, r.Backends[0]) },
		func(r *Route) {
			r.Algorithm = "direct"
			r.Backends = append(r.Backends, Backend{"https://localhost:443", 2})
		},
	} {
		s := fixture()
		change(&s.Routes[0])
		reject(s)
	}
	s := fixture()
	s.Routes = append(s.Routes, s.Routes[0])
	reject(s)
	s.Routes[1].Name = "other"
	s.Routes[1].Path = "/api/{name}/details"
	reject(s)
}

func TestRefresh(t *testing.T) {
	ctx := t.Context()
	s := fixture()
	var failure error
	builds := 0
	m := NewManager(func(context.Context) (Snapshot, error) { return s, failure }, func(s Snapshot) (http.Handler, error) {
		builds++
		n := s.Plans[0].Capacity
		if n == 99 {
			return nil, errors.New("build")
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200 + n) }), nil
	})
	request := func() int {
		w := httptest.NewRecorder()
		m.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		return w.Code
	}
	m.Metrics = obs.New(nil)
	if request() != 503 || m.Refresh(ctx) != nil || m.Refresh(ctx) != nil || builds != 1 {
		t.Fatal("initial or redundant build")
	}
	m.Metrics.LastSuccess.Set(0)
	if m.Refresh(ctx) != nil || testutil.ToFloat64(m.Metrics.LastSuccess) == 0 || testutil.ToFloat64(m.Metrics.Reload.WithLabelValues("unchanged")) != 2 {
		t.Fatal("unchanged timestamp")
	}
	failure = errors.New("offline")
	if m.Refresh(ctx) == nil || request() != 210 {
		t.Fatal("lost config during outage")
	}
	failure = nil
	for _, n := range []int{0, 99} {
		s = fixture()
		s.Plans[0].Capacity = n
		if m.Refresh(ctx) == nil || request() != 210 {
			t.Fatal("published failed replacement")
		}
	}
	if testutil.ToFloat64(m.Metrics.Reload.WithLabelValues("invalid")) != 1 {
		t.Fatal("invalid reload")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				if n := request(); n != 210 && n != 211 {
					t.Errorf("partial snapshot %d", n)
				}
			}
		})
	}
	for i := range 100 {
		s = fixture()
		s.Plans[0].Capacity += i % 2
		if err := m.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	if request() != 211 {
		t.Fatal("replacement missing")
	}
}
