package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

// GenerateAPIKey generates a cryptographically secure API key.
func GenerateAPIKey() (string, error) {

	randomBytes := make([]byte, 32)

	_, err := rand.Read(randomBytes)

	if err != nil {
		return "", err
	}

	return "nx_" + hex.EncodeToString(randomBytes), nil
}

// HashAPIKey returns the SHA-256 hash of an API key.
func HashAPIKey(key string) string {

	hash := sha256.Sum256([]byte(key))

	return hex.EncodeToString(hash[:])
}
