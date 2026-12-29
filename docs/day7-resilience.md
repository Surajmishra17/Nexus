# Day 7 · Resilient upstream requests

The gateway limits how long it waits for upstream headers, isolates overloaded instances and tries another eligible origin when replay is safe. Apply migration 3 before starting this version. The [README](../README.md) covers initial setup.

## High-level design

```mermaid
flowchart LR
 C[Client] --> M[Atomic route snapshot]
 M --> Public[Public handlers]
 M --> A[Authenticate and authorize]
 PG[(PostgreSQL)] --> A
 PG --> R[Refresh and validate]
 R --> M
 A --> L[One Redis token bucket decision]
 L --> P[ReverseProxy]
 P --> T[Resilient transport]
 T --> U[User instances]
 T --> O[Order instance]
 H[Active health checks] --> U
 H --> O
```

## Component design

```mermaid
classDiagram
 Manager --> Repository : repeatable read
 Manager --> Builder : validated snapshot
 Builder --> Pool : one per active route
 Pool --> Selector
 Selector <|.. RoundRobin
 Selector <|.. WeightedRoundRobin
 Pool --> ReverseProxy
 ReverseProxy --> transport : RoundTrip
 transport --> Selector : Select excluding tried origins
 Selector --> Backend
 Backend --> Runtime : shared across snapshots
 Runtime --> CircuitBreaker : health is separate
 CircuitBreaker --> Policy
 CircuitBreaker --> Permit : Acquire
 transport --> HTTPTransport : pooled connections
 transport --> heldBody
 heldBody --> Permit : Release
```

## Circuit and capacity

```mermaid
stateDiagram-v2
 [*] --> CLOSED
 CLOSED --> OPEN : 5 consecutive failures
 OPEN --> HALF_OPEN : cooldown elapsed and slot acquired
 HALF_OPEN --> OPEN : failed probe restarts cooldown
 HALF_OPEN --> HALF_OPEN : first success or cancellation
 HALF_OPEN --> CLOSED : second successful probe
```

Each route and origin has a local circuit. OPEN becomes eligible after 15 seconds. Only the next admitted request changes state. No timer goroutine sits waiting for each circuit. A mutex protects the snapshot and the bulkhead together. Selection only inspects availability. The winning backend rechecks health and acquires a permit atomically with the capacity check. A lost race skips that candidate for this request.

A bulkhead is a nonblocking limit on work already in progress. Each backend starts with 100 slots. Saturation skips that backend without allocating a probe or queuing the client. The breaker records the result at headers. Capacity stays occupied through the response stream. Two separate `sync.Once` guards let an old attempt release its slot even when a generation change invalidated its result. Releasing an unfinished probe abandons it neutrally. A canceled probe does not erase earlier successful probes.

The database query excludes inactive routes and backends. Newly configured backends, including orders, must pass GET /health before receiving traffic. A worker checks each pool every five seconds with a two-second client timeout and no redirect following. A health check uses neither client credentials nor a normal permit. Its 200 can restore active health while the circuit remains OPEN. This detects the common case where /health works but business requests fail.

## One complete request

```mermaid
sequenceDiagram
 participant C as Client
 participant G as Auth and rate limit
 participant P as ReverseProxy
 participant T as Resilient transport
 participant A as Backend A
 participant B as Backend B
 C->>G: GET /api/users/42?q=1
 G->>P: Authorized, one token spent
 P->>T: GET /users/42?q=1 without API key
 T->>A: Acquire and send
 A-->>T: 503
 T->>T: Record failure, check alternatives and wait with jitter
 T->>T: Admit B, close A body and release A
 T->>B: Clone request and change origin
 B-->>T: 200 headers
 T-->>P: Return live response body
 P-->>C: Stream one final response
 P->>T: EOF or Close frees B
```

ReverseProxy rewrites the path once, strips client-supplied forwarding metadata and sets forwarding headers from the connection. Authentication removes X-API-Key and the proxy strips it defensively. A clone gets a fresh URL and Host for each attempt. Direct uses a one-element round robin. Weighted selection adds only eligible weights and subtracts their sum from the winner. Unavailable nodes lose accumulated credit. Already tried nodes sit out the current selection.

A **retry** is an additional application attempt. **Exponential backoff** doubles the delay ceiling for each retry, up to the configured maximum. **Full jitter** randomly picks from zero through that ceiling so many callers are less likely to wake together. With defaults the two ceilings are 100 and 200 ms. The timer listens for cancellation. No distinct candidate or insufficient time for the chosen delay ends retries. If the candidate disappears during backoff the prior response is still available. Once another attempt starts, the old body has been closed without an unbounded drain. This can sacrifice connection reuse on the discarded response.

