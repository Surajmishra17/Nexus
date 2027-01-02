package proxy

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"nexus/internal/loadbalancer"
	obs "nexus/internal/observability"
	"nexus/internal/resilience"
)

func NewReverseProxy(target, prefix string) (http.Handler, error) {
	u, err := url.Parse(target)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return nil, errors.New("invalid upstream")
	}
	b := loadbalancer.NewBackend(target, nil, 1)
	return NewRoute("direct", prefix, resilience.Default(), []*loadbalancer.Backend{b}, loadbalancer.NewRoundRobin([]*loadbalancer.Backend{b})), nil
}

func NewRoute(name, prefix string, p resilience.Policy, backends []*loadbalancer.Backend, selector loadbalancer.Selector) http.Handler {
	targets := make(map[*loadbalancer.Backend]*url.URL)
	for _, b := range backends {
		targets[b], _ = url.Parse(b.URL)
	} // validated by config or NewReverseProxy
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			r := pr.Out
			if x := obs.From(r.Context()); x != nil {
				r.Header.Set("X-Request-ID", x.ID)
			}
			r.Header.Del("X-API-Key")
			r.Trailer.Del("X-API-Key")
			pr.SetXForwarded()
			r.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
			r.URL.RawPath = strings.TrimPrefix(r.URL.RawPath, prefix)
			if r.URL.Path == "" {
				r.URL.Path = "/"
			}
		},
		ModifyResponse: func(resp *http.Response) error { resp.Header.Del("X-Request-ID"); return nil },
		Transport:      &transport{route: name, policy: p, selector: selector, targets: targets, base: shared, delay: p.Delay},
		// Suppress raw transport errors (which may contain sensitive URLs).
		ErrorLog: log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				return
			}
			status := 502
			if errors.Is(err, errUnavailable) {
				status = 503
			}
			if errors.Is(err, errTimeout) {
				status = 504
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]string{"error": http.StatusText(status)})
		},
	}
}
