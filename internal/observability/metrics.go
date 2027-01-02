package observability

import (
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	p "github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// group owns collectors for one lifetime. A retired group stays writable by
// outstanding requests but is unreachable from the next scrape.
type group struct {
	labels p.Labels
	list   []p.Collector
}

func (g *group) add(c p.Collector) { g.list = append(g.list, c) }
func help(n string) string         { return strings.ReplaceAll(n, "_", " ") }
func (g *group) counter(n string, l ...string) *p.CounterVec {
	c := p.NewCounterVec(p.CounterOpts{Name: "nexus_" + n + "_total", Help: help(n), ConstLabels: g.labels}, l)
	g.add(c)
	return c
}

func (g *group) duration(n string, l ...string) *p.HistogramVec {
	h := p.NewHistogramVec(p.HistogramOpts{Name: "nexus_" + n + "_duration_seconds", Help: help(n) + " duration in seconds", ConstLabels: g.labels, Buckets: []float64{.0001, .0005, .001, .005, .01, .025, .05, .1, .25, .5, 1, 2, 5, 10}}, l)
	g.add(h)
	return h
}

func (g *group) gauge(n string) p.Gauge {
	c := p.NewGauge(p.GaugeOpts{Name: "nexus_" + n, Help: help(n), ConstLabels: g.labels})
	g.add(c)
	return c
}

func (g *group) read(n string, f func() float64) {
	g.add(p.NewGaugeFunc(p.GaugeOpts{Name: "nexus_" + n, Help: help(n), ConstLabels: g.labels}, f))
}

type operation struct {
	count   *p.CounterVec
	latency *p.HistogramVec
}

func (g *group) ops(n string) operation {
	return operation{g.counter(n+"_operations", "operation", "result"), g.duration(n+"_operation", "operation")}
}

func (o operation) Observe(name string, start time.Time, err error) {
	result := "success"
	if err != nil {
		result = "error"
	}
	o.latency.WithLabelValues(name).Observe(time.Since(start).Seconds())
	o.count.WithLabelValues(name, result).Inc()
}

type Metrics struct {
	Registry                                                      *p.Registry
	Auth, Reload                                                  *p.CounterVec
	AuthTime, LimitTime                                           p.Observer
	Redis, Postgres                                               operation
	LastSuccess, Interval, ActiveRoutes, ActiveBackends, InFlight p.Gauge
	AppliedRevision, RefreshFailed                                p.Gauge
	public                                                        map[string]*Route
	live                                                          atomic.Pointer[[]p.Collector]
}

func New(pool *pgxpool.Pool) *Metrics {
	g := new(group)
	m := &Metrics{
		Registry:        p.NewRegistry(),
		Auth:            g.counter("auth_attempts", "result"),
		AuthTime:        g.duration("auth").WithLabelValues(),
		LimitTime:       g.duration("rate_limit").WithLabelValues(),
		Redis:           g.ops("redis"),
		Postgres:        g.ops("postgres"),
		Reload:          g.counter("config_reload", "result"),
		LastSuccess:     g.gauge("config_last_success_timestamp_seconds"),
		AppliedRevision: g.gauge("config_applied_revision"),
		RefreshFailed:   g.gauge("config_refresh_failed"),
		Interval:        g.gauge("config_refresh_interval_seconds"),
		ActiveRoutes:    g.gauge("config_active_routes"),
		ActiveBackends:  g.gauge("config_active_backends"),
		InFlight:        g.gauge("http_requests_in_flight"),
		public:          map[string]*Route{},
	}
	if pool != nil {
		for name, read := range map[string]func(*pgxpool.Stat) int32{
			"acquired": (*pgxpool.Stat).AcquiredConns,
			"idle":     (*pgxpool.Stat).IdleConns,
			"total":    (*pgxpool.Stat).TotalConns,
			"max":      (*pgxpool.Stat).MaxConns,
		} {
			g.read("postgres_pool_"+name+"_connections", func() float64 { return float64(read(pool.Stat())) })
		}
	}
	for _, name := range []string{"unmatched", "/", "/health", "/version"} {
		r := NewRoute(name)
		m.public[name] = r
		g.list = append(g.list, r.list...)
	}
	m.Registry.MustRegister(g.list...)
	m.Registry.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}), m)
	return m
}

