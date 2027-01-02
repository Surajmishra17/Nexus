package config

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct{ Pool *pgxpool.Pool }

func (r Repository) Load(ctx context.Context) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var s Snapshot
	err := pgx.BeginTxFunc(ctx, r.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		// Read the console revision in the same repeatable-read snapshot as the definitions.
		if err := tx.QueryRow(ctx, "SELECT COALESCE(max(id),0) FROM audit_logs WHERE resource_type IN ('routes','backends','plans')").Scan(&s.Revision); err != nil {
			return err
		}
		return ReadSnapshot(ctx, tx, &s, false)
	})
	if err != nil {
		return Snapshot{}, fmt.Errorf("load configuration: %w", err)
	}
	return s, nil
}

// ReadSnapshot includes disabled definitions when validating administrative writes.
func ReadSnapshot(ctx context.Context, tx pgx.Tx, s *Snapshot, all bool) error {
	rows, err := tx.Query(ctx, "SELECT id,name,capacity,refill_rate FROM plans ORDER BY id")
	if err != nil {
		return err
	}
	s.Plans, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Plan])
	if err != nil {
		return err
	}
	query := `SELECT r.id,r.max_retries,
 r.retry_base_delay_ms,
 r.retry_max_delay_ms,
 r.attempt_timeout_ms,
 r.total_timeout_ms,
 r.failure_threshold,
 r.success_threshold,
 r.open_timeout_ms,
 r.max_concurrent_requests,
 r.name,r.method,r.path_pattern,r.strip_prefix,m.name,r.algorithm,b.url,b.weight
 FROM routes r JOIN permissions m ON m.id=r.permission_id
 LEFT JOIN backends b ON b.route_id=r.id AND (b.active OR $1)
 WHERE r.active OR $1 ORDER BY r.id,b.id`
	rows, err = tx.Query(ctx, query, all)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var route Route
		var target *string
		var weight *int
		p := &route.Policy
		if err := rows.Scan(&route.ID, &p.MaxRetries,
			&p.RetryBaseDelayMS,
			&p.RetryMaxDelayMS,
			&p.AttemptTimeoutMS,
			&p.TotalTimeoutMS,
			&p.FailureThreshold,
			&p.SuccessThreshold,
			&p.OpenTimeoutMS,
			&p.MaxConcurrentRequests,
			&route.Name, &route.Method, &route.Path, &route.Prefix, &route.Permission, &route.Algorithm, &target, &weight); err != nil {
			return err
		}
		if len(s.Routes) == 0 || s.Routes[len(s.Routes)-1].Name != route.Name {
			s.Routes = append(s.Routes, route)
		}
		if target != nil {
			last := &s.Routes[len(s.Routes)-1]
			last.Backends = append(last.Backends, Backend{*target, *weight})
		}
	}
	return rows.Err()
}
