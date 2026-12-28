package router

import (
	"encoding/json"
	"net/http"
	"time"
)

func PublicMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc(
		"GET /{$}",

		func(w http.ResponseWriter, r *http.Request) {

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			_ = json.NewEncoder(w).Encode(map[string]string{
				"message": "Welcome to Nexus API Gateway",
			})
		},
	)

	mux.HandleFunc(
		"GET /health",

		func(w http.ResponseWriter, r *http.Request) {

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			_ = json.NewEncoder(w).Encode(map[string]string{
				"status":    "healthy",
				"service":   "nexus-gateway",
				"timestamp": time.Now().UTC().Format(time.RFC3339),
			})
		},
	)

	mux.HandleFunc(
		"GET /version",

		func(w http.ResponseWriter, r *http.Request) {

			w.Header().Set(
				"Content-Type",
				"application/json",
			)

			_ = json.NewEncoder(w).Encode(map[string]string{
				"service": "nexus-gateway",
				"version": "1.0.0",
			})
		},
	)

	return mux
}
