package router

import (
	"context"
	"log/slog"
	"net/http"
	"reflect"
	"sync"
	"time"
	"weak"

	"github.com/redis/go-redis/v9"

	"nexus/internal/auth"
	"nexus/internal/config"
	"nexus/internal/loadbalancer"
	"nexus/internal/middleware"
	"nexus/internal/proxy"
	"nexus/internal/ratelimiter"
	"nexus/internal/resilience"
)

type pool struct {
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
	mux.Handle(r.Method+" "+r.Path, middleware.Chain(h, middleware.Authenticate(store), middleware.Authorize(r.Permission), middleware.RateLimitWith(r.Name, policy)))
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
		Register(mux, r, p.handler, b.store, selectPolicy)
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
	b.pools = next
	return mux, nil
}

func (builder *Builder) makePool(r config.Route, old *pool) *pool {
	p := &pool{route: r}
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
					b.Breaker = resilience.New(r.Policy, r.Name, target.URL)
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
