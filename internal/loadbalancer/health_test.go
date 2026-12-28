package loadbalancer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestHealthChecksFailureAndRecovery(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusServiceUnavailable)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/health" {
			t.Errorf("unexpected probe %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(int(status.Load()))
	}))
	defer server.Close()
	backend := NewBackend(server.URL, nil, 1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		StartHealthChecks(ctx, []*Backend{backend}, 10*time.Millisecond)
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("health checks did not stop on cancellation")
		}
	}()
	waitFor := func(alive bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for backend.IsAlive() != alive {
			if time.Now().After(deadline) {
				t.Fatalf("expected alive=%t", alive)
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitFor(false)
	status.Store(http.StatusOK)
	waitFor(true)
	server.Close()
	waitFor(false)
}
