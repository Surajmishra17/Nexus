# Day 6 · PostgreSQL and live configuration

## Architecture

The control plane defines desired behavior through migrations and trusted SQL changes. Each gateway polls PostgreSQL independently. The data plane handles traffic with one local router snapshot, a fresh identity lookup and a shared Redis bucket. No administrative HTTP routes are exposed.

```mermaid
flowchart LR
  Admin[Operator and CLI] --> PG[(PostgreSQL 16)]
  PG -->|snapshot| A[Gateway 8080]
  PG -->|snapshot| B[Gateway 8090]
  Client --> A & B
  A & B -->|credential lookup| PG
  A & B -->|atomic Lua| R[(Redis 7)]
  A & B --> U[Users 8081 to 8083]
  A & B --> O[Orders 8084]
```

### Request flow

```mermaid
flowchart TD
  Request --> Snapshot[Load atomic router pointer once] --> Mux[ServeMux]
  Mux --> Public[Root, health, version]
  Mux -->|protected| Auth[Hash X-API-Key and query PostgreSQL]
  Auth -->|bad key or inactive client| Unauthorized[401]
  Auth -->|database error| Unavailable[503]
  Auth -->|identity in context, remove key| Grant{Route permission?}
  Grant -->|no| Forbidden[403]
  Grant -->|yes| Policy[Select snapshot policy by plan ID]
  Policy -->|missing| Unavailable
  Policy --> Redis[Redis Lua by route and client]
  Redis -->|failure| Unavailable
  Redis -->|empty| Slow[429 Retry-After]
  Redis -->|allowed| Pool{Algorithm}
  Pool --> Direct[Direct]
  Pool --> Balanced[Round robin or smooth weighted]
  Balanced -->|none healthy| Unavailable
  Direct -->|none enabled| Unavailable
  Direct & Balanced --> Proxy[Strip prefix and preserve query]
  Proxy -->|transport failure| Bad[502]
  Proxy --> Backend --> Response
```

### Reload lifecycle

```mermaid
flowchart TD
  Tick[Startup or timer] --> Read[Read only repeatable read, ordered by ID]
  Read --> Compare{Changed?}
  Compare -->|no| Wait[Wait for timer]
  Compare -->|yes| Validate[Validate plans and register patterns on scratch mux]
  Validate --> Build[Construct router and policies, reuse unchanged pools]
  Build --> Workers[Start new probes and cancel obsolete probes]
  Workers --> Swap[Atomic pointer store] --> Wait
  Read & Validate & Build -->|error| Previous{Previous snapshot?}
  Previous -->|yes| Keep[Log and continue with previous router] --> Wait
  Previous -->|no| Exit[Abort startup]
```

A repeatable read transaction makes the plan and route queries see the same committed state. A left join with the backend active filter in the join condition keeps routes with no enabled backends. Deterministic ordering lets the manager skip equivalent snapshots. A mutex serializes writers. Readers keep their existing handler until the request finishes. Only health and scheduling state changes in place, under locks.

The repository pattern puts SQL behind `auth.KeyStore` and `config.Repository.Load`. Middleware can use MemoryStore in tests. One query joins keys, clients and plans and collects permissions in a sorted array. Revocation, expiry, client state, plan assignments and grants apply on the next lookup. Route permissions and plan limits update on refresh. An unknown plan ID fails closed with 503.

Each process reuses a pgxpool with 2 minimum and 10 maximum connections, 30 minute maximum lifetime and 5 minute idle timeout. Two gateways can therefore consume 20 connections plus separate CLI sessions. Startup ping and configuration reads have 5 second budgets, authentication 2 seconds and Redis middleware 500 ms. Ctrl+C cancels polling and probes, allows HTTP shutdown up to 10 seconds and closes clients.

## Schema

```mermaid
erDiagram
  plans ||--o{ clients : assigns
  clients ||--o{ api_keys : owns
  plans ||--o{ plan_permissions : grants
  permissions ||--o{ plan_permissions : included
  permissions ||--o{ routes : protects
  routes ||--o{ backends : targets
  plans {
    bigint id PK
    text name UK
    int capacity
    float refill_rate
  }
  clients {
    varchar id PK
    bigint plan_id FK
    boolean active
  }
  api_keys {
    bigint id PK
    varchar client_id FK
    varchar key_hash UK
    boolean active
    timestamptz expires_at
    timestamptz revoked_at
  }
  permissions {
    bigint id PK
    text name UK
  }
  plan_permissions {
    bigint plan_id PK,FK
    bigint permission_id PK,FK
  }
  routes {
    bigint id PK
    bigint permission_id FK
    text method
    text path_pattern
    text strip_prefix
    text algorithm
    boolean active
  }
  backends {
    bigint id PK
    bigint route_id FK
    text url
    int weight
    boolean active
  }
```

See [the full schema](../migrations/000001_init_schema.up.sql) for names, creation timestamps and checks. Foreign keys use NO ACTION to prevent accidental deletion of referenced records. Disable rows to retain history. Unique method/path and route/URL pairs reject duplicates. The route/URL index also covers lookup by route. Other foreign keys have indexes where a leading key is missing. Only lowercase SHA-256 hex digests are stored.

