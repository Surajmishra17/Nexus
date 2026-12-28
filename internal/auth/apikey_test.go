package auth

import (
	"encoding/hex"
	"strings"
	"testing"
)

func TestGenerateAPIKey(t *testing.T) {

	key1, err := GenerateAPIKey()

	if err != nil {
		t.Fatal(err)
	}

	key2, err := GenerateAPIKey()

	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(key1, "nx_") {
		t.Fatal("Invalid API key prefix")
	}

	if len(key1) != 67 {
		t.Fatal("Invalid API key length")
	}

	if _, err := hex.DecodeString(key1[3:]); err != nil {
		t.Fatal("Invalid hexadecimal API key")
	}

	if key1 == key2 {
		t.Fatal("Generated duplicate API keys")
	}
}

func TestHashAPIKey(t *testing.T) {

	key := "sample-api-key"

	hash1 := HashAPIKey(key)

	hash2 := HashAPIKey(key)

	if hash1 != hash2 {
		t.Fatal("Hash must be deterministic")
	}

	if len(hash1) != 64 {
		t.Fatal("Invalid SHA-256 hash length")
	}

	if hash1 == HashAPIKey("different-api-key") {
		t.Fatal("Unexpected matching hashes")
	}
}

func TestHasPermission(t *testing.T) {

	client := Client{
		ID: "client-001",
		Permissions: []string{
			"users:read",
		},
	}

	if !client.HasPermission("users:read") {
		t.Fatal("Expected users:read permission")
	}

	if client.HasPermission("orders:read") {
		t.Fatal("Unexpected orders:read permission")
	}
}
