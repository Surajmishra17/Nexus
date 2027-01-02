package router

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"nexus/internal/auth"
	"nexus/internal/config"
	obs "nexus/internal/observability"
	"nexus/internal/resilience"
)

type unavailable struct{}

func (unavailable) FindClient(context.Context, string) (auth.Client, error) {
	return auth.Client{}, errors.New("offline")
}

func TestAuthFailure(t *testing.T) {
	mux := PublicMux()
	Register(mux, config.Route{Method: "GET", Path: "/protected"}, http.NotFoundHandler(), unavailable{}, nil)
	req := httptest.NewRequest("GET", "/protected", nil)
	req.Header.Set("X-API-Key", strings.Repeat("x", 67))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 503 {
		t.Fatal(w.Code)
	}
}

func TestPoolLifecycle(t *testing.T) {
	ready := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			select {
			case <-ready:
			case <-r.Context().Done():
			}
			return
		}
		if r.URL.RequestURI() != "/users/1?q=2" {
			t.Error(r.URL)
		}
	}))
	defer server.Close()
	b := New(t.Context(), auth.NewMemoryStore(), &redis.Client{})
	defer b.Close()
	b.Metrics = obs.New(nil)
	r := config.Route{Name: "users", Method: "GET", Path: "/api/users/{id}", Prefix: "/api", Permission: "users:read", Algorithm: "weighted_round_robin", Backends: []config.Backend{{URL: server.URL, Weight: 1}}}
	build := func(n int) *pool {
		s := config.Snapshot{Routes: []config.Route{r}, Plans: []config.Plan{{ID: 1, Name: "free", Capacity: n, Refill: 2}}}
		if _, err := b.Build(s); err != nil {
			t.Fatal(err)
		}
		return b.pools[r.Name]
	}
	status := func(p *pool) int {
		w := httptest.NewRecorder()
		p.handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/users/1?q=2", nil))
		return w.Code
	}
	old := build(10)
	checkHealth := func(value string) {
		t.Helper()
		w := httptest.NewRecorder()
		b.Metrics.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), `nexus_backend_healthy{backend="`+old.backends[0].Breaker.Stats.ID+`",route="users"} `+value) {
			t.Fatal("unexpected health metric", value)
		}
	}
	checkHealth("0")
	if old.backends[0].Breaker.Observe(old.backends[0].IsAlive()).Healthy {
		t.Fatal("initial health")
	}
	if status(old) != 503 {
		t.Fatal("unprobed backend received traffic")
	}
	close(ready)
	deadline := time.Now().Add(3 * time.Second)
	for !old.backends[0].IsAlive() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if status(old) != 200 || build(20) != old {
		t.Fatal("healthy pool not reused")
	}
	checkHealth("1")
	r.Backends = nil
	empty := build(20)
	old.backends[0].SetAlive(true)
	if status(empty) != 503 || status(old) != 200 {
		t.Fatal("disabled backend leaked or old snapshot broken")
	}
}

func TestPolicyReload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	b := New(t.Context(), auth.NewMemoryStore(), &redis.Client{})
	defer b.Close()
	b.Metrics = obs.New(nil)
	policy := resilience.Default()
	route := config.Route{ID: 1, Name: "users", Method: "GET", Path: "/api/users/{id}", Prefix: "/api", Permission: "users:read", Algorithm: "round_robin"}
	m := config.NewManager(func(context.Context) (config.Snapshot, error) {
		route.Policy = policy
		route.Backends = []config.Backend{{URL: server.URL, Weight: 1}}
		return config.Snapshot{Routes: []config.Route{route}}, nil
	}, b.Build)
	refresh := func() *pool {
		if err := m.Refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		return b.pools["users"]
	}
	old := refresh()
	br := old.backends[0].Breaker
	slot := br.Acquire()
	defer slot.Release()
	slot.Record(resilience.Failure)
	policy.MaxConcurrentRequests = 1
	next := refresh()
	if next == old || next.selector != old.selector || next.backends[0].Breaker != br || br.Available() || br.Snapshot().Failures != 1 {
		t.Fatal("lost live state")
	}
	policy.FailureThreshold = 0
	if m.Refresh(t.Context()) == nil || b.pools["users"] != next {
		t.Fatal("invalid policy published")
	}
	policy.FailureThreshold = 1
	route.Policy = policy
	// Exercise a remove/re-enable cycle while the original stream still holds capacity.
	if _, err := b.Build(config.Snapshot{}); err != nil {
		t.Fatal(err)
	}

	if _, err := b.Build(config.Snapshot{Routes: []config.Route{route}}); err != nil {
		t.Fatal(err)
	}
	if b.pools["users"].backends[0].Breaker != br {
		t.Fatal("second allowance on reactivation")
	}
	route.ID++
	if refresh().backends[0].Breaker == br {
		t.Fatal("identity reused")
	}
}
