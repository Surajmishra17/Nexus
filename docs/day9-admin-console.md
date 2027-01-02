# Day 9 · Nexus Console

The data plane accepts public requests. The control plane changes the policy those requests follow. They share PostgreSQL and configuration validation. The public gateway never mounts the admin router.

## High-level design

~~~mermaid
flowchart LR
  Browser -->|HTTP-only cookie| Next[Next.js 3000]
  Next -->|Bearer over loopback| Admin[Go management 9091]
  Admin -->|transactions| DB[(PostgreSQL)]
  Admin -->|fixed queries| Prom[Prometheus 9090]
  Grafana[Grafana 3001] --> Prom
  Prom -->|scrape| Metrics[Gateway metrics 2112]
  Client -->|X-API-Key| Gateway[Go gateway 8080]
  Gateway --> Metrics
  Gateway -->|credential lookup and snapshot| DB
  Gateway -->|atomic token bucket| Redis[(Redis 6379)]
  Gateway -->|health checks and selected requests| Services[Users 8081–83 and Orders 8084]
  Bootstrap[Local bootstrap] --> DB
~~~

## Low-level design

~~~mermaid
sequenceDiagram
  actor Operator
  participant N as Next route
  participant A as admin.server
  participant P as PostgreSQL
  participant G as config.Manager
  participant M as Prometheus
  Operator->>N: Login with email and password
  N->>A: Origin and CSRF header
  A->>P: Lock active administrator and verify bcrypt
  A->>P: Insert token digest and login audit, commit
  A-->>N: Random bearer
  N-->>Operator: Set HttpOnly cookie
  Operator->>N: PATCH route with saved version
  N->>A: Allowlisted path, bearer and JSON
  A->>P: Check session and role, serialize writers
  A->>P: Read safe projection and update matching version
  A->>P: Read proposed snapshot including disabled resources
  alt Conflict, invalid snapshot or audit failure
    A->>P: Rollback
    A-->>N: Safe error
  else Valid
    A->>P: Append audit and commit
    A-->>N: Saved row with incremented version
    G->>P: Repeatable read with latest configuration audit ID
    G->>G: Validate, build, atomically publish
    M->>G: Scrape applied revision and failure flag
    N->>A: Overview and metrics
    A->>M: Compare observed revisions with saved ID
  end
~~~

## Forgotten administrator password

From a trusted interactive PowerShell terminal in the repository root, run `go run ./cmd/admin-bootstrap -reset-password`. This uses the configured database account. Protect access to DATABASE_URL because database write access grants recovery authority. For a single active administrator the terminal shows the email automatically. With multiple accounts enter the desired email. Verify the address and type the new password twice, or press Ctrl+C to cancel. Recovery ignores ADMIN_PASSWORD, revokes that account's sessions and records a local recovery event in the same transaction. No gateway keys change.

## Storage

