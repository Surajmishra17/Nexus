package loadbalancer

import (
	"net/http"
	"sync"
)

type RoundRobin struct {
	backends []*Backend
	current  int
	mu       sync.Mutex
}

func NewRoundRobin(backends []*Backend) *RoundRobin {
	return &RoundRobin{
		backends: backends,
		current:  0,
	}
}

func (rr *RoundRobin) NextBackend() *Backend { return rr.Select(nil) }

func (rr *RoundRobin) Select(excluded map[*Backend]bool) *Backend {
	rr.mu.Lock()
	defer rr.mu.Unlock()

	total := len(rr.backends)

	for i := 0; i < total; i++ {
		index := rr.current

		rr.current = (rr.current + 1) % total

		backend := rr.backends[index]

		if !excluded[backend] && backend.IsAlive() && backend.Breaker.Selectable() {
			return backend
		}
	}

	return nil
}

func (rr *RoundRobin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	backend := rr.NextBackend()

	if backend == nil {
		http.Error(
			w,
			"No healthy backend available",
			http.StatusServiceUnavailable,
		)
		return
	}

	backend.Proxy.ServeHTTP(w, r)
}
