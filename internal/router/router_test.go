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
	r.Backends = nil
	empty := build(20)
	old.backends[0].SetAlive(true)
	if status(empty) != 503 || status(old) != 200 {
		t.Fatal("disabled backend leaked or old snapshot broken")
	}
}
