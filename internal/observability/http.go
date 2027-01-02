package observability

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/felixge/httpsnoop"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type key struct{}
type Request struct {
	Metrics  *Metrics
	Route    *Route
	ID       string
	Upgraded bool
}

func From(ctx context.Context) *Request { v, _ := ctx.Value(key{}).(*Request); return v }
func Bind(route *Route, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if x := From(r.Context()); x != nil && route != nil {
			x.Route = route
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Metrics) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{}))
	return mux
}

func (m *Metrics) HTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf [16]byte
		rand.Read(buf[:])
		x := &Request{Metrics: m, Route: m.public["unmatched"], ID: hex.EncodeToString(buf[:])}
		r = r.WithContext(context.WithValue(r.Context(), key{}, x))
		r.Header.Set("X-Request-ID", x.ID)
		w.Header().Set("X-Request-ID", x.ID)
		method := r.Method
		switch method {
		case "GET", "HEAD", "POST", "PUT", "DELETE", "PATCH", "OPTIONS":
		default:
			method = "OTHER"
		}
		m.InFlight.Inc()
		defer m.InFlight.Dec()
		stats := httpsnoop.Metrics{Code: 200}
		defer func() {
			if x.Route == m.public["unmatched"] {
				switch r.Pattern {
				case "GET /{$}":
					x.Route = m.public["/"]
				case "GET /health", "GET /version":
					x.Route = m.public[r.Pattern[4:]]
				}
			}
			if x.Upgraded && stats.Code == 200 {
				stats.Code = http.StatusSwitchingProtocols
			}
			route := x.Route
			route.Requests.WithLabelValues(method, strconv.Itoa(stats.Code)).Inc()
			route.Duration.WithLabelValues(method).Observe(stats.Duration.Seconds())
			route.Size.Observe(float64(stats.Written))
			level := slog.LevelInfo
			if stats.Code >= 500 {
				level = slog.LevelError
			} else if stats.Code >= 400 {
				level = slog.LevelWarn
			}
			slog.Log(r.Context(), level, "gateway request", "event", "request", "request_id", x.ID, "route", route.Name, "method", method, "status", stats.Code, "duration_ms", float64(stats.Duration)/float64(time.Millisecond), "response_bytes", stats.Written)
		}()
		// ReverseProxy clears the header map after forwarding interim responses.
		w = httpsnoop.Wrap(w, httpsnoop.Hooks{WriteHeader: func(next httpsnoop.WriteHeaderFunc) httpsnoop.WriteHeaderFunc {
			return func(code int) {
				if code == 101 {
					x.Upgraded = true
				}
				w.Header().Set("X-Request-ID", x.ID)
				next(code)
			}
		}})
		stats.CaptureMetrics(w, func(ww http.ResponseWriter) { next.ServeHTTP(ww, r) })
	})
}
