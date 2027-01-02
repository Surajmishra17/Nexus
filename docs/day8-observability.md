# Day 8 · Observing Nexus

Start with a simple question during a demo. If a user receives a 200, did the first backend succeed? Compare the HTTP status, attempts by backend and successful recoveries. A 503 followed by a 200 produces one client request, two attempts, one retry and one recovery. Authentication and Redis run once.

## Architecture

```mermaid
flowchart LR
  Client --> API["Gateway :8080 · request ID and HTTP metrics"]
  API --> Mux["Atomic route snapshot"]
  Mux --> Auth["Authentication and authorization"]
  Auth --> PG[(PostgreSQL)]
  Auth --> Limit["Rate limit"]
  Limit --> Redis[(Redis Lua)]
  Limit --> LB["Health and weighted selection"]
  LB --> Gate["Circuit and bulkhead"]
  Gate --> Proxy["Transport and header timeout"]
  Proxy --> Services["User and order services"]
  Proxy -->|safe retry| LB
  Checks["Active probes"] --> Services
  PG --> Refresh["Configuration refresh"]
  Refresh --> Mux
  API --> Logs["slog JSON on stdout"]
  API -.-> Registry
  Auth -.-> Registry
  Limit -.-> Registry
  Gate -.-> Registry
  Proxy -.-> Registry
  Checks -.-> Registry
  Refresh -.-> Registry
  Registry["Per-process registry"] --> Private["Private GET /metrics :2112"]
  Prom["Prometheus :9090"] -->|pull every 5s| Private
  Prom --> Rules["Local alerts every 5s"]
  Grafana["Grafana :3001"] -->|PromQL| Prom
```

The gateway serves business traffic without either monitoring container. It binds both sockets before serving. A configured socket conflict fails startup explicitly. Ctrl+C gives the listeners a shared ten-second shutdown budget. The metrics server has its own mux and read, write and idle deadlines. A scrape bypasses the gateway middleware, authentication, token buckets and proxy entirely.

### Instrumentation boundaries

- **Registry.** Each process builds one custom registry in `internal/observability/metrics.go`. It explicitly registers Go, process, database, HTTP and dynamic collectors. The manager and router receive the same metrics instance. The router publishes an immutable list of collectors through an atomic pointer after building the new pools. Scrapes read a list without keeping a reload lock.
- **Lifetime.** A route keeps counters across policy and weight edits. Backend counters follow the existing breaker identity of route ID plus configured origin. Labels use the validated route name and an alias such as `http-local-8081` derived from scheme, loopback family and port. The configuration model has no backend ID field. Renaming a route changes its labels. Disabled entries are absent from the active snapshot. Health starts at zero until the first successful probe. A route with no enabled targets still exports zero eligible backends.
- **Retirement.** Retired handlers can finish writing to their old collectors. They cannot insert them into the live list. An ongoing scrape may still see its previous snapshot. Reactivating a still-live identity reuses its breaker and permits, including any outstanding body. Counters can reset after retirement and garbage collection or restart. Prometheus keeps historical samples until retention expires. Gauge reads and router publication can straddle a refresh.
- **HTTP.** One outer handler in `http.go` wraps the manager. The route binding sets the logical name before authentication. Public endpoints use fixed patterns, misses and method failures use `unmatched`, and arbitrary methods become `OTHER`. A configured route literally named unmatched becomes `route:unmatched`. The httpsnoop wrapper preserves optional writer interfaces, streaming and ResponseController. Informational responses do not replace the final status. A handler without a final write defaults to 200. A disconnect before headers may therefore appear as 200. Bytes exclude headers and hijacked connection traffic.
- **Logs.** Each incoming request gets a new 128-bit random hex ID regardless of incoming headers. Context carries it through middleware, and proxy rewrite restores it after hop-by-hop header removal. The same X-Request-ID goes to the caller and each retry. JSON request records include time, level, event, request_id, route, method, status, duration_ms and response_bytes. Use warn to suppress successful access logs. Circuit changes, health changes, configuration and rate-limited retry logs provide context. No headers, bodies, raw request targets, SQL, client identifiers or raw driver errors are needed for this correlation.
- **Storage.** The gateway measures a client lookup and the complete repeatable-read configuration transaction. A missing row is a completed SQL operation and an authentication failure. SQL already filters expired, disabled and revoked keys together. The pgxpool gauges read Stat without issuing queries. Redis instrumentation times the complete token bucket script call, including an internal script reload. Startup pings and migration commands are outside these timings.
- **Resilience.** An attempt starts only after admission and a positive remaining budget. Header time includes connection setup and ends on headers or error. The HTTP timer continues through body copying. A permit remains busy until EOF, close or cancellation. A weighted scan can reject multiple saturated candidates even if another serves the request. Eligibility includes health, capacity, cooldown and probe ownership. After cooldown an OPEN breaker can admit one probe. Only real admission changes it to HALF_OPEN. Reading the gauge never reserves it. A client cancellation is distinct from an upstream timeout. An upstream HTTP 504 is a transient response, separate from a local timer expiring.

