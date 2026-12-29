package loadbalancer

import (
	"net/http"
	"sync"

	"nexus/internal/resilience"
)

type Backend struct {
	URL    string
	Proxy  http.Handler
	Weight int

	*Runtime
}

type Runtime struct {
	Breaker *resilience.CircuitBreaker
	alive   bool
	mu      sync.RWMutex
}

func NewBackend(url string, handler http.Handler, weight int) *Backend {
	return &Backend{
		URL:     url,
		Proxy:   handler,
		Weight:  weight,
		Runtime: &Runtime{alive: true, Breaker: resilience.New(resilience.Default(), "standalone", "direct")},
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

func (b *Backend) Eligible() bool { return b.IsAlive() && b.Breaker.Available() }

type Selector interface {
	Select(excluded map[*Backend]bool) *Backend
}

// Acquire rechecks health while reserving capacity on the selected backend.
func (b *Backend) Acquire() *resilience.Permit {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if !b.alive {
		return nil
	}
	return b.Breaker.Acquire()
}
