package config

import (
	"context"
	"errors"
	"log"
	"net/http"
	"reflect"
	"sync"
	"sync/atomic"
	"time"
)

type published struct {
	config  Snapshot
	handler http.Handler
}
type Manager struct {
	load    func(context.Context) (Snapshot, error)
	build   func(Snapshot) (http.Handler, error)
	current atomic.Pointer[published]
	mu      sync.Mutex
}

func NewManager(load func(context.Context) (Snapshot, error), build func(Snapshot) (http.Handler, error)) *Manager {
	return &Manager{load: load, build: build}
}

func (m *Manager) Refresh(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.load(ctx)
	if err != nil {
		return errors.New("configuration query failed, check PostgreSQL and migrations")
	}
	if old := m.current.Load(); old != nil && reflect.DeepEqual(old.config, s) {
		return nil
	}
	if err := Validate(s); err != nil {
		return err
	}
	h, err := m.build(s)
	if err != nil {
		return err
	}
	m.current.Store(&published{s, h})
	log.Printf("Published %d routes and %d plans", len(s.Routes), len(s.Plans))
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
				log.Printf("Keeping previous configuration: %v", err)
			}
		}
	}
}
