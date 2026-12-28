package router

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"nexus/internal/auth"
	"nexus/internal/config"
	"nexus/internal/loadbalancer"
	"nexus/internal/middleware"
	"nexus/internal/proxy"
	"nexus/internal/ratelimiter"
)

type pool struct {
	route    config.Route
	handler  http.Handler
	backends []*loadbalancer.Backend
	stop     context.CancelFunc
}

type Builder struct {
	ctx     context.Context
	store   auth.KeyStore
	redis   *redis.Client
	pools   map[string]*pool
	workers sync.WaitGroup
}

func New(ctx context.Context, store auth.KeyStore, redis *redis.Client) *Builder {
	return &Builder{ctx: ctx, store: store, redis: redis}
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
	next := map[string]*pool{}
	for _, r := range s.Routes {
		p := b.pools[r.Name]
		if p == nil || !reflect.DeepEqual(p.route, r) {
			var err error
			p, err = makePool(r)
			if err != nil {
				return nil, err
			}
		}
		next[r.Name] = p
		Register(mux, r, p.handler, b.store, selectPolicy)
	}

	// Only change worker ownership once the entire router has been built.
	for name, p := range next {
		if b.pools[name] == p {
			continue
		}
		ctx, cancel := context.WithCancel(b.ctx)
		p.stop = cancel
		if p.route.Algorithm != "direct" && len(p.backends) > 0 {
			b.workers.Go(func() { loadbalancer.StartHealthChecks(ctx, p.backends, 5*time.Second) })
		}
	}
	for name, p := range b.pools {
		if next[name] != p {
			p.stop()
		}
	}
	b.pools = next
	return mux, nil
}

func makePool(r config.Route) (*pool, error) {
	p := &pool{route: r}
	for _, target := range r.Backends {
		h, err := proxy.NewReverseProxy(target.URL, r.Prefix)
		if err != nil {
			return nil, errors.New("cannot construct proxy")
		}
		backend := loadbalancer.NewBackend(target.URL, h, target.Weight)
		backend.SetAlive(false)
		p.backends = append(p.backends, backend)
	}
	switch {
	case len(p.backends) == 0:
		p.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "No enabled backend", 503) })
	case r.Algorithm == "direct":
		p.handler = p.backends[0].Proxy
	case r.Algorithm == "round_robin":
		p.handler = loadbalancer.NewRoundRobin(p.backends)
	default:
		p.handler = loadbalancer.NewWeightedRoundRobin(p.backends)
	}
	return p, nil
}
