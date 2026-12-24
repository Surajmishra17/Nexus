package main

import (
	"encoding/json"
	"log"
	"net/http"
)

func main() {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")

		w.Header().Set("Content-Type", "application/json")

		json.NewEncoder(w).Encode(map[string]string{
			"service":  "order-service",
			"order_id": id,
			"status":   "confirmed",
		})
	})

	log.Println("Order service running on :8082")
	log.Fatal(http.ListenAndServe(":8082", mux))
}
