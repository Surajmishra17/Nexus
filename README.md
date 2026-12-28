# Nexus API Gateway

Nexus routes requests to Go user and order services. It checks API keys and permissions, applies Redis token buckets per client and route group, and distributes user requests across healthy instances.

## Run locally with PowerShell

Install Go 1.27.5 or later and Docker Desktop, or use an existing Redis 7 instance. Run the commands from the repository root. Use a trusted development machine because the HTTP servers bind to all interfaces.

### 1. Start Redis

Skip the Docker command if Redis is already running on port 6379.

```powershell
go mod download
docker run --name nexus-redis --rm -d -p 127.0.0.1:6379:6379 redis:7-alpine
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

Run this block in a new terminal. It captures the key generator output without printing the raw keys. Keep this terminal open for the requests below.

```powershell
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
| `NEXUS_FREE_KEY_HASH` | Gateway, required | SHA-256 hash of the free key, encoded as 64 hexadecimal characters |
| `NEXUS_PREMIUM_KEY_HASH` | Gateway, required | A different 64-character SHA-256 hash for the premium key |
| `REDIS_TEST_ADDR` | Distributed limiter test, optional | Redis host and port, such as `localhost:6379` |

Send the raw key in `X-API-Key`. Keep both keys private. The gateway reads hashes at startup and requires a reachable Redis instance. Its flags default to `-port 8080` and `-redis localhost:6379`.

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
