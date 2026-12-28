package store

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Seed(ctx context.Context, pool *pgxpool.Pool, free, premium string) error {
	hashes := []string{free, premium}
	for i, h := range hashes {
		b, err := hex.DecodeString(h)
		if err != nil || len(b) != 32 {
			return errors.New("both seed hashes must be 64 hex characters")
		}
		hashes[i] = hex.EncodeToString(b)
	}
	if hashes[0] == hashes[1] {
		return errors.New("seed hashes must differ")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for i, id := range []string{"client-001", "client-002"} {
			_, err := tx.Exec(ctx, "INSERT INTO api_keys(client_id,key_hash) VALUES($1,$2) ON CONFLICT(key_hash) DO NOTHING", id, hashes[i])
			if err != nil {
				return dbError{"seed insert failed, check migrations and clients", err}
			}
			var owner string
			err = tx.QueryRow(ctx, "SELECT client_id FROM api_keys WHERE key_hash=$1 FOR SHARE", hashes[i]).Scan(&owner)
			if err != nil {
				return dbError{"verify seeded key", err}
			}
			if owner != id {
				return dbError{"key belongs to another client", errors.New("ownership conflict")}
			}
		}
		return nil
	})
	if err != nil {
		if _, ok := err.(dbError); ok {
			return err
		}
		return dbError{"seed failed, check transaction and key ownership", err}
	}
	return nil
}
