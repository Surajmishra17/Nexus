package middleware

import (
	"context"
	"log"
	"math"
	"net/http"
	"strconv"
	"time"

	"nexus/internal/auth"
	"nexus/internal/ratelimiter"
)

// RateLimit applies client-specific rate limiting.
func RateLimit(
	limiters map[string]ratelimiter.Limiter,
	scope string,
) func(http.Handler) http.Handler {

	return RateLimitWith(scope, func(c auth.Client) (ratelimiter.Limiter, int) {
		return limiters[c.Plan], c.Capacity
	})
}

// RateLimitWith selects the bucket and its advertised capacity together.
func RateLimitWith(scope string, policy func(auth.Client) (ratelimiter.Limiter, int)) Middleware {
	return func(next http.Handler) http.Handler {

		return http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {

				// Retrieve authenticated client.
				client, ok := auth.ClientFromContext(
					r.Context(),
				)

				if !ok {
					unauthorized(w)
					return
				}

				// Select rate limiter based on subscription plan.
				limiter, capacity := policy(client)

				if limiter == nil {

					writeError(
						w,
						http.StatusServiceUnavailable,
						"Rate limit policy unavailable",
					)

					return
				}

				// Generate a client-specific rate limit key.
				key := scope + ":" + client.ID

				// Prevent slow Redis operations from blocking requests.
				ctx, cancel := context.WithTimeout(
					r.Context(),
					500*time.Millisecond,
				)

				result, err := limiter.Allow(ctx, key)

				cancel()

				if err != nil {

					log.Printf("Rate limiter error: %v", err)

					writeError(
						w,
						http.StatusServiceUnavailable,
						"Rate limiter unavailable",
					)

					return
				}

				// Add rate limiting information to response headers.
				w.Header().Set(
					"X-RateLimit-Limit",
					strconv.Itoa(capacity),
				)

				w.Header().Set(
					"X-RateLimit-Remaining",
					strconv.FormatInt(
						int64(result.Remaining),
						10,
					),
				)

				// Reject requests if no tokens are available.
				if !result.Allowed {

					retryAfter := int64(
						math.Ceil(result.RetryAfter.Seconds()),
					)

					if retryAfter < 1 {
						retryAfter = 1
					}

					w.Header().Set(
						"Retry-After",
						strconv.FormatInt(retryAfter, 10),
					)

					writeError(
						w,
						http.StatusTooManyRequests,
						"Rate limit exceeded",
					)

					return
				}

				// Forward the allowed request.
				next.ServeHTTP(w, r)
			},
		)
	}
}
