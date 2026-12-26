package loadbalancer

import (
	"net/http"
	"sync"
)

type Backend struct {
	URL    string
	Proxy  http.Handler
	Weight int

	alive bool
	mu    sync.RWMutex
}

func NewBackend(url string, handler http.Handler, weight int) *Backend {
	return &Backend{
		URL:    url,
		Proxy:  handler,
		Weight: weight,
		alive:  true,
	}
}

func (b *Backend) SetAlive(alive bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.alive = alive
}

func (b *Backend) IsAlive() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()

	return b.alive
}