## Windows walkthrough

Use PowerShell at the repository root with Go 1.27.5, Docker Desktop using Linux containers and Compose v2. Keep local services on a trusted machine. Existing API and backend servers bind all interfaces. Do not publish monitoring ports on an external interface.

### Settings

| Setting | Default or requirement |
|---|---|
| DATABASE_URL | Required PostgreSQL URL for the gateway, migrations and seed |
| CONFIG_REFRESH_INTERVAL | 10s, positive Go duration |
| METRICS_ENABLED | true. Override with -metrics-enabled=false to disable the listener |
| METRICS_ADDR | 127.0.0.1:2112. Override with -metrics-addr |
| LOG_LEVEL | info. Also debug, warn or error |
| NEXUS_FREE_KEY_HASH and NEXUS_PREMIUM_KEY_HASH | Only for seeding a fresh installation |
| GRAFANA_ADMIN_USER | admin, only used on first Grafana volume initialization |
| GRAFANA_ADMIN_PASSWORD | Required by Compose. Supply privately |
| NEXUS_FREE_KEY | Optional raw demo key for the smoke script. Otherwise it prompts |
| POSTGRES_TEST_URL and REDIS_TEST_ADDR | Optional isolated integration test services |
| NEXUS_PROMETHEUS_EXE | Optional absolute path to a trusted native Prometheus binary for Go tests |

The gateway loads its settings from the shell before the root .env defaults. Compose has its own example in deployments/monitoring. Keep real values out of tracked files. Compose environment secrets can be inspected by users with Docker access. Use a local demo password. Never paste resolved Compose output into an issue.

### Services and gateway

For an existing installation, start stopped containers with `docker start nexus-postgres nexus-redis` and keep your existing DATABASE_URL and credentials. On a fresh installation only, run the following.

```powershell
go mod download
$secret = Read-Host 'PostgreSQL password' -AsSecureString
$env:POSTGRES_PASSWORD = [Net.NetworkCredential]::new('', $secret).Password
docker run --name nexus-postgres -d -p 127.0.0.1:5432:5432 -e POSTGRES_USER=nexus -e POSTGRES_DB=nexus -e POSTGRES_PASSWORD -v nexus-pgdata:/var/lib/postgresql/data postgres:16
$env:DATABASE_URL = "postgres://nexus:$([Uri]::EscapeDataString($env:POSTGRES_PASSWORD))@127.0.0.1:5432/nexus?sslmode=disable"
Remove-Item Env:POSTGRES_PASSWORD
docker run --name nexus-redis -d -p 127.0.0.1:6379:6379 redis:7-alpine
docker exec nexus-postgres pg_isready -U nexus -d nexus
docker exec nexus-redis redis-cli ping
```

Once PostgreSQL is ready, check the schema. Day 8 needs no additional migrations. Apply existing pending migrations only on the intended development database. Expect version 3 and dirty=false.

