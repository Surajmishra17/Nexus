package auth

import (
	"context"
	"errors"
	"sync"
)

var ErrInvalidAPIKey = errors.New("invalid API key")

// KeyStore defines the contract for authentication storage.
type KeyStore interface {
	FindClient(
		ctx context.Context,
		keyHash string,
	) (Client, error)
}

// MemoryStore is a concurrency-safe in-memory key store.
type MemoryStore struct {
	clients map[string]Client
	mu      sync.RWMutex
}

// NewMemoryStore creates an empty key store.
func NewMemoryStore() *MemoryStore {

	return &MemoryStore{
		clients: make(map[string]Client),
	}
}

// AddClient associates an API key hash with a client.
func (s *MemoryStore) AddClient(
	keyHash string,
	client Client,
) {

	s.mu.Lock()
	defer s.mu.Unlock()

	client.Permissions = append(
		[]string(nil),
		client.Permissions...,
	)

	s.clients[keyHash] = client
}

// FindClient retrieves a client using an API key hash.
func (s *MemoryStore) FindClient(
	ctx context.Context,
	keyHash string,
) (Client, error) {

	if err := ctx.Err(); err != nil {
		return Client{}, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	client, exists := s.clients[keyHash]

	if !exists {
		return Client{}, ErrInvalidAPIKey
	}

	client.Permissions = append(
		[]string(nil),
		client.Permissions...,
	)

	return client, nil
}
