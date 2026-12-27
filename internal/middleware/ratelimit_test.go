package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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

	tests := []struct {
		name     string
		limiter  mockLimiter
		expected int
	}{
		{
			name: "Allowed request",
			limiter: mockLimiter{
				result: ratelimiter.Result{
					Allowed:   true,
					Remaining: 9,
				},
			},
			expected: http.StatusOK,
		},
		{
			name: "Rate limit exceeded",
			limiter: mockLimiter{
				result: ratelimiter.Result{
					Allowed:    false,
					RetryAfter: time.Second,
				},
			},
			expected: http.StatusTooManyRequests,
		},
		{
			name: "Redis unavailable",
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
				tt.limiter,
				"users",
			)(next)

			req := httptest.NewRequest(
				http.MethodGet,
				"/api/users/123",
				nil,
			)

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
