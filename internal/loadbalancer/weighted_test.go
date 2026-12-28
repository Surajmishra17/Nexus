package loadbalancer

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWeightedRoundRobin(t *testing.T) {
	a, b, c := NewBackend("a", nil, 5), NewBackend("b", nil, 2), NewBackend("c", nil, 1)
	lb := NewWeightedRoundRobin([]*Backend{a, b, c, NewBackend("disabled", nil, 0), NewBackend("negative", nil, -1)})
	check := func(want [3]int) {
		t.Helper()
		var got [3]int
		for range want[0] + want[1] + want[2] {
			switch lb.NextBackend() {
			case a:
				got[0]++
			case b:
				got[1]++
			case c:
				got[2]++
			default:
				t.Fatal("selected nil or disabled backend")
			}
		}
		if got != want {
			t.Fatalf("distribution %v, want %v", got, want)
		}
	}
	check([3]int{5, 2, 1})
	b.SetAlive(false)
	check([3]int{5, 0, 1})
	b.SetAlive(true)
	check([3]int{5, 2, 1})

	for _, backend := range []*Backend{a, b, c} {
		backend.SetAlive(false)
	}
	w := httptest.NewRecorder()
	lb.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503", w.Code)
	}
}