Only bodyless GET and HEAD with no upgrade or streaming body qualify. Each configured origin is tried at most once. A single origin cannot get an application retry. Go's HTTP transport may transparently retry a stale pooled connection on replayable requests. The application counter measures RoundTrip calls, not TCP transmissions.

| Outcome | Circuit effect | Application retry | Client result if final |
|---|---|---|---|
| HTTP 500 | Failure | No | Upstream 500 |
| HTTP 502, 503, 504 | Failure | Eligible | Original status, headers and body |
| Other HTTP including 400, 401, 403, 404, 429 | Reset failures or pass probe | No | Original response |
| Refused, reset, unexpected EOF before headers | Failure | Eligible | 502 |
| Network or attempt timeout | Failure | Eligible within budget | 504 |
| Certificate verification, invalid request or unclassified protocol error | Neutral | No | 502 |
| Incoming cancellation | Neutral before headers | No | Stop work |
| No active, healthy, available candidate | Neutral | No | 503 before first attempt |
| Bad credential, denied permission, exhausted bucket | No upstream attempt | No | 401, 403, 429 with Retry-After on 429 |
| Auth store or limiter unavailable | No upstream attempt | No | 503 |

Gateway dependency and proxy errors use JSON with an `error` field. A real upstream response can have any content type. Once informational headers have been forwarded retries are suppressed. A body read failure after final headers ends the stream and releases capacity. No replacement response or retrospective breaker adjustment is possible here.

## Timeouts and reload

The total clock starts inside RoundTrip after middleware. Selection, dial, TLS, request upload, headers and backoff consume that clock. Each attempt receives the smaller of its route timeout and the remaining budget. The shared transport uses a 1 s dial limit, 2 s TLS handshake limit, 1 s Expect-Continue wait and 90 s idle timeout with 256 idle connections overall and 100 per host. The cancelable attempt timer enforces the default 2 s header limit, allowing routes to raise it without a second fixed transport cap. Successful headers stop the timer. Parent cancellation still reaches body reads. Long streams may hold slots indefinitely while connected.

| routes column | Default | Allowed inclusive |
|---|---:|---:|
| `max_retries` | 2 | 0–5 |
| `retry_base_delay_ms` | 100 | 1–10000 |
| `retry_max_delay_ms` | 1000 | 1–30000 |
| `attempt_timeout_ms` | 2000 | 1–120000 |
| `total_timeout_ms` | 6000 | 1–300000 |
| `failure_threshold` | 5 | 1–1000 |
| `success_threshold` | 2 | 1–100 |
| `open_timeout_ms` | 15000 | 100–600000 |
| `max_concurrent_requests` | 100 | 1–10000 |

Base delay must fit the maximum and attempt timeout must fit the total. PostgreSQL and Go both validate these rules. The migration sets orders to zero retries. Other defaults permit three total attempts.

Every CONFIG_REFRESH_INTERVAL (default 10s) the manager compares the complete snapshot, including policy. Failed loads or validation retain the last published router. A plan-only update reuses the pool. A policy-only update reuses the selector and live backend state. Weight or membership changes rebuild scheduling while preserving health and circuit state for matching targets. The builder cancels and joins obsolete workers before starting replacements.

Requests already using an older snapshot retain its routing, attempt limits and timeouts. Disabling takes effect for new snapshots. Shared gates apply updated capacity immediately and evaluate outcomes using current thresholds. Lowering capacity lets existing streams drain. Cooldown uses the existing opening time. Threshold changes are evaluated on subsequent results. A weak reference keyed by route ID and exact origin lets a reactivated backend share an outstanding permit without keeping obsolete gates alive forever. Changing the target creates a separate gate. Breakers and capacity are local to one process and reset at restart. Multiple replicas multiply possible concurrency. Redis quotas remain shared. Health checks are sequential within each pool and a slow health endpoint can delay the next check.

## Windows PowerShell walkthrough

Use a local test database with existing clients, keys and permissions. Keep .env private. Do not rerun seed for an existing installation. Run from the repository root with PostgreSQL and Redis running.

```powershell
go run ./cmd/migrate up
go run ./cmd/migrate version
# Expect version 3 dirty=false

# One terminal per process
go run ./cmd/user-service -port=8081
go run ./cmd/user-service -port=8082
go run ./cmd/user-service -port=8083
go run ./cmd/order-service
go run ./cmd/gateway -port=8080 -redis=localhost:6379
```

