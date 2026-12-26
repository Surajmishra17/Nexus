package loadbalancer

import (
	"sync"
	"testing"
)

func TestRoundRobin(t *testing.T) {
	backends := []*Backend{
		NewBackend("server1", nil, 1),
		NewBackend("server2", nil, 1),
		NewBackend("server3", nil, 1),
	}

	lb := NewRoundRobin(backends)

	for i := 0; i < 9; i++ {
		expected := backends[i%3]
		actual := lb.NextBackend()

		if actual != expected {
			t.Fatalf("Request %d: incorrect backend", i)
		}
	}
}

func TestUnhealthyBackend(t *testing.T) {
	backends := []*Backend{
		NewBackend("server1", nil, 1),
		NewBackend("server2", nil, 1),
	}

	backends[0].SetAlive(false)

	lb := NewRoundRobin(backends)

	if lb.NextBackend() != backends[1] {
		t.Fatal("Unhealthy backend was not skipped")
	}
}

func TestAllBackendsDown(t *testing.T) {
	backend := NewBackend("server1", nil, 1)
	backend.SetAlive(false)

	lb := NewRoundRobin([]*Backend{backend})

	if lb.NextBackend() != nil {
		t.Fatal("Expected no available backend")
	}
}

func TestConcurrentRequests(t *testing.T) {
	backends := []*Backend{
		NewBackend("server1", nil, 1),
		NewBackend("server2", nil, 1),
	}

	lb := NewRoundRobin(backends)

	var wg sync.WaitGroup

	for i := 0; i < 1000; i++ {
		wg.Add(1)

		go func() {
			defer wg.Done()

			if lb.NextBackend() == nil {
				t.Error("Expected a healthy backend")
			}
		}()
	}

	wg.Wait()
}
