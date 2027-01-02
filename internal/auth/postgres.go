package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	obs "nexus/internal/observability"
)

type PostgresStore struct{ Pool *pgxpool.Pool }

func (s PostgresStore) FindClient(ctx context.Context, hash string) (Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	var c Client
	err := s.Pool.QueryRow(ctx, `SELECT c.id,c.name,c.active,p.id,p.name,p.capacity,p.refill_rate,
 ARRAY(SELECT m.name FROM plan_permissions g JOIN permissions m ON m.id=g.permission_id
 WHERE g.plan_id=p.id ORDER BY m.name)
 FROM api_keys k JOIN clients c ON c.id=k.client_id JOIN plans p ON p.id=c.plan_id
 WHERE k.key_hash=$1 AND k.active AND c.active AND k.revoked_at IS NULL
 AND (k.expires_at IS NULL OR k.expires_at>now())`, hash).Scan(&c.ID, &c.Name, &c.Active, &c.PlanID, &c.Plan, &c.Capacity, &c.RefillRate, &c.Permissions)
	if x := obs.From(ctx); x != nil {
		opErr := err
		if errors.Is(err, pgx.ErrNoRows) {
			opErr = nil
		}
		x.Metrics.Postgres.Observe("find_client", start, opErr)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Client{}, ErrInvalidAPIKey
	}
	if err != nil {
		return Client{}, fmt.Errorf("lookup client: %w", err)
	}
	return c, nil
}