```powershell
go run ./cmd/migrate up
go run ./cmd/migrate version
```

For a fresh store follow the [README key generation and seed block](../README.md#3-generate-two-keys-and-start-the-gateway) through `go run ./cmd/seed`. Keep the generated credentials private. Skip its gateway launch line if using the command below. Start each service in a separate terminal.

```powershell
go run ./cmd/user-service -port 8081
go run ./cmd/user-service -port 8082
go run ./cmd/user-service -port 8083
go run ./cmd/order-service
```

In the configured gateway terminal run the following.

```powershell
$env:METRICS_ENABLED = 'true'
$env:METRICS_ADDR = '127.0.0.1:2112'
$env:LOG_LEVEL = 'info'
go run ./cmd/gateway -port 8080 -redis localhost:6379
```

### Monitoring

Prometheus v3.5.0 and Grafana 12.1.1 use separate persistent volumes. Only Prometheus stores the seven-day sample history. Grafana reads its provisioning YAML and dashboard JSON at startup. Grafana connects to http://prometheus:9090 using UID nexus-prom. Host access uses loopback ports 9090 and 3001.

```powershell
(Invoke-WebRequest -UseBasicParsing http://127.0.0.1:2112/metrics).Content | Select-String 'nexus_config_active_routes' -AllMatches | ForEach-Object { $_.Matches.Value }
$compose = 'deployments/monitoring/compose.yaml'
$env:GRAFANA_ADMIN_USER = 'admin'
$env:GRAFANA_ADMIN_PASSWORD = [Net.NetworkCredential]::new('', (Read-Host 'Grafana password' -AsSecureString)).Password
docker compose -f $compose config --quiet
docker compose -f $compose up -d
docker compose -f $compose ps
Invoke-RestMethod http://127.0.0.1:9090/-/ready
(Invoke-RestMethod http://127.0.0.1:9090/api/v1/targets).data.activeTargets | Select-Object scrapeUrl,health,lastError
(Invoke-RestMethod 'http://127.0.0.1:9090/api/v1/query?query=nexus_config_active_routes').data.result
Invoke-RestMethod http://127.0.0.1:3001/api/health
```

Check [Targets](http://127.0.0.1:9090/targets) after two scrapes. The job nexus-gateway should be UP. Docker Desktop resolves host.docker.internal to the host. Some configurations cannot reach a loopback-only socket. Prefer a dedicated host adapter reachable only from Docker with a firewall allowing the Docker network alone. If necessary on an isolated development machine, **first restrict inbound TCP 2112 and 2113 to Docker using Windows Firewall**, then restart with `go run ./cmd/gateway -port 8080 -metrics-addr 0.0.0.0:2112`. This listens on all interfaces. Anyone who can reach it can read operational data without authentication. Restore loopback after the demo.

Sign in at [Grafana](http://127.0.0.1:3001) with the local credentials. Open **Dashboards → Nexus → [Nexus — API Gateway Overview](http://127.0.0.1:3001/d/nexus-overview)**. Check Connections → Data sources → Nexus Prometheus. No manual import is needed.

```powershell
# In the credential terminal, or omit this line for a masked prompt
$env:NEXUS_FREE_KEY = $free.Key
.\scripts\monitoring-smoke-test.ps1 -GatewayUrl http://127.0.0.1:8080 -Requests 16
Remove-Item Env:NEXUS_FREE_KEY -ErrorAction SilentlyContinue
(Invoke-RestMethod http://127.0.0.1:9090/api/v1/alerts).data.alerts
```

Expect an invalid demonstration credential to yield 401, a free order request to yield 403 and authorized users traffic to yield 200. The free bucket holds ten and refills two tokens per second. A sufficiently fast burst produces 429. Wait for two more scrapes and repeat once to make changes visible. Check [Rules](http://127.0.0.1:9090/rules) and [Alerts](http://127.0.0.1:9090/alerts). No external notifications are configured.

### Two gateways and shutdown

Keep the first gateway running. In another configured terminal start `go run ./cmd/gateway -port 8090 -metrics-addr 127.0.0.1:2113`. Apply the same Docker reachability checks to 2113. Uncomment the second target in deployments/monitoring/prometheus/prometheus.yml. Restart Prometheus and inspect the instance selector. Both gateways share Redis buckets but maintain individual circuits and pools.

```powershell
docker compose -f $compose restart prometheus
.\scripts\monitoring-smoke-test.ps1 -GatewayUrl http://127.0.0.1:8090
# After the demo, comment the optional target again
docker compose -f $compose stop
Remove-Item Env:GRAFANA_ADMIN_PASSWORD
```

Stop foreground processes with Ctrl+C. The stop command preserves containers and volumes.

### Demonstrate failures

Use local demo services only. Stop 8081 with Ctrl+C. Observe the next health check and the remaining 2:1 traffic split. Restart 8081 in one of these modes at a time. The mock health endpoint stays responsive while business requests fail.

```powershell
go run ./cmd/user-service -port 8081 -fail-status 503
# Or after Ctrl+C
go run ./cmd/user-service -port 8081 -delay 5s
# Or use a non-retryable response to see client failures
go run ./cmd/user-service -port 8081 -fail-status 500
```

In the credential terminal generate requests while the mock runs.

```powershell
.\scripts\monitoring-smoke-test.ps1 -Requests 16
```

Compare client 5xx with backend attempts, timeout and recovery panels. Under default users policy five consecutive failures on that backend open the circuit. Stop the faulty instance and restart normally. Wait for health and cooldown, then send traffic so real probes can close the gate.

```powershell
# Service terminal
go run ./cmd/user-service -port 8081
# Client terminal
Start-Sleep -Seconds 16
.\scripts\monitoring-smoke-test.ps1 -Requests 12
```

Two successful probes are required by default. Use transition counters if HALF_OPEN passes between scrapes. The [Day 7 guide](day7-resilience.md) includes an isolated demo route for testing custom thresholds.

## Dashboard tour

The provisioned dashboard has 58 panels across seven rows, defaults to 15 minutes and refreshes every five seconds. Select one or more gateway instances, then a route and backend. All includes public and unmatched traffic. Filters apply only where the metric has that label. Global auth, pool and runtime data cannot be attributed to a route. Instance gauges stay separate where fleet sums would duplicate configuration.

| Row | How to read it |
|---|---|
| Gateway overview | Check scrape reachability, request volume, final errors, P95/P99, busy requests, eligibility, open circuits and throttling. |
| Traffic and latency | Compare routes and HTTP classes. A stable median with rising P99 means the slowest clients are getting worse. |
| Backend health and load balancing | Compare weight with attempt counts. Inspect probe failures, eligibility, active requests and time to headers. |
| Circuit breakers and resilience | Read individual state timelines, transitions, reasons for retries, recoveries, timeouts and capacity. Green means CLOSED, red OPEN and yellow HALF_OPEN. |
| Authentication and rate limiting | Separate credential errors from permission refusals, token exhaustion and limiter failures. |
| Database and infrastructure | Compare store P95, pool usage and refresh age. Unchanged refreshes also reset the age. |
| Go runtime | Watch goroutines, heap, resident memory, CPU per core, garbage collections and uptime. |

## Metrics reference

C denotes a counter that grows until reset. Use rate for per-second throughput and increase for estimated changes over a range. G denotes a gauge that can rise and fall. H denotes a classic histogram with cumulative _bucket series, _sum and _count. Durations use seconds from 100 microseconds through ten seconds plus an infinite bucket. Response size uses powers of four starting at 64 bytes. P50 is the median. P95 and P99 estimate the thresholds below which 95% and 99% of observations fall. Bucket width limits precision.

| Metric | Type | Labels | Unit and meaning |
|---|---|---|---|
| `nexus_http_requests_total` | C | method,route,status | Final HTTP responses |
| `nexus_http_request_duration_seconds` | H | method,route | Seconds through handler return |
| `nexus_http_requests_in_flight` | G | — | Concurrent handlers |
| `nexus_http_response_size_bytes` | H | route | Body bytes accepted by writer |
| `nexus_auth_attempts_total` | C | result | Credential checks |
| `nexus_auth_duration_seconds` | H | — | Seconds per check |
| `nexus_authorization_denied_total` | C | route | Permission refusals |
| `nexus_rate_limit_decisions_total` | C | route,result | Limiter decisions |
| `nexus_rate_limit_duration_seconds` | H | — | Seconds per decision |
| `nexus_redis_operations_total` | C | operation,result | Logical script calls |
| `nexus_redis_operation_duration_seconds` | H | operation | Seconds per script call |
| `nexus_backend_attempts_total` | C | route,backend,result | Actual upstream attempts |
| `nexus_backend_duration_seconds` | H | route,backend | Seconds to headers or error |
| `nexus_backend_healthy` | G | route,backend | Last probe passed (0/1) |
| `nexus_backend_weight` | G | route,backend | Configured relative weight |
| `nexus_backend_available` | G | route,backend | Eligible for admission (0/1) |
| `nexus_route_available_backends` | G | route | Eligible target count including zero |
| `nexus_backend_in_flight` | G | route,backend | Occupied permits |
| `nexus_health_checks_total` | C | route,backend,result | Completed probes |
| `nexus_circuit_breaker_state` | G | route,backend | Closed 0, open 1, half-open 2 |
| `nexus_circuit_breaker_transitions_total` | C | route,backend,from,to | State changes |
| `nexus_retries_total` | C | route,reason | Additional attempts |
| `nexus_retry_successes_total` | C | route | Recovered requests with 2xx or 3xx headers |
| `nexus_upstream_timeouts_total` | C | route,backend | Timed-out attempts |
| `nexus_bulkhead_rejections_total` | C | route,backend | Capacity refusals during selection or acquisition |
| `nexus_bulkhead_capacity` | G | route,backend | Maximum permits |
| `nexus_postgres_operations_total` | C | operation,result | Logical database operations |
| `nexus_postgres_operation_duration_seconds` | H | operation | Seconds per operation |
| `nexus_postgres_pool_acquired_connections` | G | — | Checked-out connections |
| `nexus_postgres_pool_idle_connections` | G | — | Idle connections |
| `nexus_postgres_pool_total_connections` | G | — | Total pool connections |
| `nexus_postgres_pool_max_connections` | G | — | Pool connection limit |
| `nexus_config_reload_total` | C | result | Refresh outcomes |
| `nexus_config_last_success_timestamp_seconds` | G | — | Last successful check in Unix seconds |
| `nexus_config_refresh_interval_seconds` | G | — | Poll interval in seconds |
| `nexus_config_active_routes` | G | — | Enabled routes |
| `nexus_config_active_backends` | G | — | Enabled targets on enabled routes |

Prometheus adds job and instance. The official collectors supply platform-dependent families. Dashboard runtime inputs are `go_goroutines` (gauge, count), `go_memstats_heap_alloc_bytes` and `process_resident_memory_bytes` (gauges, bytes), `process_cpu_seconds_total` (counter, CPU seconds), `go_gc_duration_seconds_count` (summary count, collections) and `process_start_time_seconds` (gauge, Unix seconds). These need no application labels. Prometheus itself generates `up` (0/1).

| Label | Values |
|---|---|
| method, status | GET, HEAD, POST, PUT, DELETE, PATCH, OPTIONS or OTHER and numeric status |
| auth result | success, missing, invalid, inactive or store_error. The PostgreSQL query groups inactive and expired with invalid |
| decision result | allowed, rejected, error |
| operation and result | token_bucket, find_client or refresh_configuration with success or error |
| backend result | response, transient_status, server_error, timeout, network, canceled, tls or protocol_or_request |
| health result | healthy or unhealthy |
| retry reason | transient_status, network or timeout |
| from and to | CLOSED, OPEN, HALF_OPEN |
| reload result | success, unchanged, invalid or error |

Each distinct label combination adds a series. Histograms multiply that cost by the number of buckets. Keep route names stable and review configuration churn. No keys, hashes, raw paths, query strings, addresses, errors, client IDs or request IDs are dimensions.

## PromQL examples

Use the expression browser at http://127.0.0.1:9090. These assume one Nexus scrape job. The dashboard additionally scopes the job and selected dimensions. Rates need at least two samples. A newly observed error can already be in the first sample. No denominator produces no error percentage.

| Question | PromQL |
|---|---|
| Is each scraper reaching Nexus? | `up{job="nexus-gateway"}` |
| How many requests per second by route? | `sum by(route)(rate(nexus_http_requests_total[1m]))` |
| How many responses by status in 15 minutes? | `sum by(status)(increase(nexus_http_requests_total[15m]))` |
| What percentage ended in a 5xx when busy? | `100 * (sum(rate(nexus_http_requests_total{status=~"5.."}[5m])) or vector(0)) / (sum(rate(nexus_http_requests_total[5m])) > 0)` |
| What is fleet P95? | `histogram_quantile(0.95,sum by(le)(rate(nexus_http_request_duration_seconds_bucket[5m])))` |
| Which routes have slow tails? | `histogram_quantile(0.99,sum by(le,route)(rate(nexus_http_request_duration_seconds_bucket[5m])))` |
| Where did attempts land? | `sum by(route,backend)(increase(nexus_backend_attempts_total[15m]))` |
| Which backend has high median header latency? | `histogram_quantile(0.50,sum by(le,route,backend)(rate(nexus_backend_duration_seconds_bucket[5m])))` |
| Which routes lack capacity or healthy targets? | `nexus_route_available_backends == 0` |
| Which circuits are open? | `nexus_circuit_breaker_state == 1` |
| How many retries by cause? | `sum by(reason)(increase(nexus_retries_total[15m]))` |
| How many requests recovered? | `sum by(route)(increase(nexus_retry_successes_total[15m]))` |
| Which upstream timed out? | `increase(nexus_upstream_timeouts_total[15m])` |
| What percentage of slots are occupied? | `100 * nexus_backend_in_flight / nexus_bulkhead_capacity` |
| How many invalid credentials? | `sum(increase(nexus_auth_attempts_total{result="invalid"}[15m]))` |
| How many local rejections by route? | `sum by(route)(increase(nexus_rate_limit_decisions_total{result="rejected"}[15m]))` |
| How slow is Redis at P95? | `histogram_quantile(0.95,sum by(le)(rate(nexus_redis_operation_duration_seconds_bucket[5m])))` |
| How full is each Postgres pool? | `100 * nexus_postgres_pool_acquired_connections / nexus_postgres_pool_max_connections` |
| How old is the last good check? | `time() - nexus_config_last_success_timestamp_seconds` |
| Is heap growing? | `go_memstats_heap_alloc_bytes{job="nexus-gateway"}` |

## Alerts and troubleshooting

Rules evaluate every five seconds. Target loss for one minute is critical. The 5xx and latency alerts require at least one request per second per instance over two minutes. A 5xx share over 5% for two minutes is critical. P95 above 500 ms for three minutes warns. Unhealthy backends and open circuits warn after one minute. Zero eligible targets on an enabled route is critical after 30 seconds, including empty pools. Capacity at 90% or five refusals in a rolling minute warns after 30 seconds. Pool use above 85% for five minutes warns. Three Redis errors per minute sustained for a minute are critical. A refresh age over three intervals for 15 seconds warns. Tune thresholds for real workloads.

| Symptom | Check |
|---|---|
| Target DOWN | Read lastError in Targets. Verify METRICS_ENABLED, the port, the host scrape and firewall. Container localhost points at the container itself. |
| Port conflict | Use `Get-NetTCPConnection -State Listen -LocalPort 2112`. Assign a free metrics address and update the target. Avoid stopping unrelated processes. |
| Grafana No Data | Generate traffic after the first scrape, wait two scrapes, select All, expand the time range and check Prometheus directly. A five-second scrape needs a rate window of at least 20 seconds. |
| Data source unavailable | Check both containers share the Compose network. The provisioned URL must use the service name prometheus and port 9090. |
| Missing dashboard | Inspect `docker compose -f $compose logs grafana`, the read-only mounts and UID nexus-prom. Validate JSON and restart Grafana after provisioning changes. |
| Admin password ignored | A persistent Grafana volume retains the original account. Use its existing password or the supported local recovery process. |
| Duplicate collector error | Initialize once per process. Tests should call New for a fresh registry. Never register collectors in Refresh. |
| Missing Windows process data | Inspect the actual scrape for process_* support. Go runtime panels remain useful when process samples are missing. |
| Script blocked | Check `Get-ExecutionPolicy -List`. Follow your machine's signing policy or use the README interactive requests. |

## Reproduce validation

```powershell
go fmt ./...
go mod tidy
go build ./...
go vet ./...
go test ./internal/observability
go test ./...
go test -race ./...
go test -cover ./...
Get-Content -Raw -Encoding UTF8 deployments/monitoring/grafana/dashboards/nexus-overview.json | ConvertFrom-Json | Select-Object title,uid
docker compose -f $compose config --quiet
Push-Location deployments/monitoring/prometheus
promtool check config prometheus.yml
promtool check rules alerts.yml
promtool test rules rules.test.yml
Pop-Location
# Optional with a trusted local Prometheus installation
$env:NEXUS_PROMETHEUS_EXE = (Get-Command prometheus.exe).Source
go test -count=1 -v ./tests -run TestPrometheus
```

The optional test launches an isolated native Prometheus on loopback with temporary storage, scrapes the instrumented public handler, verifies UP and positive request rates, and executes dashboard expressions after variable substitution. It does not render Grafana. Use a separate _test database for the [Postgres suite](day6-postgresql.md#automated-checks). The distributed limiter tests need an isolated Redis address. Race detection on Windows needs CGO and a compatible compiler.

## Interview practice

1. **Why put the HTTP observer outside the manager?** It sees every handler exit, including 401, 403, 404, 405 and 429, even when the proxy never runs.
2. **Why bind a route inside the mux?** Only the matched handler knows the validated logical route. A request to /api/users/42 increments the users series without creating a series for 42.
3. **How do you avoid double charging retries?** Authentication and rate limiting run before ReverseProxy. Only the transport loops over distinct upstreams.
4. **How does the retry counter differ from a retry log?** The log announces backoff. The counter increments after another permit and positive time budget exist. Cancellation during backoff adds no attempt.
5. **How can latency be high with fast backends?** The outer timer includes database lookup, Redis, backoff, earlier attempts and body streaming. Backend duration stops at headers or error.
6. **Why keep the permit after headers?** A slow response still consumes resources. The held body releases once on EOF, close or cancellation.
7. **How can OPEN coexist with availability?** Once cooldown expires, a probe may be admitted. State changes only when a request actually reserves it.
8. **Can a scrape change circuit behavior?** Observe reads the guarded snapshot and readiness predicate without calling Acquire, advancing state or logging saturation.
9. **What happens during a failed refresh?** Validation or query failure increments the appropriate outcome. The old snapshot stays available and the successful check timestamp ages.
10. **What prevents stale series from returning?** Scrapes enumerate only the published collector slice. A stale handler owns a reference to a retired group, without a way to republish it.
11. **How would you prove weighted selection?** Compare attempt increases across healthy users backends during sustained traffic. Expect approximately 5:2:1 if all remain eligible and retries are rare.
12. **Why aggregate buckets before computing P95?** Combining counts preserves the relative traffic volume of each gateway. Averaging percentiles discards that information.
13. **How do you correlate a failure without identifying the client?** Search JSON records by the server-generated request ID from the response. Never put that unbounded ID on a time series.
14. **Does UP guarantee readiness?** It proves a scrape succeeded. A healthy scrape can coexist with exhausted Redis, unavailable targets or stale configuration.
15. **Why can a short burst show fewer events than expected?** Prometheus needs two observations of a counter to estimate change. The first sample of a newly created label may already include the burst. Compare raw totals and logs too.

## Before Day 9

Study Prometheus lookback and counter resets, histogram interpolation, service-level indicators and objectives, authorization boundaries for management operations, auditing configuration changes, optimistic concurrency and safe rollback. Practice explaining one healthy request, a recovered retry and a total backend outage without relying on the dashboard alone.

## Day 8 delivery record

The baseline was clean and the existing Go tests passed. The repository already had the Day 7 circuit, retry, timeout, bulkhead and health logic. The original backend model only carried URL and weight. The original rate limiter logged raw driver errors and the gateway lacked a dedicated monitoring deployment. Day 8 leaves the database schema and Redis script unchanged.

### Changed repository structure

The tree lists every new and modified file. Unchanged files are omitted.

```text
.env.example  [modified]
README.md  [modified]
cmd/
  gateway/
    main.go  [modified]
    routes_test.go  [modified]
deployments/
  monitoring/
    .env.example  [new]
    compose.yaml  [new]
    grafana/
      dashboards/
        nexus-overview.json  [new]
      provisioning/
        dashboards/
          dashboards.yml  [new]
        datasources/
          prometheus.yml  [new]
    prometheus/
      alerts.yml  [new]
      prometheus.yml  [new]
      rules.test.yml  [new]
docs/
  day6-postgresql.md  [modified]
  day8-observability.md  [new]
go.mod  [modified]
go.sum  [modified]
internal/
  auth/
    postgres.go  [modified]
  config/
    config_test.go  [modified]
    env.go  [modified]
    manager.go  [modified]
  loadbalancer/
    health.go  [modified]
    roundrobin.go  [modified]
    weighted.go  [modified]
  middleware/
    auth.go  [modified]
    ratelimit.go  [modified]
  observability/
    http.go  [new]
    http_test.go  [new]
    metrics.go  [new]
  proxy/
    metrics_test.go  [new]
    proxy.go  [modified]
    transport.go  [modified]
    transport_test.go  [modified]
  ratelimiter/
    tokenbucket.go  [modified]
  resilience/
    circuitbreaker.go  [modified]
  router/
    router.go  [modified]
    router_test.go  [modified]
scripts/
  monitoring-smoke-test.ps1  [new]
tests/
  monitoring_test.go  [new]
  prometheus_test.go  [new]
```

### Validation on Windows

| Check | Result |
|---|---|
| Go 1.27.5 | Formatting, tidy, build, vet, targeted tests, full tests, race and coverage passed for enabled tests |
| Statement coverage | Observability 89.1%, router 88.3%, middleware 83.7%, resilience 82.6%, proxy 80.6%, load balancer 75.3%, config 71.0%, auth 23.3%, store 12.3%, command packages, migrations and rate limiter 0%. Go reports coverage per package and skips external suites unless configured |
| Promtool 3.5.0 | Configuration, 10 alerts, rule timing fixture, 65 substituted dashboard expressions and 20 guide queries validated |
| Native Prometheus 3.5.0 | Temporary loopback target UP. All 65 queries executed and 31 returned samples under public health traffic. This used an isolated one-second scrape configuration |
| Compose v2.39.4 | Standalone config --quiet passed. Docker Desktop was unavailable. Container startup, Docker host reachability, live Grafana provisioning and visual inspection remain unverified |
| PostgreSQL and Redis | Integration tests skipped without POSTGRES_TEST_URL and REDIS_TEST_ADDR. No live store-backed gateway demo was run |
| PowerShell | Parser accepted the smoke script. Local execution policy blocked running it. The policy was left unchanged |

Suggested commit message is `feat(observability): instrument Nexus and provision Prometheus and Grafana monitoring`.
