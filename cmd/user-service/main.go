package main

import (
	"encoding/json"
	"log"
	"net/http"
)

func main() {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")

		w.Header().Set("Content-Type", "application/json")

		json.NewEncoder(w).Encode(map[string]string{
			"service": "user-service",
			"user_id": id,
			"message": "User fetched successfully",
		})
	})

	log.Println("User service running on :8081")
	log.Fatal(http.ListenAndServe(":8081", mux))
}
