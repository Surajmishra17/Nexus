package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	"nexus/internal/auth"
	"nexus/internal/loadbalancer"
	"nexus/internal/middleware"
	"nexus/internal/proxy"
	"nexus/internal/ratelimiter"
	"nexus/internal/store"
)

func main() {

	// ==========================================
	// 1. Gateway configuration
	// ==========================================

	port := flag.String(
		"port",
		"8080",
		"Gateway port",
	)

	redisAddr := flag.String(
		"redis",
		"localhost:6379",
		"Redis address",
	)

	flag.Parse()

	// ==========================================
	// 2. Initialize API key store
	// ==========================================

	keyStore := auth.NewMemoryStore()

	freeHash := os.Getenv("NEXUS_FREE_KEY_HASH")

	premiumHash := os.Getenv("NEXUS_PREMIUM_KEY_HASH")

	// Validate configured API key hashes.
	freeBytes, freeErr := hex.DecodeString(freeHash)

	premiumBytes, premiumErr := hex.DecodeString(premiumHash)

	if freeErr != nil ||
		premiumErr != nil ||
		len(freeBytes) != 32 ||
		len(premiumBytes) != 32 {

		log.Fatal(
			"Valid NEXUS_FREE_KEY_HASH and " +
				"NEXUS_PREMIUM_KEY_HASH must be configured",
		)
	}

	freeHash = hex.EncodeToString(freeBytes)

	premiumHash = hex.EncodeToString(premiumBytes)

	if freeHash == premiumHash {
		log.Fatal("Free and premium API keys must be different")
	}

	// ==========================================
	// 3. Configure free and premium clients
	// ==========================================

	freeClient := auth.Client{
		ID:         "client-001",
		Name:       "Free Client",
		Plan:       "free",
		Active:     true,
		Capacity:   10,
		RefillRate: 2,
		Permissions: []string{
			"users:read",
		},
	}

	premiumClient := auth.Client{
		ID:         "client-002",
		Name:       "Premium Client",
		Plan:       "premium",
		Active:     true,
		Capacity:   100,
		RefillRate: 20,
		Permissions: []string{
			"users:read",
			"orders:read",
		},
	}

	keyStore.AddClient(freeHash, freeClient)

	keyStore.AddClient(premiumHash, premiumClient)

	log.Println("API key store initialized")

	// ==========================================
	// 4. Initialize Redis connection
	// ==========================================

	redisClient, err := store.NewRedisClient(*redisAddr)

	if err != nil {
		log.Fatal("Redis connection failed: ", err)
	}

	defer redisClient.Close()

	log.Println("Connected to Redis successfully")

	// ==========================================
	// 5. Initialize rate limiting policies
	// ==========================================

	limiters := make(map[string]ratelimiter.Limiter)

	for _, client := range []auth.Client{
		freeClient,
		premiumClient,
	} {

		limiter, err := ratelimiter.NewTokenBucket(
			redisClient,
			client.Capacity,
			client.RefillRate,
		)

		if err != nil {
			log.Fatal("Rate limiter initialization failed: ", err)
		}

		limiters[client.Plan] = limiter

		log.Printf(
			"Rate limit policy: %s, capacity: %d, refill: %.2f/sec",
			client.Plan,
			client.Capacity,
			client.RefillRate,
		)
	}

	// ==========================================
	// 6. Configure User Service backends
	// ==========================================

	targets := []string{
		"http://localhost:8081",
		"http://localhost:8082",
		"http://localhost:8083",
	}

	weights := []int{5, 2, 1}

	var backends []*loadbalancer.Backend

	// ==========================================
	// 7. Create reverse proxies
	// ==========================================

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

	// ==========================================
	// 8. Initialize Weighted Round Robin
	// ==========================================

	lb := loadbalancer.NewWeightedRoundRobin(backends)

	// ==========================================
	// 9. Start background health checks
	// ==========================================

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	defer cancel()

	go loadbalancer.StartHealthChecks(
		ctx,
		backends,
		5*time.Second,
	)

	// ==========================================
	// 10. Initialize Order Service reverse proxy
	// ==========================================

	orderProxy, err := proxy.NewReverseProxy(
		"http://localhost:8084",
		"/api",
	)

	if err != nil {
		log.Fatal("Order proxy initialization failed: ", err)
	}

	mux := newRouter(keyStore, limiters, lb, orderProxy)

	// ==========================================
	// 11. Configure HTTP server
	// ==========================================

	server := &http.Server{
		Addr:              ":" + *port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// ==========================================
	// 12. Start Nexus Gateway
	// ==========================================

	log.Println("========================================")
	log.Printf("Nexus API Gateway running on port %s", *port)
	log.Println("Authentication enabled")
	log.Println("Authorization enabled")
	log.Println("Distributed rate limiting enabled")
	log.Println("========================================")

	if err := server.ListenAndServe(); err != nil &&
		err != http.ErrServerClosed {

		log.Printf("Server error: %v", err)
	}
}

func newRouter(keyStore auth.KeyStore, limiters map[string]ratelimiter.Limiter, users, orderProxy http.Handler) *http.ServeMux {
	mux := http.NewServeMux()

	mux.Handle(
		"GET /api/users/{id}",

		middleware.Chain(
			users,
			middleware.Authenticate(keyStore),
			middleware.Authorize("users:read"),
			middleware.RateLimit(limiters, "users"),
		),
	)

	mux.Handle(
		"GET /api/orders/{id}",

		middleware.Chain(
			orderProxy,
			middleware.Authenticate(keyStore),
			middleware.Authorize("orders:read"),
			middleware.RateLimit(limiters, "orders"),
		),
	)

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