In a client terminal, enter a development premium key privately. The curl config goes through stdin to avoid putting the key on the command line. Avoid verbose curl, shell transcripts, source files and screenshots. Use only trusted local services.

```powershell
$secret = Read-Host 'Development API key' -AsSecureString
$key = [Net.NetworkCredential]::new('', $secret).Password
if ($key -notmatch '^nx_[0-9a-fA-F]{64}$') { throw 'Check the key format' }
function Invoke-NexusGet([string]$Path) {
  'header = "X-API-Key: ' + $key + '"' | curl.exe -sS -i --config - "http://localhost:8080$Path"
}
Invoke-NexusGet '/api/users/42?q=1'
Invoke-NexusGet '/api/orders/42'
curl.exe -i http://localhost:8080/api/users/42
```

Expect 200 from both with a premium key and 401 without a key. A free key gets 403 on orders. A 429 means wait for token refill before continuing.

### Isolated demo route

Use only a disposable local installation. These commands assume the README container and database names and a fresh unused route name. The SQL helper waits for the default refresh and initial checks. Adjust the wait for a custom refresh interval. Only run the creation block once. It adds a separate authenticated route with its own bucket and two loopback backends. Both mock endpoints keep /health responsive.

```powershell
# Two additional terminals
go run ./cmd/user-service -port=8181 -fail-status=503
go run ./cmd/user-service -port=8182

# In the client terminal
function Invoke-LabSql([string]$Sql) {
  $Sql | docker exec -i nexus-postgres psql -X -v ON_ERROR_STOP=1 -U nexus -d nexus
  if ($LASTEXITCODE -ne 0) { throw 'SQL failed' }
  Start-Sleep -Seconds 12
}
Invoke-LabSql @'
WITH added AS (
 INSERT INTO routes(name,method,path_pattern,strip_prefix,permission_id,algorithm)
 SELECT 'day7lab','GET','/lab/users/{id}','/lab',id,'round_robin'
 FROM permissions WHERE name='users:read'
 RETURNING id
)
INSERT INTO backends(route_id,url,weight)
SELECT added.id,v.url,1 FROM added CROSS JOIN
(VALUES ('http://localhost:8181'),('http://localhost:8182')) v(url)
ORDER BY v.url;
'@
$path = '/lab/users/42'
Invoke-NexusGet $path
curl.exe -i http://localhost:8181/health
```

Expect 200 from 8182 after 8181 returns 503. Look for `event=upstream_failure`, `reason=transient_status` and `event=retry attempt=2` with a randomized backoff. The separate health request returns 200. Failure and retry logs are sampled per route, saturation and unavailable logs are limited to once per five seconds per gate or route. State transitions always log.

### Opening and recovery

Stop only the 8181 mock with Ctrl+C and restart it with a 500. Keep 8182 running. Use the following commands in their indicated terminals.

```powershell
# Mock terminal
go run ./cmd/user-service -port=8181 -fail-status=500

# Client terminal
Invoke-LabSql "UPDATE routes SET failure_threshold=2, open_timeout_ms=30000 WHERE name='day7lab'"
Invoke-LabSql "UPDATE backends SET active=false WHERE url='http://localhost:8182' AND route_id=(SELECT id FROM routes WHERE name='day7lab')"
1..3 | ForEach-Object { Invoke-NexusGet $path }
```

The earlier 503 counts toward the streak. Expect one or two upstream 500 responses followed by gateway 503. Look for `event=circuit_transition previous_state=CLOSED new_state=OPEN`. Passing /health does not close the circuit.

```powershell
# Replace the 8181 mock with a normal instance
go run ./cmd/user-service -port=8181

# Client terminal
Start-Sleep -Seconds 31
1..3 | ForEach-Object { Invoke-NexusGet $path }
```

Expect two 200 probes and a normal 200. Logs show OPEN to HALF_OPEN and then HALF_OPEN to CLOSED. Recovery needs incoming traffic.

### Timeout, capacity and policy changes

```powershell
# Replace 8181 again
go run ./cmd/user-service -port=8181 -delay=5s

# Client terminal
Invoke-LabSql "UPDATE routes SET max_retries=0, max_concurrent_requests=1, attempt_timeout_ms=2000, total_timeout_ms=6000, failure_threshold=10 WHERE name='day7lab'"
Invoke-NexusGet $path
```

