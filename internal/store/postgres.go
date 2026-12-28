package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Keep driver diagnostics available for errors.Is without logging connection strings.
type dbError struct {
	operation string
	cause     error
}

func (e dbError) Error() string { return "PostgreSQL: " + e.operation }
func (e dbError) Unwrap() error { return e.cause }

func NewPostgres(ctx context.Context) (*pgxpool.Pool, error) {
	raw := os.Getenv("DATABASE_URL")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" || len(u.Path) < 2 {
		return nil, errors.New("DATABASE_URL requires a PostgreSQL URL with host and database")
	}
	// Re-encode userinfo so a literal @ in a password isn't a host separator.
	cfg, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		return nil, dbError{"invalid DATABASE_URL options", err}
	}
	cfg.MaxConns = 10
	cfg.MinConns = 2
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.ConnConfig.ConnectTimeout = 3 * time.Second
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "15000"
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, dbError{"pool initialization failed", err}
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		reason := "ping failed, check server and credentials"
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			switch pgErr.Code {
			case "28P01", "28000":
				reason = "authentication failed, check DATABASE_URL user and password"
			case "3D000":
				reason = "database named in DATABASE_URL does not exist"
			default:
				reason = "server rejected connection (SQLSTATE " + pgErr.Code + ")"
			}
		}
		return nil, fmt.Errorf("startup: %w", dbError{reason, err})
	}
	return pool, nil
}
