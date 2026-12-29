package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"nexus/internal/resilience"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"nexus/internal/auth"
	"nexus/internal/config"
	"nexus/internal/loadbalancer"
	"nexus/internal/proxy"
	"nexus/internal/ratelimiter"
	"nexus/internal/router"
)

type testLimiter func(string) ratelimiter.Result

func (f testLimiter) Allow(_ context.Context, key string) (ratelimiter.Result, error) {
	return f(key), nil
}

func TestGatewayRoutes(t *testing.T) {
	backend := func(service string) http.Handler {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-API-Key") != "" {
				t.Error("API key forwarded to backend")
			}
			fmt.Fprintf(w, "%s %s", service, r.URL.RequestURI())
		}))
		t.Cleanup(server.Close)
		handler, err := proxy.NewReverseProxy(server.URL, "/api")
		if err != nil {
			t.Fatal(err)
		}
		return handler
	}
	users := loadbalancer.NewWeightedRoundRobin([]*loadbalancer.Backend{
		loadbalancer.NewBackend("users", backend("users"), 1),
	})
	orders := backend("orders")
	free, premium := "nx_"+strings.Repeat("a", 64), "nx_"+strings.Repeat("b", 64)
	store := auth.NewMemoryStore()
	store.AddClient(auth.HashAPIKey(free), auth.Client{ID: "one", Active: true, Plan: "free", Capacity: 10, Permissions: []string{"users:read"}})
	store.AddClient(auth.HashAPIKey(premium), auth.Client{ID: "two", Active: true, Plan: "premium", Capacity: 100, Permissions: []string{"users:read", "orders:read"}})

	for _, tc := range []struct {
		method, path, key string
		status            int
		body, bucket      string
	}{
		{"GET", "/", "", 200, "Welcome to Nexus", ""},
		{"GET", "/health", "", 200, `"status":"healthy"`, ""},
		{"GET", "/version", "", 200, `"version":`, ""},
		{"GET", "/unknown", "", 404, "", ""},
		{"POST", "/api/users/42", free, 405, "", ""},
		{"GET", "/api/users/42", "", 401, "", ""},
		{"GET", "/api/orders/42", "nx_" + strings.Repeat("c", 64), 401, "", ""},
		{"GET", "/api/orders/42", free, 403, "", ""},
		{"GET", "/api/users/42?full=true", free, 200, "users /users/42?full=true", "free/users:one"},
		{"GET", "/api/users/42", premium, 200, "users /users/42", "premium/users:two"},
		{"GET", "/api/orders/42", premium, 200, "orders /orders/42", "premium/orders:two"},
		{"GET", "/api/users/42", free, 429, "Rate limit exceeded", "free/users:one"},
	} {
		t.Run(fmt.Sprintf("%s %s %d", tc.method, tc.path, tc.status), func(t *testing.T) {
			var bucket string
			limiters := map[string]ratelimiter.Limiter{}
			for _, plan := range []string{"free", "premium"} {
				limiters[plan] = testLimiter(func(key string) ratelimiter.Result {
					bucket = plan + "/" + key
					return ratelimiter.Result{Allowed: tc.status != 429, RetryAfter: time.Second}
				})
			}
			mux := router.PublicMux()
			router.Register(mux, config.Route{Name: "users", Method: "GET", Path: "/api/users/{id}", Permission: "users:read"}, users, store, func(c auth.Client) (ratelimiter.Limiter, int) { return limiters[c.Plan], c.Capacity })
			router.Register(mux, config.Route{Name: "orders", Method: "GET", Path: "/api/orders/{id}", Permission: "orders:read"}, orders, store, func(c auth.Client) (ratelimiter.Limiter, int) { return limiters[c.Plan], c.Capacity })
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.key != "" {
				req.Header.Set("X-API-Key", tc.key)
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.body) || bucket != tc.bucket {
				t.Fatalf("got %d %q bucket %q, want %d containing %q bucket %q", w.Code, w.Body.String(), bucket, tc.status, tc.body, tc.bucket)
			}
			if tc.status == 429 && w.Header().Get("Retry-After") != "1" {
				t.Error("expected Retry-After: 1")
			}
		})
	}
}

type countingStore struct{ calls int }

func (s *countingStore) FindClient(context.Context, string) (auth.Client, error) {
	s.calls++
	return auth.Client{Active: true, ID: "test", Permissions: []string{"users:read"}}, nil
}

func TestFailoverChargesOnce(t *testing.T) {
	p := resilience.Default()
	p.AttemptTimeoutMS = 250
	p.RetryBaseDelayMS = 1
	var calls atomic.Int32
	var bs []*loadbalancer.Backend
	for i := range 3 {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.Header.Get("X-API-Key") != "" || r.URL.RequestURI() != "/users/42?x=1" || r.Header.Get("X-Forwarded-For") == "spoof" {
				t.Error("unsafe rewrite")
			}
			switch i {
			case 0:
				w.WriteHeader(503)
			case 1:
				<-r.Context().Done()
			case 2:
				fmt.Fprint(w, "healthy")
			}
		}))
		t.Cleanup(server.Close)
		b := loadbalancer.NewBackend(server.URL, nil, 1)
		b.Breaker.Configure(p)
		bs = append(bs, b)
	}
	h := proxy.NewRoute("users", "/api", p, bs, loadbalancer.NewWeightedRoundRobin(bs))
	store := &countingStore{}
	tokens := 0
	mux := router.PublicMux()
	router.Register(mux, config.Route{Name: "users", Method: "GET", Path: "/api/users/{id}", Permission: "users:read"}, h, store, func(auth.Client) (ratelimiter.Limiter, int) {
		return testLimiter(func(string) ratelimiter.Result { tokens++; return ratelimiter.Result{Allowed: true} }), 10
	})
	req := httptest.NewRequest("GET", "/api/users/42?x=1", nil)
	req.Header.Set("X-API-Key", strings.Repeat("x", 67))
	req.Header.Set("X-Forwarded-For", "spoof")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 200 || w.Body.String() != "healthy" || store.calls != 1 || tokens != 1 || calls.Load() != 3 {
		t.Fatal(w.Code, w.Body, store.calls, tokens, calls.Load())
	}
}
