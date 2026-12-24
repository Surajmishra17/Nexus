package main

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"nexus/internal/proxy"
)

func main() {
	mux := http.NewServeMux()

	userProxy, err := proxy.NewReverseProxy(
		"http://localhost:8081",
		"/api",
	)
	if err != nil {
		log.Fatal(err)
	}

	orderProxy, err := proxy.NewReverseProxy(
		"http://localhost:8082",
		"/api",
	)
	if err != nil {
		log.Fatal(err)
	}

	mux.Handle("GET /api/users/{id}", userProxy)
	mux.Handle("GET /api/orders/{id}", orderProxy)

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"status":  "healthy",
			"service": "nexus-gateway",
		})
	})

	server := &http.Server{
		Addr:              ":8080",
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Println("Nexus API Gateway running on :8080")
	log.Fatal(server.ListenAndServe())
}