## Windows 11 setup

PowerShell examples below assume new local containers. Check `docker ps -a` and `docker volume ls` first. Skip creation for existing services, use their own credentials and start stopped containers with `docker start nexus-postgres nexus-redis` if applicable. Use a fresh volume name if the proposed one is already in use. The database and Redis ports bind only to loopback. The Go HTTP servers listen on all interfaces, so use a trusted development machine.

```powershell
Set-Location D:\Nexus
go mod download
$secret = Read-Host 'Local PostgreSQL password' -AsSecureString
$env:POSTGRES_PASSWORD = [Net.NetworkCredential]::new('', $secret).Password
docker run --name nexus-postgres -d -p 127.0.0.1:5432:5432 -e POSTGRES_USER=nexus -e POSTGRES_DB=nexus -e POSTGRES_PASSWORD -v nexus-pgdata:/var/lib/postgresql/data postgres:16
docker run --name nexus-redis -d -p 127.0.0.1:6379:6379 redis:7-alpine
$env:DATABASE_URL = "postgres://nexus:$([Uri]::EscapeDataString($env:POSTGRES_PASSWORD))@127.0.0.1:5432/nexus?sslmode=disable"
Remove-Item Env:POSTGRES_PASSWORD
$env:CONFIG_REFRESH_INTERVAL = '10s'
docker exec nexus-postgres pg_isready -U nexus -d nexus
docker exec nexus-redis redis-cli ping
```

Wait for accepting connections and PONG. The [environment template](../.env.example) lists process variables. Gateway, migrate and seed load DATABASE_URL, CONFIG_REFRESH_INTERVAL and both NEXUS hash settings from `.env` in the working directory. Use one KEY=value per line with optional surrounding quotes. PowerShell values take precedence. Test variables still require explicit shell configuration. Keep DATABASE_URL private. Local examples disable TLS only for loopback.

### Migrate and seed

```powershell
go run ./cmd/migrate up
go run ./cmd/migrate version
```

Expect version 2 and dirty=false. The embedded SQL runs through golang-migrate and tracks schema_migrations. Repeating up leaves edits intact. Gateway startup never migrates or seeds.

**Rollback only on a disposable database** with `go run ./cmd/migrate down-one`. From version 2 this removes named defaults, including edits to those rows. Referenced clients with keys or additional dependencies can block it and leave a dirty migration version. From version 1 this drops all seven tables. Back up first. If dirty, inspect the version, database state and PostgreSQL logs before repairing. Never blindly retry or force a version.

If both Day 5 hash variables are already set, skip key generation. Otherwise capture two outputs from the existing keygen tool in the same terminal. Keep raw keys private and save them securely before closing the shell.

```powershell
function New-NexusCredential {
    $lines = go run ./cmd/keygen
    if ($LASTEXITCODE) { throw 'Key generation failed' }
    [pscustomobject]@{
        Key = [string]($lines -match '^API Key: ') -replace '^API Key: ', ''
        Hash = [string]($lines -match '^API Key Hash: ') -replace '^API Key Hash: ', ''
    }
}
$free = New-NexusCredential
$premium = New-NexusCredential
$env:NEXUS_FREE_KEY_HASH = $free.Hash
$env:NEXUS_PREMIUM_KEY_HASH = $premium.Hash
```

```powershell
go run ./cmd/seed
if ($LASTEXITCODE) { throw 'Seed failed' }
Remove-Item Env:NEXUS_FREE_KEY_HASH, Env:NEXUS_PREMIUM_KEY_HASH
```

Both hashes must be distinct 64-character hex values. The transaction normalizes case, inserts missing keys and verifies ownership. Existing inactive or revoked keys remain unusable. Seeding new hashes adds keys without invalidating old ones.

### Start services

Run the first four lines in separate terminals from D:\Nexus. Run the last two together in the configured shell so both new consoles inherit DATABASE_URL.

```powershell
go run ./cmd/user-service -port=8081
go run ./cmd/user-service -port=8082
go run ./cmd/user-service -port=8083
go run ./cmd/order-service
Start-Process go -ArgumentList 'run ./cmd/gateway -port=8080 -redis localhost:6379'
Start-Process go -ArgumentList 'run ./cmd/gateway -port=8090 -redis localhost:6379 -metrics-addr=127.0.0.1:2113'
```

Equivalent foreground commands in configured terminals are `go run ./cmd/gateway -port=8080` and `go run ./cmd/gateway -port=8090 -metrics-addr=127.0.0.1:2113`. Day 8 gives each instance a separate metrics listener. Stop each with Ctrl+C.

### Manual checks

Use the generation shell or supply your original Day 5 raw keys in place of the two Key properties.

