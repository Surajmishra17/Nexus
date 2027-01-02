package tests

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/jackc/pgx/v5/pgxpool"

	"nexus/internal/auth"
	"nexus/internal/config"
	"nexus/internal/store"
	"nexus/migrations"
)

func TestPostgres(t *testing.T) {
	withDatabase(t, testGateway)
}
func withDatabase(t *testing.T, run func(*testing.T, context.Context, *pgxpool.Pool)) {
	raw := os.Getenv("POSTGRES_TEST_URL")
	if raw == "" {
		t.Skip("POSTGRES_TEST_URL not configured")
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.HasSuffix(u.Path, "_test") || raw == os.Getenv("DATABASE_URL") {
		t.Fatal("use a separate database ending in _test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	t.Setenv("DATABASE_URL", raw)
	admin, err := store.NewPostgres(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	// Only interpolate the locally generated identifier. Keep public off the search path.
	schema := fmt.Sprintf("nexus_fixture_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := admin.Exec(cleanup, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	t.Setenv("DATABASE_URL", u.String())
	db, err := store.NewPostgres(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var current string
	if err := db.QueryRow(ctx, "SELECT current_schema()").Scan(&current); err != nil || current != schema {
		t.Fatal("fixture isolation failed")
	}
	m, err := migrations.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Up(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(m.Up(), migrate.ErrNoChange) {
		t.Fatal("repeated migration")
	}
	if v, dirty, err := m.Version(); v != 4 || dirty || err != nil {
		t.Fatal(v, dirty, err)
	}
	run(t, ctx, db)
}
func testGateway(t *testing.T, ctx context.Context, db *pgxpool.Pool) {
	a, b, c := auth.HashAPIKey("a"), auth.HashAPIKey("b"), auth.HashAPIKey("c")
	seed := func() {
		if err := store.Seed(ctx, db, strings.ToUpper(a), b); err != nil {
			t.Fatal(err)
		}
	}
	seed()
	seed()
	keys := auth.PostgresStore{Pool: db}
	lookup := func(h string) auth.Client {
		client, err := keys.FindClient(ctx, h)
		if err != nil {
			t.Fatal(err)
		}
		return client
	}
	invalid := func(h string) {
		if _, err := keys.FindClient(ctx, h); !errors.Is(err, auth.ErrInvalidAPIKey) {
			t.Fatal("expected invalid key", err)
		}
	}
	exec := func(sql string, args ...any) {
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	if store.Seed(ctx, db, c, a) == nil {
		t.Fatal("accepted cross-client key")
	}
	invalid(c)
	free, premium := lookup(a), lookup(b)
	if free.ID != "client-001" || free.Capacity != 10 || !free.HasPermission("users:read") || free.HasPermission("orders:read") || !premium.HasPermission("orders:read") || !premium.HasPermission("users:read") {
		t.Fatal("default grants")
	}
	exec("INSERT INTO api_keys(client_id,key_hash) VALUES($1,$2)", free.ID, c)
	if lookup(c).ID != free.ID {
		t.Fatal("second key")
	}
	exec("UPDATE api_keys SET revoked_at=now() WHERE key_hash=$1", a)
	seed()
	invalid(a)
	exec("UPDATE api_keys SET expires_at=now()-interval '1 second' WHERE key_hash=$1", c)
	invalid(c)
	exec("UPDATE api_keys SET expires_at=NULL,active=false WHERE key_hash=$1", c)
	invalid(c)
	exec("UPDATE api_keys SET active=true WHERE key_hash=$1", c)
	exec("UPDATE clients SET active=false WHERE id=$1", free.ID)
	invalid(c)
	exec("UPDATE clients SET active=true,plan_id=$1 WHERE id=$2", premium.PlanID, free.ID)
	exec("UPDATE plans SET capacity=123,refill_rate=13 WHERE id=$1", premium.PlanID)
	if upgraded := lookup(c); upgraded.Capacity != 123 || upgraded.RefillRate != 13 || !upgraded.HasPermission("orders:read") {
		t.Fatal("upgrade")
	}
	load := func() config.Snapshot {
		s, err := (config.Repository{Pool: db}).Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := config.Validate(s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := load()
	if len(s.Routes) != 2 || len(s.Plans) != 2 {
		t.Fatal("missing configuration")
	}
	for _, p := range s.Plans {
		if p.ID == premium.PlanID && p.Capacity != 123 {
			t.Fatal("stale policy")
		}
	}
	for _, r := range s.Routes {
		if r.Name == "users" && len(r.Backends) != 3 {
			t.Fatal("missing users")
		}
	}
	for _, r := range s.Routes {
		if r.Policy.FailureThreshold != 5 || (r.Name == "orders" && r.Policy.MaxRetries != 0) {
			t.Fatal(r.Policy)
		}
	}
	exec("UPDATE routes SET failure_threshold=7")
	if load().Routes[0].Policy.FailureThreshold != 7 {
		t.Fatal("policy not loaded")
	}
	if _, err := db.Exec(ctx, "UPDATE routes SET total_timeout_ms=1"); err == nil {
		t.Fatal("invalid timeout accepted")
	}
	exec("UPDATE backends SET active=false")
	for _, r := range load().Routes {
		if len(r.Backends) != 0 {
			t.Fatal("disabled backend loaded")
		}
	}
}
