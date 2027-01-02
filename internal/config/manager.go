package config

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	obs "nexus/internal/observability"
)

type published struct {
	config  Snapshot
	handler http.Handler
}
type Manager struct {
	load    func(context.Context) (Snapshot, error)
	build   func(Snapshot) (http.Handler, error)
	Metrics *obs.Metrics
	current atomic.Pointer[published]
	mu      sync.Mutex
}

func NewManager(load func(context.Context) (Snapshot, error), build func(Snapshot) (http.Handler, error)) *Manager {
	return &Manager{load: load, build: build}
}

func (m *Manager) Refresh(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := "error"
	start := time.Now()
	defer func() {
		if m.Metrics != nil {
			m.Metrics.Reload.WithLabelValues(result).Inc()
			if result == "success" || result == "unchanged" {
				m.Metrics.LastSuccess.SetToCurrentTime()
				m.Metrics.AppliedRevision.Set(float64(m.current.Load().config.Revision))
				m.Metrics.RefreshFailed.Set(0)
			} else {
				m.Metrics.RefreshFailed.Set(1)
			}
		}
	}()
	s, err := m.load(ctx)
	if m.Metrics != nil {
		m.Metrics.Postgres.Observe("refresh_configuration", start, err)
	}
	if err != nil {
		return errors.New("configuration query failed, check PostgreSQL and migrations")
	}
	if old := m.current.Load(); old != nil && reflect.DeepEqual(old.config, s) {
		result = "unchanged"
		return nil
	}
	if err := Validate(s); err != nil {
		result = "invalid"
		return err
	}
	h, err := m.build(s)
	if err != nil {
		return err
	}
	m.current.Store(&published{s, h})
	result = "success"
	slog.Info("configuration published", "event", "config_reload", "routes", len(s.Routes), "plans", len(s.Plans))
	return nil
}

func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := m.current.Load()
	if p == nil {
		http.Error(w, "Configuration unavailable", 503)
		return
	}
	p.handler.ServeHTTP(w, r)
}

func (m *Manager) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := m.Refresh(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("keeping previous configuration", "event", "config_reload", "reason", err)
			}
		}
	}
}
