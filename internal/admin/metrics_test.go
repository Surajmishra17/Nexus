package admin

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestTemplates(t *testing.T) {
	var ranges atomic.Int32
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("limit") != "200" || strings.Contains(q.Get("query"), "unsafe") {
			t.Error("unexpected query")
		}
		if r.URL.Path == "/api/v1/query_range" {
			ranges.Add(1)
			if q.Get("step") != "5040" {
				t.Error("unbounded samples")
			}
		}
		fmt.Fprint(w, `{"status":"success","data":{"result":[]}}`)
	}))
	defer prom.Close()
	s := server{prom: prom.URL}
	for _, p := range []url.Values{{"range": {"30d"}}, {"route": {"\""}}, {"backend": {"a{}"}}} {
		if _, e := s.metrics(t.Context(), p); e == nil {
			t.Fatal("invalid selection accepted")
		}
	}
	v, e := s.metrics(t.Context(), url.Values{"range": {"7d"}, "query": {"unsafe"}})
	if e != nil || ranges.Load() != 4 {
		t.Fatal(e, ranges.Load())
	}
	if live := os.Getenv("CONSOLE_TEST_PROMETHEUS"); live != "" {
		s.prom = live
		for _, p := range []url.Values{{"range": {"15m"}}, {"range": {"1h"}, "route": {"users"}, "backend": {"http-local-8081"}}} {
			result, e := s.metrics(t.Context(), p)
			if e != nil {
				t.Fatal(e)
			}
			for key := range v.(object) {
				if _, ok := result.(object)[key]; !ok {
					t.Errorf("missing Prometheus result %s", key)
				}
			}
		}
	}
}
func TestLimit(t *testing.T) {
	s := server{}
	for range 20 {
		if !s.allow() {
			t.Fatal("limited early")
		}
	}
	if s.allow() {
		t.Fatal("limit exceeded")
	}
}
