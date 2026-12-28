package main

import (
	"fmt"
	"log"

	"nexus/internal/auth"
)

func main() {

	key, err := auth.GenerateAPIKey()

	if err != nil {
		log.Fatal("API key generation failed: ", err)
	}

	hash := auth.HashAPIKey(key)

	fmt.Println("========================================")
	fmt.Println("       Nexus API Key Generator")
	fmt.Println("========================================")
	fmt.Println()
	fmt.Println("API Key:", key)
	fmt.Println()
	fmt.Println("API Key Hash:", hash)
	fmt.Println()
	fmt.Println("Keep your API key private.")
	fmt.Println("Store only the hash on the gateway.")
}
