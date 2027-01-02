package middleware

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"nexus/internal/auth"
	obs "nexus/internal/observability"
)

func writeError(
	w http.ResponseWriter,
	status int,
	message string,
) {

	w.Header().Set(
		"Content-Type",
		"application/json",
	)

	w.WriteHeader(status)

	json.NewEncoder(w).Encode(map[string]string{
		"error": message,
	})
}

func unauthorized(w http.ResponseWriter) {

	w.Header().Set(
		"WWW-Authenticate",
		`ApiKey realm="Nexus"`,
	)

	writeError(
		w,
		http.StatusUnauthorized,
		"Invalid or missing API key",
	)
}

func Authenticate(
	store auth.KeyStore,
) func(http.Handler) http.Handler {

	return func(next http.Handler) http.Handler {

		return http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {

				start := time.Now()
				record := func(result string) {
					if x := obs.From(r.Context()); x != nil {
						x.Metrics.AuthTime.Observe(time.Since(start).Seconds())
						x.Metrics.Auth.WithLabelValues(result).Inc()
					}
				}
				keys := r.Header.Values("X-API-Key")

				if len(keys) != 1 || len(keys[0]) != 67 {
					if len(keys) == 0 {
						record("missing")
					} else {
						record("invalid")
					}
					unauthorized(w)
					return
				}

				keyHash := auth.HashAPIKey(keys[0])

				client, err := store.FindClient(
					r.Context(),
					keyHash,
				)

				if errors.Is(err, auth.ErrInvalidAPIKey) {
					record("invalid")
					unauthorized(w)
					return
				}

				if err != nil {

					record("store_error")
					slog.Error("authentication store unavailable", "event", "auth_error")

					writeError(
						w,
						http.StatusServiceUnavailable,
						"Authentication unavailable",
					)

					return
				}

				if !client.Active {
					record("inactive")
					unauthorized(w)
					return
				}

				record("success")
				ctx := auth.WithClient(
					r.Context(),
					client,
				)

				// Remove the secret before proxying.
				r.Header.Del("X-API-Key")

				next.ServeHTTP(
					w,
					r.WithContext(ctx),
				)
			},
		)
	}
}

func Authorize(
	permission string,
) func(http.Handler) http.Handler {

	return func(next http.Handler) http.Handler {

		return http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {

				client, ok := auth.ClientFromContext(
					r.Context(),
				)

				if !ok {
					unauthorized(w)
					return
				}

				if !client.HasPermission(permission) {
					if x := obs.From(r.Context()); x != nil {
						x.Route.Denied.Inc()
					}

					writeError(
						w,
						http.StatusForbidden,
						"Insufficient permissions",
					)

					return
				}

				next.ServeHTTP(w, r)
			},
		)
	}
}
