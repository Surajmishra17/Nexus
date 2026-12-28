package middleware

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"nexus/internal/auth"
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

				keys := r.Header.Values("X-API-Key")

				if len(keys) != 1 || len(keys[0]) != 67 {
					unauthorized(w)
					return
				}

				keyHash := auth.HashAPIKey(keys[0])

				client, err := store.FindClient(
					r.Context(),
					keyHash,
				)

				if errors.Is(err, auth.ErrInvalidAPIKey) {
					unauthorized(w)
					return
				}

				if err != nil {

					log.Printf("Authentication store error: %v", err)

					writeError(
						w,
						http.StatusServiceUnavailable,
						"Authentication unavailable",
					)

					return
				}

				if !client.Active {
					unauthorized(w)
					return
				}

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
