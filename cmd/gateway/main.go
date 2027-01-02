package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"nexus/internal/auth"
	"nexus/internal/config"
	obs "nexus/internal/observability"
	"nexus/internal/router"
	"nexus/internal/store"
)

func main() {
	port := flag.String("port", "8080", "Gateway port")
	addr := flag.String("redis", "localhost:6379", "Redis address")
	if err := config.LoadEnv(); err != nil {
		slog.Error("cannot read environment")
		os.Exit(1)
	}
	enabled := true
	if raw := os.Getenv("METRICS_ENABLED"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			slog.Error("invalid METRICS_ENABLED")
			os.Exit(1)
		}
		enabled = v
	}
	bind := os.Getenv("METRICS_ADDR")
	if bind == "" {
		bind = "127.0.0.1:2112"
	}
	flag.StringVar(&bind, "metrics-addr", bind, "private metrics listener")
	flag.BoolVar(&enabled, "metrics-enabled", enabled, "serve metrics")
	flag.Parse()
	var level slog.Level
	if raw := os.Getenv("LOG_LEVEL"); raw != "" && level.UnmarshalText([]byte(raw)) != nil {
		slog.Error("invalid LOG_LEVEL")
		os.Exit(1)
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})))
	if !enabled {
		bind = ""
	} else if bind == "" {
		slog.Error("empty metrics address")
		os.Exit(1)
	}
	if err := run(*port, *addr, bind); err != nil {
		slog.Error("gateway stopped", "event", "shutdown", "reason", err)
		os.Exit(1)
	}
}

func run(port, addr, bind string) error {
	interval := 10 * time.Second
	if raw := os.Getenv("CONFIG_REFRESH_INTERVAL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return errors.New("CONFIG_REFRESH_INTERVAL must be a positive duration")
		}
		interval = d
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := store.NewPostgres(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()
	redis, err := store.NewRedisClient(addr)
	if err != nil {
		return errors.New("Redis connection failed")
	}
	defer redis.Close()

	builder := router.New(ctx, auth.PostgresStore{Pool: pool}, redis)
	defer builder.Close()
	metrics := obs.New(pool)
	metrics.Interval.Set(interval.Seconds())
	builder.Metrics = metrics
	repo := config.Repository{Pool: pool}
	manager := config.NewManager(repo.Load, builder.Build)
	manager.Metrics = metrics
	if err := manager.Refresh(ctx); err != nil {
		return fmt.Errorf("initial configuration: %w", err)
	}
	done := make(chan struct{})
	go func() { defer close(done); manager.Run(ctx, interval) }()
	defer func() { stop(); <-done }()

	server := &http.Server{Addr: ":" + port, Handler: metrics.HTTP(manager), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	servers := []*http.Server{server}
	if bind != "" {
		servers = append(servers, &http.Server{Addr: bind, Handler: metrics.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second})
	}
	result := make(chan error, len(servers))
	listeners := make([]net.Listener, len(servers))
	for i, s := range servers {
		l, err := net.Listen("tcp", s.Addr)
		if err != nil {
			return fmt.Errorf("listen %s: %w", s.Addr, err)
		}
		defer l.Close()
		listeners[i] = l
	}
	for i, s := range servers {
		go func() { result <- s.Serve(listeners[i]) }()
	}
	slog.Info("gateway ready", "event", "startup", "api", server.Addr, "metrics", bind, "refresh", interval)
	select {
	case err = <-result:
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, s := range servers {
		if e := s.Shutdown(shutdown); e != nil {
			s.Close()
			err = errors.Join(err, e)
		}
	}
	return err
}
