package router

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"sync"
	"time"
	"weak"

	"github.com/redis/go-redis/v9"

	"nexus/internal/auth"
	"nexus/internal/config"
	"nexus/internal/loadbalancer"
	"nexus/internal/middleware"
	obs "nexus/internal/observability"
	"nexus/internal/proxy"
	"nexus/internal/ratelimiter"
	"nexus/internal/resilience"
)

type pool struct {
	stats    *obs.Route
	route    config.Route
	handler  http.Handler
	backends []*loadbalancer.Backend
	selector loadbalancer.Selector
	stop     context.CancelFunc
	done     chan struct{}
}

type identity struct {
	routeID int64
	origin  string
}

type Builder struct {
	// Old snapshots or open response bodies can outlive removal and reactivation.
	Metrics *obs.Metrics
	gates   map[identity]weak.Pointer[resilience.CircuitBreaker]
	ctx     context.Context
	store   auth.KeyStore
	redis   *redis.Client
	pools   map[string]*pool
	workers sync.WaitGroup
}

func New(ctx context.Context, store auth.KeyStore, redis *redis.Client) *Builder {
	return &Builder{gates: make(map[identity]weak.Pointer[resilience.CircuitBreaker]), ctx: ctx, store: store, redis: redis}
}

// Close runs after the refresh loop exits.
func (b *Builder) Close() {
	for _, p := range b.pools {
		p.stop()
	}
	b.workers.Wait()
}

func Register(mux *http.ServeMux, r config.Route, h http.Handler, store auth.KeyStore, policy func(auth.Client) (ratelimiter.Limiter, int)) {
	register(mux, r, h, store, policy, nil)
}

func register(mux *http.ServeMux, r config.Route, h http.Handler, store auth.KeyStore, policy func(auth.Client) (ratelimiter.Limiter, int), stats *obs.Route) {
	mux.Handle(r.Method+" "+r.Path, obs.Bind(stats, middleware.Chain(h, middleware.Authenticate(store), middleware.Authorize(r.Permission), middleware.RateLimitWith(r.Name, policy))))
}

// Build receives validated snapshots serially from Manager.
func (b *Builder) Build(s config.Snapshot) (http.Handler, error) {
	type policy struct {
		limiter  ratelimiter.Limiter
		capacity int
	}
	limits := make(map[int64]policy)
	for _, p := range s.Plans {
		bucket, err := ratelimiter.NewTokenBucket(b.redis, p.Capacity, p.Refill)
		if err != nil {
			return nil, err
		}
		limits[p.ID] = policy{bucket, p.Capacity}
	}
	selectPolicy := func(c auth.Client) (ratelimiter.Limiter, int) {
		p := limits[c.PlanID]
		return p.limiter, p.capacity
	}
	mux := PublicMux()
	for id, gate := range b.gates {
		if gate.Value() == nil {
			delete(b.gates, id)
		}
	}
	next := map[string]*pool{}
	for _, r := range s.Routes {
		if r.Policy == (resilience.Policy{}) {
			r.Policy = resilience.Default()
		}
		p := b.pools[r.Name]
		if p == nil || !reflect.DeepEqual(p.route, r) {
			p = b.makePool(r, p)
		}
		next[r.Name] = p
		register(mux, r, p.handler, b.store, selectPolicy, p.stats)
	}

	// Stop obsolete checks before starting a replacement on shared state.
	for name, old := range b.pools {
		if next[name] != old {
			old.stop()
			<-old.done
		}
	}
	for name, p := range next {
		if b.pools[name] == p {
			continue
		}
		for _, backend := range p.backends {
			backend.Breaker.Configure(p.route.Policy)
		}
		slog.Info("route policy loaded", "event", "policy_reload", "route", name, "max_retries", p.route.Policy.MaxRetries, "capacity", p.route.Policy.MaxConcurrentRequests)
		ctx, cancel := context.WithCancel(b.ctx)
		p.stop = cancel
		p.done = make(chan struct{})
		b.workers.Go(func() {
			defer close(p.done)
			if len(p.backends) > 0 {
				loadbalancer.StartHealthChecks(ctx, p.backends, 5*time.Second)
			}
		})
	}
	if b.Metrics != nil {
		routes := map[*obs.Route][]obs.Target{}
		for _, p := range next {
			routes[p.stats] = nil
			for _, b := range p.backends {
				routes[p.stats] = append(routes[p.stats], obs.Target{Stats: b.Breaker.Stats, Weight: b.Weight, Read: func() obs.State { return b.Breaker.Observe(b.IsAlive()) }})
			}
		}
		b.Metrics.Publish(routes)
	}
	b.pools = next
	return mux, nil
}

func (builder *Builder) makePool(r config.Route, old *pool) *pool {
	p := &pool{route: r}
	if builder.Metrics != nil {
		if old != nil && old.route.ID == r.ID {
			p.stats = old.stats
		} else {
			name := r.Name
			if name == "unmatched" {
				name = "route:unmatched"
			}
			p.stats = obs.NewRoute(name)
		}
	}
	prior := map[string]*loadbalancer.Runtime{}
	if old != nil && old.route.ID == r.ID {
		for _, b := range old.backends {
			prior[b.URL] = b.Runtime
		}
		if old.route.Algorithm == r.Algorithm && reflect.DeepEqual(old.route.Backends, r.Backends) {
			p.backends, p.selector = old.backends, old.selector
		}
	}
	if p.selector == nil {
		for _, target := range r.Backends {
			b := loadbalancer.NewBackend(target.URL, nil, target.Weight)
			if live := prior[target.URL]; live != nil {
				b.Runtime = live
			} else {
				key := identity{r.ID, target.URL}
				b.Breaker = builder.gates[key].Value()
				if b.Breaker == nil {
					u, _ := url.Parse(target.URL)
					host := map[string]string{"localhost": "local", "127.0.0.1": "v4", "::1": "v6"}[u.Hostname()]
					id := u.Scheme + "-" + host + "-" + u.Port()
					b.Breaker = resilience.New(r.Policy, r.Name, id)
					if builder.Metrics != nil {
						b.Breaker.Stats = obs.NewBackend(id)
					}
					builder.gates[key] = weak.Make(b.Breaker)
				}
				b.SetAlive(false)
			}
			p.backends = append(p.backends, b)
		}
		if r.Algorithm == "weighted_round_robin" {
			p.selector = loadbalancer.NewWeightedRoundRobin(p.backends)
		} else {
			p.selector = loadbalancer.NewRoundRobin(p.backends)
		}
	}
	p.handler = proxy.NewRoute(r.Name, r.Prefix, r.Policy, p.backends, p.selector)
	return p
}
