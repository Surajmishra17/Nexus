package config

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var routeName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var segment = regexp.MustCompile(`^([a-zA-Z0-9._~-]+|\{[A-Za-z_][A-Za-z0-9_]*\})$`)

func Validate(s Snapshot) error {
	plans := map[int64]bool{}
	names := map[string]bool{}
	for _, p := range s.Plans {
		if p.ID <= 0 || plans[p.ID] || names[p.Name] || strings.TrimSpace(p.Name) == "" || p.Capacity < 1 || p.Capacity > 1000000 || math.IsNaN(p.Refill) || p.Refill < 1e-6 || p.Refill > 1e6 {
			return errors.New("invalid or duplicate plan")
		}
		plans[p.ID] = true
		names[p.Name] = true
	}
	mux := http.NewServeMux()
	routes := map[string]bool{}
	for i, r := range s.Routes {
		if !routeName.MatchString(r.Name) || routes[r.Name] || strings.TrimSpace(r.Permission) == "" {
			return fmt.Errorf("invalid route identity at index %d", i)
		}
		routes[r.Name] = true
		if err := validateRoute(mux, r); err != nil {
			return fmt.Errorf("route %s: %w", r.Name, err)
		}
	}
	return nil
}

func validateRoute(mux *http.ServeMux, r Route) error {
	if !r.Policy.Valid() {
		return errors.New("invalid resilience policy")
	}
	switch r.Method {
	case "GET", "HEAD", "POST", "PUT", "DELETE", "PATCH", "OPTIONS":
	default:
		return errors.New("invalid method")
	}
	if !strings.HasPrefix(r.Path, "/") || !strings.HasPrefix(r.Path, r.Prefix+"/") || strings.Contains(r.Prefix, "{") {
		return errors.New("invalid strip prefix")
	}
	parts := strings.Split(r.Path[1:], "/")
	if len(parts) == 1 && (parts[0] == "health" || parts[0] == "version" || strings.HasPrefix(parts[0], "{")) {
		return errors.New("public endpoint overlap")
	}
	for _, part := range parts {
		if !segment.MatchString(part) || part == "." || part == ".." {
			return errors.New("invalid path segment")
		}
	}
	if err := register(mux, r.Method+" "+r.Path); err != nil {
		return err
	}
	switch r.Algorithm {
	case "direct":
		if len(r.Backends) > 1 {
			return errors.New("direct requires at most one backend")
		}
	case "weighted_round_robin", "round_robin":
	default:
		return errors.New("unknown algorithm")
	}
	if len(r.Backends) > 1000 {
		return errors.New("too many backends")
	}
	seen := map[string]bool{}
	for _, b := range r.Backends {
		if b.Weight < 1 || b.Weight > 10000 {
			return errors.New("invalid weight")
		}
		u, err := url.Parse(b.URL)
		if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || strings.ContainsAny(b.URL, "?#") || u.Path != "" {
			return errors.New("expected HTTP(S) origin")
		}
		switch u.Hostname() {
		case "localhost", "127.0.0.1", "::1":
		default:
			return errors.New("backend host outside loopback allowlist")
		}
		port, err := strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 || strconv.Itoa(port) != u.Port() || seen[u.String()] {
			return errors.New("missing or invalid port or duplicate backend")
		}
		seen[u.String()] = true
	}
	return nil
}

// ServeMux reports malformed and ambiguous patterns by panicking.
func register(mux *http.ServeMux, pattern string) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("invalid or conflicting ServeMux pattern")
		}
	}()
	mux.Handle(pattern, http.NotFoundHandler())
	return nil
}