```powershell
$base = 'http://localhost:8080'
curl.exe -i "$base/health"                                      # 200
curl.exe -i "$base/api/users/42"                                # 401
curl.exe -i -H "X-API-Key: $($free.Key)" "$base/api/orders/42"  # 403
curl.exe -i -H "X-API-Key: $($free.Key)" "$base/api/users/42?full=true" # 200, limit 10
curl.exe -i -H "X-API-Key: $($premium.Key)" "$base/api/orders/42" # 200, limit 100
1..30 | ForEach-Object {
    $port = @(8080,8090)[$_ % 2]
    curl.exe -s -o NUL -w "%{http_code} " -H "X-API-Key: $($free.Key)" "http://localhost:$port/api/users/42"
}
```

A burst faster than refill eventually gets 429 with Retry-After. Each gateway has its own balancer but both use `nexus:ratelimit:<route>:<client>`. The Lua script uses Redis time and clamps the balance to capacity before spending a token. Upgrading retains the balance and applies the new refill to elapsed time. Downgrading clamps on the next operation with the lower policy. Expired buckets restart full. Renaming a route starts a different bucket.

## SQL walkthrough

These are illustrative SQL examples, unverified against a running server here. Open `docker exec -it nexus-postgres psql -U nexus -d nexus`. Try changes individually on demo data. Repeat the corresponding curl request after each change. Use a transaction for related edits.

```sql
-- Inspect client assignments and key metadata without digests.
SELECT c.id,c.name,c.active,p.name AS plan FROM clients c JOIN plans p ON p.id=c.plan_id;
SELECT id,client_id,active,created_at,expires_at,revoked_at FROM api_keys ORDER BY id;
SELECT name,method,path_pattern,strip_prefix,algorithm FROM routes WHERE active;

-- Next request can access orders under premium. Restore free for the remaining examples.
UPDATE clients SET plan_id=(SELECT id FROM plans WHERE name='premium') WHERE id='client-001';
UPDATE clients SET plan_id=(SELECT id FROM plans WHERE name='free') WHERE id='client-001';

-- Next lookup gives 401 for all keys on the client. Re-enable after checking.
UPDATE clients SET active=false WHERE id='client-001';
UPDATE clients SET active=true WHERE id='client-001';

-- After refresh, free responses advertise limit 15 and refill at 3/s.
UPDATE plans SET capacity=15,refill_rate=3 WHERE name='free';

-- After refresh and successful probes, expect a 1:2:1 distribution if all are healthy.
UPDATE backends SET weight=1 WHERE route_id=(SELECT id FROM routes WHERE name='users')
 AND url='http://localhost:8081';

-- Start go run ./cmd/user-service -port=8085 first. Traffic starts after a successful probe.
INSERT INTO backends(route_id,url,weight)
 SELECT id,'http://localhost:8085',2 FROM routes WHERE name='users'
 ON CONFLICT (route_id,url) DO NOTHING;

-- After refresh the extra instance disappears from rotation even if healthy.
UPDATE backends SET active=false WHERE route_id=(SELECT id FROM routes WHERE name='users')
 AND url='http://localhost:8085';

-- Optional failure demo with multiple active users. Wait a poll before restoring.
UPDATE routes SET algorithm='direct' WHERE name='users';
-- The validation error keeps the old router. Restore to resume successful refreshes.
UPDATE routes SET algorithm='weighted_round_robin' WHERE name='users';

-- Revoke only a selected demo key. Enter its numeric ID in psql. Next lookup returns 401.
\prompt 'Free key ID to revoke: ' key_id
UPDATE api_keys SET revoked_at=now() WHERE id=:'key_id' AND client_id='client-001';
```

## Automated checks

Use a separate database ending in `_test` with schema creation rights. Create it once if absent. The fixture creates a unique schema and cleans up only that schema. Redis tests use unique temporary keys. Missing variables skip their respective tests.

```powershell
docker exec nexus-postgres createdb -U nexus nexus_test
$env:POSTGRES_TEST_URL = $env:DATABASE_URL.Replace('/nexus?', '/nexus_test?')
$env:REDIS_TEST_ADDR = 'localhost:6379'
go fmt ./...
go mod tidy
go build ./...
go vet ./...
go test -count=1 -v ./...
go test -cover ./...
go test -race ./...
```

Race detection requires CGO and a compatible C compiler.

## Limits and operational behavior

- Polling defaults to 10 seconds. A positive Go duration overrides it. Gateways can briefly disagree. A failed refresh retains routes but protected requests still need live PostgreSQL and Redis. Public health is process liveness.
- Allowed origins are HTTP or HTTPS with an explicit port on localhost, 127.0.0.1 or [::1]. No paths, credentials, queries or fragments. Keep database writer access trusted. Probes reject redirects.
- Patterns use literal segments and single-segment named wildcards. Empty strip prefix preserves the path. Other prefixes must match whole literal segments. GET also handles HEAD under ServeMux. Public paths are reserved.
- Up to 1,000 backends per route, weights 1–10,000, capacity 1–1,000,000 and refill 0.000001–1,000,000 tokens per second. Replacing a balanced pool resets scheduling and may briefly give 503 while probes run. Probes run sequentially per route every five seconds with a two-second timeout each.
- Direct routes accept zero or one active backend. Orders has no health endpoint and goes directly to 8084. A connection failure returns 502. Empty pools return 503 after the normal middleware checks.
