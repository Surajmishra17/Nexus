package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"nexus/internal/auth"
	"nexus/internal/config"
	"nexus/internal/router"
	"nexus/internal/store"
)

func main() {
	port := flag.String("port", "8080", "Gateway port")
	addr := flag.String("redis", "localhost:6379", "Redis address")
	flag.Parse()
	if err := run(*port, *addr); err != nil {
		log.Fatal(err)
	}
}

func run(port, addr string) error {
	if err := config.LoadEnv(); err != nil {
		return err
	}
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
	repo := config.Repository{Pool: pool}
	manager := config.NewManager(repo.Load, builder.Build)
	if err := manager.Refresh(ctx); err != nil {
		return fmt.Errorf("initial configuration: %w", err)
	}
	done := make(chan struct{})
	go func() { defer close(done); manager.Run(ctx, interval) }()
	defer func() { stop(); <-done }()

	server := &http.Server{Addr: ":" + port, Handler: manager, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	result := make(chan error, 1)
	go func() { result <- server.ListenAndServe() }()
	log.Printf("Nexus gateway on :%s, refresh every %s", port, interval)
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			server.Close()
			return err
		}
		return nil
	}
}
