package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"strconv"
	"time"
)

func main() {
	port := flag.String("port", "8081", "Server port")
	delay := flag.Duration("delay", 0, "Mock business latency")
	status := flag.Int("fail-status", 0, "Mock HTTP error (400-599 or 0)")
	flag.Parse()
	n, err := strconv.Atoi(*port)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != *port || *delay < 0 || (*status != 0 && (*status < 400 || *status > 599)) || flag.NArg() != 0 {
		log.Fatal("invalid port, delay or failure status")
	}

	mux := http.NewServeMux()

	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		if *delay > 0 {
			timer := time.NewTimer(*delay)
			defer timer.Stop()
			select {
			case <-r.Context().Done():
				return
			case <-timer.C:
			}
		}
		if *status != 0 {
			http.Error(w, "simulated failure", *status)
			return
		}
		id := r.PathValue("id")

		w.Header().Set("Content-Type", "application/json")

		json.NewEncoder(w).Encode(map[string]string{
			"service":  "user-service",
			"instance": *port,
			"user_id":  id,
			"message":  "User fetched successfully",
		})
	})

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	log.Printf("User service running on port %s", *port)
	log.Fatal(http.ListenAndServe(":"+*port, mux))
}
