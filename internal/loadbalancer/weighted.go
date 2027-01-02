package loadbalancer

import (
	"net/http"
	"sync"
)

type WeightedRoundRobin struct {
	backends []*Backend
	current  []int
	mu       sync.Mutex
}

func NewWeightedRoundRobin(backends []*Backend) *WeightedRoundRobin {
	return &WeightedRoundRobin{
		backends: backends,
		current:  make([]int, len(backends)),
	}
}

func (wrr *WeightedRoundRobin) NextBackend() *Backend { return wrr.Select(nil) }

func (wrr *WeightedRoundRobin) Select(excluded map[*Backend]bool) *Backend {
	wrr.mu.Lock()
	defer wrr.mu.Unlock()

	totalWeight := 0
	selected := -1

	for i, backend := range wrr.backends {
		if excluded[backend] {
			continue
		}
		if backend.Weight <= 0 || !backend.IsAlive() || !backend.Breaker.Selectable() {
			wrr.current[i] = 0
			continue
		}

		wrr.current[i] += backend.Weight
		totalWeight += backend.Weight

		if selected == -1 ||
			wrr.current[i] > wrr.current[selected] {
			selected = i
		}
	}

	if selected == -1 {
		return nil
	}

	wrr.current[selected] -= totalWeight

	return wrr.backends[selected]
}

func (wrr *WeightedRoundRobin) ServeHTTP(
	w http.ResponseWriter,
	r *http.Request,
) {
	backend := wrr.NextBackend()

	if backend == nil {
		http.Error(w, "No healthy backend available",
			http.StatusServiceUnavailable)
		return
	}

	backend.Proxy.ServeHTTP(w, r)
}
