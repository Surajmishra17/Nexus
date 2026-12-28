package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"nexus/internal/auth"
	"nexus/internal/ratelimiter"
)

type mockLimiter struct {
	result ratelimiter.Result
	err    error
}

func (m mockLimiter) Allow(
	ctx context.Context,
	key string,
) (ratelimiter.Result, error) {
	return m.result, m.err
}

func TestRateLimitMiddleware(t *testing.T) {
	client := auth.Client{ID: "client-1", Plan: "free", Capacity: 10, Active: true}

	tests := []struct {
		name     string
		client   *auth.Client
		limiter  mockLimiter
		expected int
	}{
		{
			name:     "Missing authenticated client",
			expected: http.StatusUnauthorized,
		},
		{
			name:     "Missing rate limit policy",
			client:   &auth.Client{ID: "client-2", Plan: "unknown", Active: true},
			expected: http.StatusServiceUnavailable,
		},
		{
			name:   "Allowed request",
			client: &client,
			limiter: mockLimiter{
				result: ratelimiter.Result{
					Allowed:   true,
					Remaining: 9,
				},
			},
			expected: http.StatusOK,
		},
		{
			name:   "Rate limit exceeded",
			client: &client,
			limiter: mockLimiter{
				result: ratelimiter.Result{
					Allowed:    false,
					RetryAfter: time.Second,
				},
			},
			expected: http.StatusTooManyRequests,
		},
		{
			name:   "Redis unavailable",
			client: &client,
			limiter: mockLimiter{
				err: errors.New("Redis unavailable"),
			},
			expected: http.StatusServiceUnavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			called := false

			next := http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					called = true
					w.WriteHeader(http.StatusOK)
				},
			)

			handler := RateLimit(
				map[string]ratelimiter.Limiter{"free": tt.limiter},
				"users",
			)(next)

			req := httptest.NewRequest(
				http.MethodGet,
				"/api/users/123",
				nil,
			)

			if tt.client != nil {
				req = req.WithContext(auth.WithClient(req.Context(), *tt.client))
			}

			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, req)

			if recorder.Code != tt.expected {
				t.Fatalf(
					"expected %d, got %d",
					tt.expected,
					recorder.Code,
				)
			}

			if called != (tt.expected == http.StatusOK) {
				t.Fatal("Unexpected backend invocation")
			}
		})
	}
}

func TestSnapshotCapacity(t *testing.T) {
	policy := func(c auth.Client) (ratelimiter.Limiter, int) {
		if c.PlanID != 7 {
			return nil, 0
		}
		return mockLimiter{result: ratelimiter.Result{Allowed: true, Remaining: 19}}, 20
	}
	h := RateLimitWith("users", policy)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	for _, id := range []int64{7, 8} {
		req := httptest.NewRequest("GET", "/", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req.WithContext(auth.WithClient(req.Context(), auth.Client{PlanID: id, Capacity: 50})))
		if id == 7 && (w.Code != 200 || w.Header().Get("X-RateLimit-Limit") != "20" || w.Header().Get("X-RateLimit-Remaining") != "19") {
			t.Fatal("header mismatch")
		}
		if id == 8 && w.Code != 503 {
			t.Fatal("unknown plan allowed")
		}
	}
}
