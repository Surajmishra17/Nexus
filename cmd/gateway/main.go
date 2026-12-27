package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"time"

	"nexus/internal/loadbalancer"
	"nexus/internal/middleware"
	"nexus/internal/proxy"
	"nexus/internal/ratelimiter"
	"nexus/internal/store"
)

func main() {

	// 1. Gateway configuration
	port := flag.String("port", "8080", "Gateway port")
	redisAddr := flag.String("redis", "localhost:6379", "Redis address")

	flag.Parse()

	mux := http.NewServeMux()

	// 2. Initialize Redis connection
	redisClient, err := store.NewRedisClient(*redisAddr)

	if err != nil {
		log.Fatal("Redis connection failed: ", err)
	}

	defer redisClient.Close()

	log.Println("Connected to Redis successfully")

	// 3. Initialize distributed rate limiter
	limiter, err := ratelimiter.NewTokenBucket(
		redisClient,
		10, // Bucket capacity
		2,  // Refill rate per second
	)

	if err != nil {
		log.Fatal("Rate limiter initialization failed: ", err)
	}

	// 4. Configure backend instances
	targets := []string{
		"http://localhost:8081",
		"http://localhost:8082",
		"http://localhost:8083",
	}

	weights := []int{5, 2, 1}

	var backends []*loadbalancer.Backend

	// 5. Create reverse proxy for each backend
	for i, target := range targets {

		reverseProxy, err := proxy.NewReverseProxy(
			target,
			"/api",
		)

		if err != nil {
			log.Fatal("Proxy initialization failed: ", err)
		}

		backend := loadbalancer.NewBackend(
			target,
			reverseProxy,
			weights[i],
		)

		backends = append(backends, backend)

		log.Printf(
			"Registered backend: %s, weight: %d",
			target,
			weights[i],
		)
	}

	// 6. Initialize Weighted Round Robin load balancer
	lb := loadbalancer.NewWeightedRoundRobin(backends)

	// 7. Start background health checks
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go loadbalancer.StartHealthChecks(
		ctx,
		backends,
		5*time.Second,
	)

	// 8. Register User Service route with rate limiting
	mux.Handle(
		"GET /api/users/{id}",
		middleware.RateLimit(limiter, "users")(lb),
	)

	// 9. Initialize Order Service reverse proxy
	orderProxy, err := proxy.NewReverseProxy(
		"http://localhost:8084",
		"/api",
	)

	if err != nil {
		log.Fatal("Order proxy initialization failed: ", err)
	}

	// 10. Register Order Service route with rate limiting
	mux.Handle(
		"GET /api/orders/{id}",
		middleware.RateLimit(limiter, "orders")(orderProxy),
	)

	// 11. Root endpoint
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {

		w.Header().Set("Content-Type", "application/json")

		json.NewEncoder(w).Encode(map[string]string{
			"message": "Welcome to Nexus API Gateway",
		})
	})

	// 12. Health check endpoint
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {

		w.Header().Set("Content-Type", "application/json")

		json.NewEncoder(w).Encode(map[string]string{
			"status":    "healthy",
			"service":   "nexus-gateway",
			"timestamp": time.Now().UTC().Format(time.RFC3339),
		})
	})

	// 13. Version endpoint
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, r *http.Request) {

		w.Header().Set("Content-Type", "application/json")

		json.NewEncoder(w).Encode(map[string]string{
			"service": "nexus-gateway",
			"version": "1.0.0",
		})
	})

	// 14. Configure HTTP server
	server := &http.Server{
		Addr:              ":" + *port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// 15. Start Nexus Gateway
	log.Printf("Nexus API Gateway running on port %s", *port)

	if err := server.ListenAndServe(); err != nil &&
		err != http.ErrServerClosed {

		log.Printf("Server error: %v", err)
	}
}