~~~mermaid
erDiagram
  administrators ||--o{ admin_sessions : owns
  administrators o|--o{ audit_logs : performed
  plans ||--o{ clients : covers
  clients ||--o{ api_keys : owns
  plans ||--o{ plan_permissions : grants
  permissions ||--o{ plan_permissions : assigned
  permissions ||--o{ routes : protects
  routes ||--o{ backends : balances
~~~

Migration 4 adds normalized unique emails, display name, role, active flag, bcrypt hash and login/password timestamps. Sessions contain a unique token digest, owner, creation, expiry and revocation. Deleting an account cascades sessions and nulls the audit actor. Audit retains action, type, ID, request ID, time and explicit safe JSON projections. Clients, plans, keys, routes and backends gain bigint versions. Existing key expiry and revocation columns stay in use. Legacy keys get the name **Legacy key** and every key has a safe **key-ID** identifier.

Apply with the commands below. Back up before downgrading. Stop all Day 9 processes and restore the previous binaries first. Only on a disposable database at clean version 4, `go run ./cmd/migrate down-one` removes console accounts, sessions, audit history, key names and edit versions. Business records and key hashes survive. Restore a tested backup instead when those console records matter. Never force a dirty migration.

## Windows setup

Use separate PowerShell tabs at D:\Nexus. Use Go 1.27.5+, Node 22.13+ or a compatible newer release, PostgreSQL and Redis. Docker commands below are for missing services only. Start existing containers with `docker start nexus-postgres nexus-redis` if those are their names. Preserve existing .env files. npm.cmd avoids PowerShell blocking npm.ps1.

~~~powershell
Set-Location D:\Nexus
go mod download
npm.cmd ci --prefix dashboard
# New local services only
$env:POSTGRES_PASSWORD = [Net.NetworkCredential]::new('',(Read-Host 'PostgreSQL password' -AsSecureString)).Password
docker run --name nexus-postgres -d -p 127.0.0.1:5432:5432 -e POSTGRES_USER=nexus -e POSTGRES_DB=nexus -e POSTGRES_PASSWORD -v nexus-pgdata:/var/lib/postgresql/data postgres:16
$env:DATABASE_URL = "postgres://nexus:$([Uri]::EscapeDataString($env:POSTGRES_PASSWORD))@127.0.0.1:5432/nexus?sslmode=disable"
Remove-Item Env:POSTGRES_PASSWORD
docker run --name nexus-redis -d -p 127.0.0.1:6379:6379 redis:7-alpine
~~~

Wait for PostgreSQL. Supply DATABASE_URL in every Go terminal via the existing root .env or a process variable. The shell wins. Use a private local development database. For restricted gateway accounts include SELECT on audit_logs(id,resource_type) for the revision query. Keep bootstrap credentials out of both .env files.

~~~powershell
go run ./cmd/migrate up
go run ./cmd/migrate version
# Expect version 4 dirty=false
$env:ADMIN_EMAIL = Read-Host 'Admin email'
$env:ADMIN_NAME = Read-Host 'Display name'
$env:ADMIN_ROLE = 'admin'
go run ./cmd/admin-bootstrap
# Type a unique 12–72 byte password and press Enter. No dots appear.
# Check the table and whether an active administrator exists without creating one.
go run ./cmd/admin-bootstrap -check
~~~

For automation inject ADMIN_PASSWORD from a secret manager into only the bootstrap process. Never pass it as an argument. Remove it afterward. Use ADMIN_ROLE=viewer and a different email for read access. Duplicate email fails. For recovery use trusted local database access to deactivate the lost account and revoke its sessions in one transaction, then bootstrap a replacement under a new email. Keep the original row for attribution. There is no public registration or password reset.

~~~sql
BEGIN;
UPDATE administrators SET active=false, updated_at=now() WHERE email='replace-with-lost-account@example.org';
UPDATE admin_sessions SET revoked_at=now() WHERE administrator_id IN
 (SELECT id FROM administrators WHERE email='replace-with-lost-account@example.org') AND revoked_at IS NULL;
COMMIT;
~~~

Run each foreground service separately. Use a trusted machine for the existing public servers.

~~~powershell
go run ./cmd/user-service -port 8081
go run ./cmd/user-service -port 8082
go run ./cmd/user-service -port 8083
go run ./cmd/order-service
go run ./cmd/gateway -port 8080 -redis localhost:6379
# Optional monitoring in another tab
$env:GRAFANA_ADMIN_PASSWORD = [Net.NetworkCredential]::new('',(Read-Host 'Grafana password' -AsSecureString)).Password
docker compose -f deployments/monitoring/compose.yaml up -d
# Two more tabs
go run ./cmd/admin-api
npm.cmd run dev --prefix dashboard
~~~

Open [localhost login](http://localhost:3000/login) with the bootstrap identity. To stop foreground processes press Ctrl+C. Do not remove containers or volumes.

| Setting | Consumer and default |
|---|---|
| DATABASE_URL | Required for Go processes using the database |
| ADMIN_EMAIL, ADMIN_NAME, ADMIN_ROLE, ADMIN_PASSWORD | Bootstrap process only. Role defaults to admin. Password defaults to hidden prompt |
| ADMIN_ADDR | Go management listener 127.0.0.1:9091 |
| ADMIN_UPSTREAM_PORTS | Go management approved service ports 8081,8082,8083,8084. Only approve trusted service ports |
| PROMETHEUS_URL | Management server http://127.0.0.1:9090 |
| CONSOLE_ORIGIN | Exact origin on both Next and Go, http://localhost:3000 without trailing slash |
| CONFIG_REFRESH_INTERVAL, METRICS_ENABLED, METRICS_ADDR | Gateway 10s, true, 127.0.0.1:2112 |
| ADMIN_API | Next server http://127.0.0.1:9091 |
| GRAFANA_URL, CONSOLE_ENV | Next link and visible label, http://127.0.0.1:3001/d/nexus-overview and Local |

Next reads dashboard/.env.local. Keep service credentials server-only. Production cookies require HTTPS. Keep the Go listener private and secure transport if separating hosts. Use local development mode for HTTP.

## Walkthrough

| Page | Exercise |
|---|---|
| /login, / | Sign in, check active clients, target availability, traffic, latency, statuses and recent activity |
| /plans | Compare capacity and tokens/second. Add permission, then select grants with Ctrl or Cmd. Save the full grant set |
| /clients, /clients/[id] | Create a client on free, search by name, open the name link and check users:read |
| /api-keys | Generate for that client, copy once and acknowledge. The client detail page also supports generation |
| /routes, /routes/[id] | Inspect GET /api/users/{id}. For a new route choose a unique path, matching prefix and permission. Start disabled, add upstream, then enable |
| /backends | Filter users and edit one weight. Preview the enabled share, save and inspect applied status. Disable before permanent removal |
| /resilience | Select users and edit the resilience policy. Compare saved values, reset, change a threshold and save |
| /monitoring | Change range, scope to a route, inspect retries and backend signals, toggle live refresh, open Grafana |
| /audit-logs | Search the client ID, filter on update and inspect snapshots. Dates use UTC |
| /settings | Set theme, polling interval or change password. Password change signs out all sessions |

~~~powershell
$secure = Read-Host 'Paste generated key' -AsSecureString
$key = [Net.NetworkCredential]::new('', $secure).Password
$headers = @{ 'X-API-Key' = $key }
Invoke-WebRequest http://localhost:8080/api/users/42 -Headers $headers -UseBasicParsing
# Edit weight in /backends and wait for refresh plus scrape.
(Invoke-WebRequest http://127.0.0.1:2112/metrics -UseBasicParsing).Content -split "`n" | Select-String '^nexus_(backend_weight|config_applied_revision|config_refresh_failed)'
Invoke-RestMethod 'http://127.0.0.1:9090/api/v1/query?query=up'
# Revoke in /api-keys and repeat. Expect HTTP 401.
Invoke-WebRequest http://localhost:8080/api/users/42 -Headers $headers -UseBasicParsing
Remove-Variable headers,key,secure
~~~

Rotation immediately revokes only the selected credential and retains its expiration. A lost response cannot be recovered. Inspect audit and key metadata before deliberately creating another key. Clear the clipboard after saving securely. Disable a client and verify protected requests fail. Test stale edits by opening two forms at the same version, saving one, then saving the other. Reload the latest version and reapply changes manually.

## Packages and security

* cmd/admin-api uses the shared pgx pool and a separate bounded HTTP server. cmd/admin-bootstrap creates accounts locally.
* internal/admin/router.go handles routing, body bounds, deadlines, error envelopes, request IDs, transaction ownership and role checks. auth.go implements bcrypt cost 12, generic login failures, active account validation, rotation and revocation. The process-wide limiter admits 20 attempts per minute with constant memory. It can throttle legitimate users sharing a service.
* repository.go defines allowed projections and mutable columns. SQL identifiers come from fixed lists, while data travels as parameters. An advisory transaction lock serializes console writers across processes. The version predicate rejects stale writes. Business mutation, permission replacement and audit append commit together. Read-only viewer accounts can manage their own password and sign out.
* dashboard/app/server.ts and api/[...path]/route.ts isolate the bearer. The route handler checks the exact origin, JSON and custom CSRF header on mutations, forwards only allowlisted paths, strips login credentials from responses and sets a host-only Strict HttpOnly cookie for eight hours. Secure is enabled in production. Go checks mutation headers again and accepts a bearer, never ambient browser cookies. There is no cross-origin API grant. A session uses two random Go rand.Text values and only the digest is stored. Session rows are retained until database maintenance.
* dashboard/app/[[...page]]/page.tsx checks identity on the server. console.tsx owns navigation, settings and the QueryClient. data.ts groups query keys by resource. resources.tsx renders TanStack tables and scoped detail lists. forms.tsx handles React Hook Form, Zod checks and transient secrets. monitor.tsx renders Recharts. style.css provides theme tokens and breakpoints. URL parameters carry filters. Theme, sidebar and polling preferences use local storage. Writes use direct requests without automatic retry. Monitoring polls every 10 seconds on overview or 15/30/60 seconds in monitoring. Audit polls every 30 seconds. Background polling follows TanStack visibility defaults.

## Management API reference

Use the paths below under /admin/v1 in Go or /api in Next. Go takes Authorization Bearer on every operation except login. Browser clients use only the Next cookie. Writes require the configured Origin, X-Nexus-CSRF set to 1 and Content-Type application/json with a JSON object up to 32 KiB. All successes are wrapped in `{"data":...}`. Lists contain items and total. Errors use `{"error":{"code":"...","message":"..."}}`. Go returns X-Request-ID and no-store. Expect 201 on creation, 200 otherwise including delete with null data. Handle malformed JSON 400, invalid session 401, policy 403, missing 404, unsupported method 405, conflicts 409, validation 422, login limit 429 and unavailable 503. Next also rejects oversized bodies with 413.

| Method and path | Payload or result |
|---|---|
| POST /auth/login | email, password. Next consumes the internal bearer and returns true |
| GET /auth/me | id, name, email, role |
| POST /auth/logout | {} revokes current session |
| POST /auth/change-password | current, password. Revokes all sessions |
| GET /overview | Active client count and latest saved configuration audit ID |
| GET /metrics/overview | Combined gateway status, traffic, latency, backend, resilience, security and infrastructure panels |
| GET /clients and /clients/{id} | Includes plan, grants and key count |
| POST /clients, PATCH /clients/{id} | name, plan_id, active. Omit active for default true. Change status through PATCH |
| GET /api-keys and /api-keys/{id} | Metadata only, active reflects credential expiry and revocation independently of client status |
| POST /api-keys | client_id, name, optional expires_at as future RFC3339. Returns key once and metadata |
| POST /api-keys/{id}/rotate or /revoke | version. Rotation returns replacement once. Revocation returns metadata |
| GET /permissions and /permissions/{id}, POST /permissions | Read permissions or create by name |
| GET /plans and /plans/{id}, POST /plans, PATCH or DELETE /plans/{id} | name, capacity, refill_rate, optional permissions array of numeric IDs. Empty array removes grants |
| GET /routes and /routes/{id}, POST /routes, PATCH or DELETE /routes/{id} | name, method, path_pattern, strip_prefix, permission_id, algorithm, active. PATCH also edits policy fields below |
| GET /backends and /backends/{id}, POST /backends, PATCH or DELETE /backends/{id} | route_id, url, weight, active |
| GET /audit-logs and /audit-logs/{id} | Read-only history with sanitized_old_value and sanitized_new_value |

PATCH bodies include version plus changed fields. DELETE takes version only. An example initial edit is `{"version":1,"weight":4}`. Listings accept page from 1, size from 1 to 100 (default 20), q, sort=id or sort=name where supported, default descending ID. Exact filters include active, plan_id, route_id, client_id, method, administrator_id, action, resource_type and resource_id. Audit from and to use YYYY-MM-DD inclusive UTC dates.

## Runtime rules

* PostgreSQL client, key and grant changes affect the next credential lookup. Bucket policy and routing refresh on the configured interval. The existing Redis script and per-client scope stay intact. Headers use the capacity chosen with the limiter. Plan capacity is 1–1,000,000 and refill is 0.000001–1,000,000 tokens/second. Names are checked case insensitively by the console. A referenced plan cannot be deleted.
* The shared validator checks ServeMux conflicts, methods, reserved endpoints, prefixes, route names, loopback origins and policies before commit. Console validation includes disabled definitions, so remove obsolete conflicts before reuse. Choose direct for at most one configured backend, round_robin for equal turns or weighted_round_robin for smooth weights of 1–10,000. A disabled instance leaves the active snapshot and health checks cannot re-enable it. Routes with no available targets cannot serve traffic.
* Route PATCH fields are max_retries (0–5), retry_base_delay_ms (1–10000), retry_max_delay_ms (1–30000), attempt_timeout_ms (1–120000), total_timeout_ms (1–300000), failure_threshold (1–1000), success_threshold (1–100), open_timeout_ms (100–600000), max_concurrent_requests (1–10000). Base delay must fit maximum backoff. One attempt must fit the whole budget. The gateway retains its safe retry eligibility rules. Breakers and concurrency limits are per backend and per process.
* Go metrics.go sends fixed PromQL to query and query_range, with range=15m, 1h, 6h, 24h or 7d and optional route and backend labels. Example backend label http-local-8081 identifies http://localhost:8081. Filters apply only to relevant series. At most six requests run concurrently per call with a five-second context, 200 series per query and approximately 120 time steps. Rate is calculated before summation. Quantiles aggregate histogram buckets by le. Attempts count upstream work separately. Prometheus increase extrapolates, so window counts may be fractional. Each breaker gauge is categorical (0 closed, 1 open, 2 half-open). A missing sample displays a dash. Monitoring outages leave configuration available.
* The gateway reads the maximum audit ID for route, backend and plan writes inside its repeatable-read snapshot. Successful publication exports nexus_config_applied_revision. Failed refresh exposes nexus_config_refresh_failed and retains the old handler. Compare with saved after a scrape. The observed set is limited to configured Prometheus targets. Direct SQL edits bypass console version and audit tracking. The revision does not certify unmonitored gateways.

## Checks and troubleshooting

~~~powershell
# Only use a separate empty database ending in _test.
$env:POSTGRES_TEST_URL = Read-Host 'Dedicated PostgreSQL test URL'
# Optional real dependencies, only if installed
$env:REDIS_TEST_ADDR = 'localhost:6379'
$env:NEXUS_PROMETHEUS_EXE = (Get-Command prometheus.exe).Source
$env:CONSOLE_TEST_PROMETHEUS = 'http://127.0.0.1:9090'
go fmt ./...
go mod tidy
go build ./...
go vet ./...
go test ./...
go test -race ./...
go test -cover ./...
go test '-coverpkg=./internal/admin' ./tests -run TestConsole
Set-Location dashboard
npm.cmd run lint
npm.cmd run typecheck
npm.cmd run build
$env:BROWSER_CHANNEL = 'msedge'
npm.cmd test
~~~

For browser integration, point a dedicated Go management server at a **disposable** migrated database with admin and viewer fixtures. Set dashboard ADMIN_API to that server before launching Next. The browser suite reuses localhost:3000 if available, so stop any dashboard connected to your development database first. Browser tests create clients and credentials. Use separate isolated accounts with the same temporary test password for this suite only. No test records should be created in a real development database.

~~~powershell
$env:E2E_FIXTURE = '1'
$env:E2E_EMAIL = Read-Host 'Fixture admin email'
$env:E2E_VIEWER = Read-Host 'Fixture viewer email'
$env:E2E_PASSWORD = [Net.NetworkCredential]::new('',(Read-Host 'Fixture password' -AsSecureString)).Password
# Set E2E_PROM only when test traffic is present. Leave unset to assert outage behavior.
$env:E2E_PROM = '1'
$env:E2E_SHOTS = '1'
npm.cmd test
Remove-Item Env:E2E_PASSWORD
~~~

| Symptom | Check |
|---|---|
| PostgreSQL startup or bootstrap fails | Host, database, URL-escaped password, permissions, version 4, email uniqueness, 12–72 password bytes and a real terminal |
| Cookie missing, login loop or 403 | Use localhost consistently, match both origins including port, check clock and active account, clear stale cookies and use HTTPS for production |
| Management API unavailable | Check ADMIN_API in Next, ADMIN_ADDR in Go and database readiness. Restart after environment changes |
| Prometheus unavailable | Verify PROMETHEUS_URL, listener, /-/ready and /targets. See [Day 8](day8-observability.md) for Docker loopback access |
| Empty panels | Generate traffic, wait for two scrapes, clear filters and check metric labels. A route without attempts has no latency series |
| Port already used | Inspect `Get-NetTCPConnection -State Listen`. Change both sides of affected links including CONSOLE_ORIGIN |
| npm.ps1 blocked | Run npm.cmd directly. No policy change is needed |

## Limits and next steps

The process-wide login limiter is appropriate for a small local deployment. Multiple replicas need a shared limiter. A coarse database lock makes validation deterministic but limits write throughput. The BFF has a restricted CSP for framing, objects, forms and base URLs. A hardened network deployment should add nonce-based script enforcement, session retention cleanup, durable audit export and private transport. Console monitoring uses client query deduplication and bounded parallel requests, without a shared cross-user cache. Large audit lists use offset pagination. Dropdowns fetch all option pages. Only the API performs full policy validation. The implementation uses combined routes for status, resilience and monitoring. No separate OpenAPI file is generated.

## Twenty interview questions

1. **Why a separate executable?** The public mux stays free of administrative operations and the control listener binds to loopback independently.
2. **Why a BFF?** Next can authenticate the browser using an HttpOnly cookie and keep the internal bearer and service URLs out of browser JavaScript.
3. **Why bcrypt for passwords?** Cost 12 makes guesses expensive for human secrets. Random keys already have high entropy and support fast digest lookup.
4. **How does logout take effect?** Go timestamps the session revocation. The next lookup rejects the digest even if somebody retained a cookie.
5. **What prevents CSRF?** The server requires an exact origin, JSON and a custom header. The Strict cookie adds another browser boundary.
6. **Can a viewer bypass a disabled button?** Go reads the role from PostgreSQL inside the operation and denies configuration writes.
7. **Why an advisory lock alongside versions?** A version detects an outdated form. A transaction lock serializes changes whose validity depends on other rows.
8. **What if audit insertion fails?** The transaction rolls back. TestConsole forces that failure and checks the client is unchanged.
9. **What if rotation fails halfway?** Both revocation and insertion roll back. After commit the old credential fails immediately.
10. **How do you verify key secrecy?** Check the digest with the existing PostgresStore and assert neither credential nor digest appears in lists and audit responses.
11. **Why validate disabled definitions?** A dormant backend can otherwise conceal a bad destination or incompatible route that fails when enabled.
12. **Why can a saved plan appear delayed?** Credentials are checked on each request, while the limiter is rebuilt from a periodic snapshot.
13. **How do you know what was applied?** Compare the saved audit ID against every scraped gateway revision and check refresh failure flags.
14. **How does the gateway avoid partial refresh?** A repeatable read supplies one snapshot, and the manager publishes the handler atomically only after validation and build.
15. **Do configured weights guarantee traffic share?** No. Health, open breakers, saturation and retries affect observed backend attempts.
16. **Why aggregate buckets before p95?** A combined histogram preserves request volume. Averaging per-instance quantiles loses distribution information.
17. **Why keep breaker states separate?** States are categories. Averaging closed and half-open would falsely suggest open.
18. **How does the frontend handle 409?** The editor preserves values and offers an explicit reload. It never retries a stale write automatically.
19. **What limits monitoring cost?** Fixed templates, bounded ranges, validated labels, response caps, concurrency limits, timeouts and visibility-aware polling.
20. **What would you improve at scale?** Index search paths based on measured query plans, replace deep offsets with cursors and split global coordination where invariants allow.

Before Day 10 study PostgreSQL isolation, lock contention, idempotency after lost responses, cookie threat models, PromQL counter resets, and controlled rollout of configuration revisions.

Suggested commit message — `feat(console): add audited Go management API and Next.js gateway dashboard`

## Verification and previews

The starting repository had no dashboard files or administrator identity store. Migration 1 already handled key expiration and revocation. The old PostgreSQL test and README expected migration 3. The gateway already tied rate-limit headers to the selected limiter, so that path was preserved.

The local run used an isolated PostgreSQL cluster, separate test schemas and checksum-verified Prometheus 3.5.0. TestConsole measured 77.6% of internal/admin statements using cross-package coverage. The public handler received repeated /health requests through an isolated Go test harness. The charts show the resulting Prometheus samples. This run did not exercise a Redis-backed proxy, Grafana UI or a full Docker stack. Missing backend observations are intentional in these previews.

Edge exercised five Playwright cases, including viewer restrictions and one-time key dismissal. The walkthrough checked document overflow at 1440, 1280, 768 and 390 pixels. The UI conflict test intercepted a 409 while the Go integration test produced an actual stale version. Browser screenshots were reviewed for selected pages at representative widths. Production build and strict type checking passed. ESLint reported one React Compiler compatibility warning for TanStack Table's useReactTable hook.

[Desktop overview](day9-previews/overview1440.png) · [Laptop routes](day9-previews/routes1280.png) · [Tablet clients](day9-previews/clients768.png) · [Tablet policy](day9-previews/resilience768.png) · [Mobile login](day9-previews/login390.png) · [Mobile monitoring](day9-previews/monitoring390.png)

## File inventory

New files by directory, excluding generated caches

~~~text
cmd/admin-api/main.go
cmd/admin-bootstrap/main.go
cmd/admin-bootstrap/main_test.go
cmd/admin-bootstrap/recovery.go
dashboard/.env.example
dashboard/AGENTS.md
dashboard/app/[[...page]]/page.tsx
dashboard/app/api/[...path]/route.ts
dashboard/app/console.tsx
dashboard/app/data.ts
dashboard/app/forms.tsx
dashboard/app/layout.tsx
dashboard/app/monitor.tsx
dashboard/app/resources.tsx
dashboard/app/server.ts
dashboard/app/style.css
dashboard/eslint.config.mjs
dashboard/next.config.mjs
dashboard/package-lock.json
dashboard/package.json
dashboard/playwright.config.ts
dashboard/postcss.config.mjs
dashboard/tests/console.spec.ts
dashboard/tests/roles.spec.ts
dashboard/tsconfig.json
docs/day9-admin-console.md
docs/day9-previews/clients768.png
docs/day9-previews/login390.png
docs/day9-previews/monitoring390.png
docs/day9-previews/overview1440.png
docs/day9-previews/resilience768.png
docs/day9-previews/routes1280.png
internal/admin/auth.go
internal/admin/metrics.go
internal/admin/metrics_test.go
internal/admin/repository.go
internal/admin/router.go
migrations/000004_console.down.sql
migrations/000004_console.up.sql
tests/admin_test.go
~~~

Updated files

~~~text
.env.example
.gitignore
README.md
go.mod
go.sum
internal/config/config_test.go
internal/config/env.go
internal/config/manager.go
internal/config/models.go
internal/config/repository.go
internal/observability/metrics.go
tests/postgres_test.go
~~~
