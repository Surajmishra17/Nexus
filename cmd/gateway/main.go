package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"nexus/internal/loadbalancer"
	"nexus/internal/proxy"
)

func main() {
	mux := http.NewServeMux()

	targets := []string{
		"http://localhost:8081",
		"http://localhost:8082",
		"http://localhost:8083",
	}

	var backends []*loadbalancer.Backend

	for _, target := range targets {
		reverseProxy, err := proxy.NewReverseProxy(target, "/api")

		if err != nil {
			log.Fatal(err)
		}

		backend := loadbalancer.NewBackend(
			target,
			reverseProxy,
			1,
		)

		backends = append(backends, backend)
	}

	lb := loadbalancer.NewRoundRobin(backends)

	mux.Handle("GET /api/users/{id}", lb)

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

	log.Println("Nexus Gateway running on :8080")
	log.Fatal(server.ListenAndServe())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go loadbalancer.StartHealthChecks(
		ctx,
		backends,
		5*time.Second,
	)
}
