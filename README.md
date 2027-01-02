# Nexus API Gateway

Day 9 adds [Nexus Console and the management API](docs/day9-admin-console.md). Apply migration 4 before starting the updated gateway. The dashboard runs on localhost port 3000 and the private control plane on loopback port 9091. Existing keys stay valid. No reseeding is required.

Day 8 adds [observability and a Windows demo guide](docs/day8-observability.md). The gateway serves Prometheus metrics separately at http://127.0.0.1:2112/metrics and writes JSON logs with a fresh X-Request-ID for each request. Give a second gateway its own listener with `-metrics-addr 127.0.0.1:2113`.

After starting the services below, use a separate PowerShell terminal to start the optional monitoring stack.

```powershell
$env:GRAFANA_ADMIN_PASSWORD = [Net.NetworkCredential]::new('', (Read-Host 'Local Grafana password' -AsSecureString)).Password
docker compose -f deployments/monitoring/compose.yaml up -d
.\scripts\monitoring-smoke-test.ps1
```

Check [Prometheus targets](http://127.0.0.1:9090/targets) and the [Grafana dashboard](http://127.0.0.1:3001/d/nexus-overview) with user `admin`. If Docker Desktop cannot reach loopback, follow the [private listener instructions](docs/day8-observability.md#monitoring) before changing the bind address. Stop with `docker compose -f deployments/monitoring/compose.yaml stop`.

Nexus routes requests to Go user and order services. It checks API keys and permissions, applies Redis token buckets per client and route group, and distributes user requests across healthy instances.

Day 6 stores credentials, plans, permissions and routes in PostgreSQL 16. See the [Day 6 guide](docs/day6-postgresql.md) for diagrams, SQL changes, rollback precautions, two gateways and integration tests.

Day 7 adds per-backend circuit breakers, concurrency limits and safe failover. The [resilience guide](docs/day7-resilience.md) includes diagrams, the route policy reference, isolated failure simulations and interview practice. For an existing Day 6 installation, run `go run ./cmd/migrate up` and `go run ./cmd/migrate version` before starting the gateway. Expect version 4 with dirty=false for Day 9. Keep existing keys and skip generation and seeding.

Bodyless GET and HEAD requests can try up to three distinct healthy instances within six seconds. Each attempt has two seconds to receive headers. Orders use one direct instance with zero retries. The gateway checks /health on all instances including orders. Use `-fail-status=503` or `-delay=5s` on a local user-service instance to exercise failover.

## Run locally with PowerShell

Install Go 1.27.5 or later and Docker Desktop, or use existing PostgreSQL 16 and Redis 7 instances. Run the commands from the repository root. Use a trusted development machine because the HTTP servers bind to all interfaces.

### 1. Start PostgreSQL and Redis

Skip each container command if that service exists. Use its existing password and database settings. The password prompt assumes a local development account.

```powershell
go mod download
$secret = Read-Host 'Local PostgreSQL password' -AsSecureString
$env:POSTGRES_PASSWORD = [Net.NetworkCredential]::new('', $secret).Password
docker run --name nexus-postgres -d -p 127.0.0.1:5432:5432 -e POSTGRES_USER=nexus -e POSTGRES_DB=nexus -e POSTGRES_PASSWORD -v nexus-pgdata:/var/lib/postgresql/data postgres:16
$env:DATABASE_URL = "postgres://nexus:$([Uri]::EscapeDataString($env:POSTGRES_PASSWORD))@127.0.0.1:5432/nexus?sslmode=disable"
Remove-Item Env:POSTGRES_PASSWORD
docker run --name nexus-redis -d -p 127.0.0.1:6379:6379 redis:7-alpine
```

### 2. Start the backends

Run each line in its own terminal and keep all four processes running.

```powershell
go run ./cmd/user-service -port 8081
go run ./cmd/user-service -port 8082
go run ./cmd/user-service -port 8083
go run ./cmd/order-service
```

The order service listens on **8084**. The three user instances have weights of 5, 2 and 1 respectively. The gateway probes their `/health` endpoints every five seconds.

### 3. Generate two keys and start the gateway

Return to the terminal with DATABASE_URL after PostgreSQL is ready. For existing Day 5 hashes skip generation and run the migration and seed commands directly. It captures the key generator output without printing the raw keys. Keep this terminal open for the requests below.

```powershell
go run ./cmd/migrate up
go run ./cmd/migrate version
function New-NexusCredential {
    $lines = go run ./cmd/keygen
    if ($LASTEXITCODE -ne 0) { throw "Key generation failed" }
    [pscustomobject]@{
        Key  = [string]($lines -match '^API Key: ') -replace '^API Key: ', ''
        Hash = [string]($lines -match '^API Key Hash: ') -replace '^API Key Hash: ', ''
    }
}

$free = New-NexusCredential
$premium = New-NexusCredential
$env:NEXUS_FREE_KEY_HASH = $free.Hash
$env:NEXUS_PREMIUM_KEY_HASH = $premium.Hash
go run ./cmd/seed
if ($LASTEXITCODE -ne 0) { throw "Seed failed" }
Remove-Item Env:NEXUS_FREE_KEY_HASH, Env:NEXUS_PREMIUM_KEY_HASH
Start-Process -FilePath go -ArgumentList 'run ./cmd/gateway -port 8080 -redis localhost:6379'
```

The gateway opens in its own console. Wait for its startup log, then run the requests in the PowerShell session where you generated the keys.

### 4. Try the routes

```powershell
$base = 'http://localhost:8080'
Invoke-RestMethod "$base/health"
Invoke-RestMethod "$base/api/users/42" -Headers @{ 'X-API-Key' = $free.Key }
Invoke-RestMethod "$base/api/orders/42" -Headers @{ 'X-API-Key' = $premium.Key }
```

| GET route | Access | Expected response |
| --- | --- | --- |
| `/`, `/health`, `/version` | Public | Gateway metadata |
| `/api/users/{id}` | Free and premium | User ID and serving instance |
| `/api/orders/{id}` | Premium | Order ID and status |

Missing or invalid keys return 401. Free clients requesting orders receive 403. Exhausted buckets return 429 with `Retry-After` in seconds. Free clients can burst to 10 requests and refill at 2 per second. Premium clients can burst to 100 and refill at 20 per second per route group.

## Configuration

| Variable | Used by | Value |
| --- | --- | --- |
| `METRICS_ENABLED` | Gateway | Default true |
| `METRICS_ADDR` | Gateway | Default 127.0.0.1:2112 |
| `LOG_LEVEL` | Gateway | debug, info (default), warn or error |
| `GRAFANA_ADMIN_PASSWORD` | Monitoring Compose | Required local bootstrap password |
| `NEXUS_FREE_KEY_HASH` | Seed only | SHA-256 hash of the free key, encoded as 64 hexadecimal characters |
| `NEXUS_PREMIUM_KEY_HASH` | Seed only | A different 64-character SHA-256 hash for the premium key |
| `DATABASE_URL` | Gateway, seed, migrate | PostgreSQL connection URL |
| `CONFIG_REFRESH_INTERVAL` | Gateway | Positive Go duration, default 10s |
| `POSTGRES_TEST_URL` | Integration test | Separate database ending in _test |
| `REDIS_TEST_ADDR` | Distributed limiter test, optional | Redis host and port, such as `localhost:6379` |

Send the raw key in `X-API-Key`. Keep both keys private. The gateway checks credentials in PostgreSQL on every authenticated request and requires reachable Redis. Gateway, migrate and seed load a local `.env` from the working directory. PowerShell variables take precedence. Its flags default to `-port 8080` and `-redis localhost:6379`.

## Run tests

```powershell
$env:REDIS_TEST_ADDR = 'localhost:6379'
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
```

Without `REDIS_TEST_ADDR`, Go skips the distributed token bucket test. The gateway route tests use temporary HTTP backends and a test limiter. They run without Redis or standalone Nexus processes. The race detector requires CGO and a compatible C compiler on Windows.

## Stop local services

Use Ctrl+C in each foreground service terminal. If you started the Redis container above, run `docker stop nexus-redis`.
