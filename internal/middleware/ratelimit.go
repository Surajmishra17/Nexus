package middleware

import (
	"context"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"nexus/internal/auth"
	obs "nexus/internal/observability"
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
				start := time.Now()
				record := func(result string) {
					if x := obs.From(r.Context()); x != nil {
						x.Metrics.LimitTime.Observe(time.Since(start).Seconds())
						x.Route.Decisions.WithLabelValues(result).Inc()
					}
				}
				limiter, capacity := policy(client)

				if limiter == nil {
					record("error")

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

					record("error")
					slog.Error("rate limiter unavailable", "event", "limit_error")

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
					record("rejected")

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

				record("allowed")
				// Forward the allowed request.
				next.ServeHTTP(w, r)
			},
		)
	}
}