Expect a JSON 504 in about two seconds with `reason=timeout`. The mock abandons its delay on cancellation. With only one backend, start two requests before either can finish.

```powershell
$client = [System.Net.Http.HttpClient]::new()
try {
  $client.DefaultRequestHeaders.Add('X-API-Key', $key)
  $a = $client.GetAsync("http://localhost:8080$path")
  $b = $client.GetAsync("http://localhost:8080$path")
  [int]$a.Result.StatusCode
  [int]$b.Result.StatusCode
} finally { $client.Dispose() }
```

Expect one 504 and one fast 503 in either order, with `event=saturated` and `event=unavailable`. In Windows PowerShell 5.1 load System.Net.Http first with `Add-Type -AssemblyName System.Net.Http` if necessary.

```powershell
Invoke-LabSql "UPDATE routes SET max_retries=2, retry_base_delay_ms=50, retry_max_delay_ms=500 WHERE name='day7lab'"
Invoke-LabSql "UPDATE backends SET active=true WHERE route_id=(SELECT id FROM routes WHERE name='day7lab')"
Invoke-NexusGet $path
# Disable retries explicitly
Invoke-LabSql "UPDATE routes SET max_retries=0 WHERE name='day7lab'"
1..2 | ForEach-Object { Invoke-NexusGet $path }
# Retire only the demo route and forget the in-memory key
Invoke-LabSql "UPDATE routes SET active=false WHERE name='day7lab'"
Remove-Variable key,secret,client
```

With retries enabled expect 200 from 8182, potentially after the slow attempt. With retries disabled expect one 504 and one 200. Policy updates produce `event=policy_reload`. Stop both demo mocks with Ctrl+C. The inactive demo records remain in the test database.

## Automated checks

```powershell
go fmt ./...
go mod tidy
go build ./...
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
go test -cover -count=1 ./...
go test -v ./cmd/gateway -run TestFailoverChargesOnce
go test -v ./internal/proxy -run TestRecoveryOverHTTP
```

Race detection requires CGO and a compatible Windows C compiler. The default tests use temporary HTTP servers, injected transports, a fake clock and Go synctest. For integration tests supply POSTGRES_TEST_URL pointing to a distinct disposable database ending in _test and REDIS_TEST_ADDR pointing to isolated Redis in the shell. The PostgreSQL test creates and removes its own schema. The normal .env loader does not set these test variables. Never use your development database for fixture cleanup.

## Interview practice

1. **Where does a retry happen?** Inside transport.RoundTrip, before ReverseProxy receives a final response. The middleware chain runs once.
2. **Why count 500 without retrying?** A repeated application bug can indicate an unhealthy backend. Repeating the same input immediately may only add load.
3. **Why does a 404 reset the streak?** The backend answered normally. The policy measures a consecutive run of selected server failures.
4. **What happens to a late success?** Record compares the permit generation with the current generation. A mismatch leaves circuit state unchanged.
5. **Why separate Record and Release?** Headers tell us the status. A stream still occupies a backend slot until it ends.
6. **How is a canceled probe handled?** Release records Neutral if no result was recorded, clearing the reservation without crediting a success.
7. **How can a healthy instance be unavailable?** Its business endpoint may fail despite /health returning 200, or every slot may be occupied.
8. **Why inspect before acquiring?** Weighted selection must compare every candidate without taking every available probe.
9. **What stops a retry loop?** The attempted set, retry count, total budget, cancellation and replay rules all bound the work.
10. **Why jitter?** Random delay spreads simultaneous retries across the backoff window.
11. **Why avoid a deferred cancel in RoundTrip?** It would cancel the returned stream while the reverse proxy was reading it.
12. **How do you prevent a second quota charge?** Register wraps one handler with one rate limit check. TestFailoverChargesOnce verifies three upstream calls against one token decision.
13. **What if the limit drops below current usage?** Existing permits drain normally and new admissions fail until usage is below the new cap.
14. **How do reloads avoid resetting state?** The manager compares snapshots, the builder reuses compatible runtimes and the gate registry protects outstanding permits during reactivation.
15. **What changes with three gateway replicas?** Three independent breakers can disagree and a capacity of 100 can allow 300 simultaneous requests for that route and origin. Redis still coordinates tokens across replicas.

Before Day 8, study context cancellation, Go memory visibility, HTTP connection reuse, idempotency, retry amplification, latency percentiles and how per-process limits interact with distributed quotas.
