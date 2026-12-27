package middleware

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"strconv"
	"time"

	"nexus/internal/ratelimiter"
)

func RateLimit(
	limiter ratelimiter.Limiter,
	scope string,
) func(http.Handler) http.Handler {

	return func(next http.Handler) http.Handler {

		return http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {

				ip, _, err := net.SplitHostPort(
					r.RemoteAddr,
				)

				if err != nil {
					ip = r.RemoteAddr
				}

				key := scope + ":" + ip

				ctx, cancel := context.WithTimeout(
					r.Context(),
					500*time.Millisecond,
				)

				result, err := limiter.Allow(ctx, key)
				cancel()

				if err != nil {
					log.Printf("Rate limiter error: %v", err)

					http.Error(
						w,
						"Rate limiter unavailable",
						http.StatusServiceUnavailable,
					)
					return
				}

				w.Header().Set(
					"X-RateLimit-Remaining",
					strconv.FormatInt(result.Remaining, 10),
				)

				if !result.Allowed {

					w.Header().Set(
						"Retry-After",
						strconv.FormatInt(
							int64(result.RetryAfter/time.Second),
							10,
						),
					)

					w.Header().Set(
						"Content-Type",
						"application/json",
					)

					w.WriteHeader(
						http.StatusTooManyRequests,
					)

					json.NewEncoder(w).Encode(
						map[string]string{
							"error": "Rate limit exceeded",
						},
					)

					return
				}

				next.ServeHTTP(w, r)
			},
		)
	}
}
