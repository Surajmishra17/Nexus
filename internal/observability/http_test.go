package observability

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func scrape(t *testing.T, m *Metrics) string {
	t.Helper()
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	return w.Body.String()
}

func TestHTTP(t *testing.T) {
	m := New(nil)
	var logs bytes.Buffer
	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	seen := map[string]bool{}
	for _, code := range []int{200, 401, 403, 404, 405, 429, 500, 502, 503, 504} {
		req := httptest.NewRequest("GET", "/secret?key=secret", nil)
		req.Header.Set("X-API-Key", "secret")
		req.Header.Set("X-Request-ID", "secret")
		w := httptest.NewRecorder()
		m.HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if testutil.ToFloat64(m.InFlight) != 1 || From(r.Context()).ID != r.Header.Get("X-Request-ID") {
				t.Fatal("context")
			}
			if code != 200 {
				w.WriteHeader(code)
			}
			io.WriteString(w, "abc")
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Fatal(err)
			}
		})).ServeHTTP(w, req)
		id := w.Header().Get("X-Request-ID")
		if len(id) != 32 || seen[id] || !w.Flushed || testutil.ToFloat64(m.InFlight) != 0 || !strings.Contains(logs.String(), id) {
			t.Fatal("request lifecycle")
		}
		seen[id] = true
		if testutil.ToFloat64(m.public["unmatched"].Requests.WithLabelValues("GET", fmt.Sprint(code))) != 1 {
			t.Fatal(code)
		}
	}
	data := scrape(t, m)
	for _, want := range []string{"go_goroutines ", "nexus_http_response_size_bytes_sum{route=\"unmatched\"} 30", "nexus_http_request_duration_seconds_count{method=\"GET\",route=\"unmatched\"} 10"} {
		if !strings.Contains(data, want) {
			t.Error(want)
		}
	}
	if strings.Contains(data+logs.String(), "secret") || strings.Contains(scrape(t, New(nil)), "nexus_http_requests_total{") {
		t.Fatal("leak or scrape counted")
	}
}

func TestOptionalInterfaces(t *testing.T) {
	m := New(nil)
	s := httptest.NewServer(m.HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := w.(http.Hijacker); !ok {
			t.Error("lost hijacker")
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Error(err)
		}
		io.WriteString(w, "stream")
	})))
	defer s.Close()
	resp, err := s.Client().Get(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || string(body) != "stream" {
		t.Fatal("stream failed")
	}
}

func TestInterim(t *testing.T) {
	m := New(nil)
	s := httptest.NewServer(m.HTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(103)
		clear(w.Header())
		w.WriteHeader(202)
	})))
	defer s.Close()
	req, _ := http.NewRequest("ARBITRARY", s.URL, nil)
	resp, err := s.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 202 || resp.Header.Get("X-Request-ID") == "" || testutil.ToFloat64(m.public["unmatched"].Requests.WithLabelValues("OTHER", "202")) != 1 {
		t.Fatal("final response lost")
	}
}

func TestLifecycle(t *testing.T) {
	m := New(nil)
	r := NewRoute("users")
	b := NewBackend("demo")
	live := map[*Route][]Target{r: {{b, 5, func() State { return State{Healthy: true, Available: true, Capacity: 10} }}}}
	m.Publish(live)
	h := m.HTTP(Bind(r, http.NotFoundHandler()))
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 10 {
			if _, err := m.Registry.Gather(); err != nil {
				t.Error(err)
			}
		}
	})
	wg.Go(func() {
		for range 10 {
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
		}
	})
	for range 10 {
		m.Publish(nil)
		m.Publish(live)
	}
	wg.Wait()
	data := scrape(t, m)
	for _, want := range []string{`nexus_backend_healthy{backend="demo",route="users"} 1`, `nexus_backend_weight{backend="demo",route="users"} 5`, `nexus_http_requests_total{method="GET",route="users",status="404"} 10`} {
		if !strings.Contains(data, want) {
			t.Error(want)
		}
	}
	m.Publish(nil)
	b.Attempts.WithLabelValues("response").Inc()
	if strings.Contains(scrape(t, m), "users") {
		t.Fatal("retired series returned")
	}
}
