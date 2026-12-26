package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
)

func main() {
	port := flag.String("port", "8081", "Server port")
	flag.Parse()

	mux := http.NewServeMux()

	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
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