// Dynamic route sets have no fixed descriptors. Register this collector once.
func (m *Metrics) Describe(chan<- *p.Desc) {}
func (m *Metrics) Collect(ch chan<- p.Metric) {
	if set := m.live.Load(); set != nil {
		for _, c := range *set {
			c.Collect(ch)
		}
	}
}

type Route struct {
	group
	Name                         string
	Requests, Decisions, Retries *p.CounterVec
	Denied, Recovered            p.Counter
	Duration                     *p.HistogramVec
	Size                         p.Histogram
}

func NewRoute(name string) *Route {
	r := &Route{Name: name}
	r.labels = p.Labels{"route": name}
	r.Requests = r.counter("http_requests", "method", "status")
	r.Duration = r.duration("http_request", "method")
	r.Size = p.NewHistogram(p.HistogramOpts{Name: "nexus_http_response_size_bytes", Help: "Response body bytes written", ConstLabels: r.labels, Buckets: p.ExponentialBuckets(64, 4, 10)})
	r.add(r.Size)
	r.Decisions = r.counter("rate_limit_decisions", "result")
	r.Denied = r.counter("authorization_denied").WithLabelValues()
	r.Retries = r.counter("retries", "reason")
	r.Recovered = r.counter("retry_successes").WithLabelValues()
	return r
}

type Backend struct {
	group
	ID                            string
	Attempts, Checks, Transitions *p.CounterVec
	Time                          p.Observer
	Timeouts, Rejected            p.Counter
}

func (b *Backend) Describe(ch chan<- *p.Desc) {
	for _, c := range b.list {
		c.Describe(ch)
	}
}

func (b *Backend) Collect(ch chan<- p.Metric) {
	for _, c := range b.list {
		c.Collect(ch)
	}
}

func NewBackend(id string) *Backend {
	b := &Backend{ID: id}
	b.labels = p.Labels{"backend": id}
	b.Attempts = b.counter("backend_attempts", "result")
	b.Checks = b.counter("health_checks", "result")
	b.Transitions = b.counter("circuit_breaker_transitions", "from", "to")
	b.Time = b.duration("backend").WithLabelValues()
	b.Timeouts = b.counter("upstream_timeouts").WithLabelValues()
	b.Rejected = b.counter("bulkhead_rejections").WithLabelValues()
	return b
}

type State struct {
	Healthy, Available      bool
	Circuit, Capacity, Busy int
}
type Target struct {
	Stats  *Backend
	Weight int
	Read   func() State
}

func number(v bool) float64 {
	if v {
		return 1
	}
	return 0
}

func (m *Metrics) Publish(routes map[*Route][]Target) {
	var set []p.Collector
	count := 0
	for route, targets := range routes {
		set = append(set, route.list...)
		g := group{labels: route.labels}
		g.read("route_available_backends", func() float64 {
			var n float64
			for _, t := range targets {
				n += number(t.Read().Available)
			}
			return n
		})
		for _, t := range targets {
			count++
			// Backend capacity and counters follow the route ID even on rename.
			set = append(set, p.WrapCollectorWith(route.labels, t.Stats))
			g.labels = p.Labels{"route": route.Name, "backend": t.Stats.ID}
			g.read("backend_weight", func() float64 { return float64(t.Weight) })
			g.read("backend_healthy", func() float64 { return number(t.Read().Healthy) })
			g.read("backend_available", func() float64 { return number(t.Read().Available) })
			g.read("backend_in_flight", func() float64 { return float64(t.Read().Busy) })
			g.read("bulkhead_capacity", func() float64 { return float64(t.Read().Capacity) })
			g.read("circuit_breaker_state", func() float64 { return float64(t.Read().Circuit) })
		}
		set = append(set, g.list...)
	}
	m.live.Store(&set)
	m.ActiveRoutes.Set(float64(len(routes)))
	m.ActiveBackends.Set(float64(count))
}
