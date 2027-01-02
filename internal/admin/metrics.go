package admin

import (
	"context"
	"encoding/json"
	"golang.org/x/sync/errgroup"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"time"
)

var label = regexp.MustCompile("^[A-Za-z0-9_-]{1,120}$")

func (s *server) metrics(ctx context.Context, p url.Values) (any, error) {
	span := p.Get("range")
	if span == "" {
		span = "1h"
	}
	seconds := map[string]int{"15m": 900, "1h": 3600, "6h": 21600, "24h": 86400, "7d": 604800}[span]
	route, backend := p.Get("route"), p.Get("backend")
	if seconds == 0 || route != "" && !label.MatchString(route) || backend != "" && !label.MatchString(backend) {
		return nil, invalid
	}
	r := ""
	if route != "" {
		r = `route="` + route + `"`
	}
	b := r
	if backend != "" {
		if b != "" {
			b += ","
		}
		b += `backend="` + backend + `"`
	}
	sel := func(m string) string {
		if m == "" {
			return ""
		}
		return "{" + m + "}"
	}
	inc := func(m string) string { return "sum(increase(nexus_" + m + "_total" + sel(r) + "[" + span + "]))" }
	count := inc("http_requests")
	f := r
	if f != "" {
		f += ","
	}
	step := max(seconds/120, 15)
	window := "[" + strconv.Itoa(max(60, step+15)) + "s]"
	quant := func(q, m, match, group string) string {
		return "1000*histogram_quantile(" + q + ",sum by(le" + group + ")(rate(nexus_" + m + "_duration_seconds_bucket" + sel(match) + window + ")))"
	}
	queries := map[string]string{
		"Gateway up": `up{job="nexus-gateway"}`,
		"Requests":   count, "5xx %": `100*(sum(increase(nexus_http_requests_total{` + f + `status=~"5.."}[` + span + `])) or vector(0))/` + count,
		"Limited":  `sum(increase(nexus_rate_limit_decisions_total{` + f + `result="rejected"}[` + span + `]))`,
		"Status":   "sum by(status)(increase(nexus_http_requests_total" + sel(r) + "[" + span + "]))",
		"By route": "sum by(route)(increase(nexus_http_requests_total" + sel(r) + "[" + span + "]))",
		"RPS":      "sum(rate(nexus_http_requests_total" + sel(r) + window + "))",
		"Healthy":  "nexus_backend_healthy" + sel(b), "Circuit": "nexus_circuit_breaker_state" + sel(b),
		"In flight": "nexus_backend_in_flight" + sel(b), "Bulkhead %": "100*nexus_backend_in_flight" + sel(b) + "/nexus_bulkhead_capacity" + sel(b),
		"Attempts":        "sum by(route,backend)(increase(nexus_backend_attempts_total" + sel(b) + "[" + span + "]))",
		"Upstream p95 ms": quant("0.95", "backend", b, ",route,backend"),
		"Timeouts":        "sum(increase(nexus_upstream_timeouts_total" + sel(b) + "[" + span + "]))",
		"Retries":         inc("retries"), "Recovered": inc("retry_successes"), "Denied": inc("authorization_denied"),
		"Authentication failures": `sum(increase(nexus_auth_attempts_total{result=~"missing|invalid|inactive"}[` + span + `]))`,
		"Redis p95 ms":            quant("0.95", "redis_operation", "", ""),
		"Pool %":                  "100*nexus_postgres_pool_acquired_connections/nexus_postgres_pool_max_connections",
		"Goroutines":              `go_goroutines{job="nexus-gateway"}`, "Heap MiB": `go_memstats_heap_alloc_bytes{job="nexus-gateway"}/1048576`,
		"Last refresh": "nexus_config_last_success_timestamp_seconds", "Refresh failed": "nexus_config_refresh_failed", "Applied revision": "nexus_config_applied_revision",
	}
	ranges := map[string]bool{"RPS": true}
	for _, n := range []string{"50", "95", "99"} {
		k := "P" + n + " ms"
		queries[k] = quant("0."+n, "http_request", r, "")
		ranges[k] = true
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var group errgroup.Group
	group.SetLimit(6)
	var mu sync.Mutex
	data := object{}
	now := time.Now().Unix()
	for k, expr := range queries {
		group.Go(func() error {
			u := url.Values{"query": {expr}, "limit": {"200"}}
			u.Set("time", strconv.FormatInt(now, 10))
			path := "/api/v1/query"
			if ranges[k] {
				path += "_range"
				u.Set("start", strconv.FormatInt(now-int64(seconds), 10))
				u.Set("end", strconv.FormatInt(now, 10))
				u.Set("step", strconv.Itoa(step))
			}
			req, e := http.NewRequestWithContext(ctx, "GET", s.prom+path+"?"+u.Encode(), nil)
			if e != nil {
				return nil
			}
			resp, e := http.DefaultClient.Do(req)
			if e != nil {
				return nil
			}
			defer resp.Body.Close()
			var res struct {
				Status string
				Data   struct{ Result []object }
			}
			if resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 512<<10)).Decode(&res) == nil && res.Status == "success" {
				mu.Lock()
				data[k] = res.Data.Result
				mu.Unlock()
			}
			return nil
		})
	}
	group.Wait()
	if len(data) == 0 {
		return nil, problem{503, "monitoring", "Prometheus unavailable"}
	}
	return data, nil
}
