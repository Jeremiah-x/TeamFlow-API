# TeamFlow API

Multi-tenant project and task management backend built with Go, Chi v5, PostgreSQL 17, `pgx/v5`, Redis 7, Asynq, Resend, and Goose migrations.

## Architecture

TeamFlow runs as two independently deployable Go executables sharing PostgreSQL (source of truth) and Redis (cache, Asynq queues, distributed rate limiting):

```text
HTTP Client
   │
   ▼
TeamFlow API (cmd/api)
   ├─ Rate Limiting Middleware (Redis atomic Lua counters)
   ├─ Authentication Middleware (JWT) & Organization RBAC
   ├─ Handlers -> Services -> Repositories -> PostgreSQL
   ├─ Cache-Aside Reads & Post-Commit Invalidation -> Redis
   └─ Transactional Outbox (outbox_events) ──────────┐
                                                       ▼
TeamFlow Worker (cmd/worker)                  Outbox Publisher
   ├─ Polls outbox_events (FOR UPDATE SKIP LOCKED) ────┘
   ├─ Polls task_reminders (24h due-date scheduler)
   └─ Asynq Server (queues: critical, default, low)
         ├─ notification:process -> PostgreSQL notifications
         ├─ invitation:send      -> Resend API (HTML/text)
         ├─ task:due_reminder    -> Resend API + notifications
         └─ email:send           -> Resend API (password reset / transactional email)
```

### Package Layout

- `cmd/api`: HTTP API entrypoint, dependency injection, Redis client/cache/rate-limiter wiring, and graceful shutdown.
- `cmd/worker`: Background worker entrypoint running the transactional outbox publisher, due-date reminder scheduler, and Asynq task server.
- `internal/config`: Environment variable loading and validation (`PORT`, `DATABASE_URL`, `JWT_SECRET`, Redis, cache TTLs, Resend, internal ops, rate limits).
- `internal/database`: `pgxpool` connection setup, PostgreSQL error helpers, and `TxManager` (with savepoint nesting).
- `internal/cache`: Tenant-scoped cache abstraction (`org:{id}:details`, `org:{id}:project:{id}`, `org:{id}:member:{user_id}:role`) with fail-open reads and post-commit invalidation.
- `internal/ratelimit`: Atomic Lua Redis rate-limiter (`rate_limit:auth:{ip}`, `rate_limit:password_reset:{ip}`, `rate_limit:user:{user_id}`, `rate_limit:invitation:{user_id}`).
- `internal/jobs` & `internal/jobs/handlers`: Asynq client/server configuration, exponential backoff (`ExponentialRetryDelayFunc`), permanent vs. temporary error classification, structured safe observability logging, and `Inspector` wrapper.
- `internal/outbox`: Multi-instance safe `FOR UPDATE SKIP LOCKED` outbox publisher and stale-lock recovery.
- `internal/reminder`: Database-backed due-date reminder scheduler (24 hours before `tasks.due_date`).
- `internal/email`: `Provider` abstraction, Resend REST adapter with `Idempotency-Key` support, and embedded HTML templates (`invitation.html`, `reminder.html`, `password_reset.html`).
- `internal/auth`, `internal/middleware`, `internal/repository`, `internal/service`, `internal/handler`, `internal/server`: Core domain HTTP and PostgreSQL layers.
- `migrations`: Goose SQL migrations with `Up` and `Down` definitions.
- `api/openapi.yaml`: OpenAPI 3.1 specification covering all HTTP endpoints.

## Prerequisites

- Go 1.26+
- PostgreSQL 17 and Redis 7 (or Docker Compose)
- [Goose](https://github.com/pressly/goose) CLI for running migrations

## Environment Variables

Copy `.env.example` to `.env` and adjust as needed:

| Variable | Required | Default | Description |
|---|---|---|---|
| `PORT` | No | `8080` | HTTP server listen port |
| `APP_ENV` | No | `development` | Environment (`development` or `production`) |
| `DATABASE_URL` | Yes | — | PostgreSQL connection string |
| `JWT_SECRET` | Yes in `production` | dev fallback in non-production | HMAC-SHA256 signing secret for access tokens |
| `REDIS_ADDR` | No | `localhost:6379` | Redis host:port |
| `REDIS_PASSWORD` | No | `""` | Redis password |
| `REDIS_DB` | No | `0` | Redis logical DB index |
| `CACHE_ORG_TTL` | No | `5m` | Organization details cache TTL |
| `CACHE_PROJECT_TTL` | No | `2m` | Project details cache TTL |
| `CACHE_ROLE_TTL` | No | `1m` | Organization member role cache TTL |
| `WORKER_CONCURRENCY` | No | `10` | Asynq concurrent worker count |
| `RESEND_API_KEY` | For live email | `""` | Resend API key used by the worker |
| `EMAIL_FROM` | No | `onboarding@resend.dev` | Sender email address |
| `APP_BASE_URL` | No | `http://localhost:3000` | Frontend base URL for invitation and password-reset links |
| `INTERNAL_ADMIN_TOKEN` | No | `""` | Bearer secret enabling `/internal/jobs/...` (empty disables routes) |
| `RATE_LIMIT_AUTH_PER_MIN` | No | `5` | Unauthenticated `/auth/*` requests/minute per IP (fail-closed) |
| `RATE_LIMIT_USER_PER_MIN` | No | `120` | Authenticated API requests/minute per user (fail-open) |
| `RATE_LIMIT_INVITATION_PER_HOUR` | No | `10` | Invitation creations/hour per user across orgs (fail-closed) |
| `RATE_LIMIT_PASSWORD_RESET_PER_HOUR` | No | `5` | Password reset requests/hour per IP (fail-closed) |
| `RATE_LIMIT_TRUSTED_PROXIES` | No | `""` | Comma-separated trusted proxy IPs/CIDRs for forwarding headers |

## Local Development Setup

1. **Start PostgreSQL (`5433`) and Redis (`6379`)**:

   ```bash
   docker compose up -d postgres redis
   ```

   *(Optional: start the full containerized stack including `api` and `worker` with `docker compose up --build`.)*

2. **Apply database migrations**:

   ```bash
   export DATABASE_URL="postgres://teamflow:teamflow_dev_password@localhost:5433/teamflow?sslmode=disable"
   goose -dir migrations postgres "$DATABASE_URL" up
   ```

   Inspect status or roll back:

   ```bash
   goose -dir migrations postgres "$DATABASE_URL" status
   goose -dir migrations postgres "$DATABASE_URL" down
   ```

3. **Run the HTTP API and background worker in separate terminals**:

   ```bash
   # Terminal 1 — HTTP API
   DATABASE_URL="$DATABASE_URL" go run ./cmd/api

   # Terminal 2 — Background Worker (outbox publisher, reminder scheduler, Asynq consumer)
   DATABASE_URL="$DATABASE_URL" go run ./cmd/worker
   ```

## Running Tests

Ensure PostgreSQL (`127.0.0.1:5433`) and Redis (`127.0.0.1:6379`) are running for repository, cache, Asynq, outbox, and rate-limiter integration tests:

```bash
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
```

## Rate Limiting & Reliability Policies

- **Distributed counters**: Enforced via Redis Lua scripts returning `X-RateLimit-Limit`, `X-RateLimit-Remaining`, `X-RateLimit-Reset`, and `Retry-After` on HTTP `429`.
- **Redis failure modes**: Security-sensitive endpoints (`/auth/*`, `/auth/forgot-password`, `POST .../invitations`) **fail closed** (`503`) if Redis is unavailable, whereas read caching and general authenticated user API traffic (`UserAPIRateLimit`) **fail open** with structured error logging.
- **Trusted proxies**: `X-Forwarded-For` / `X-Real-IP` are ignored unless `RemoteAddr` matches `RATE_LIMIT_TRUSTED_PROXIES`.

## API Overview

Full request/response schemas, headers, and status codes are documented in [`api/openapi.yaml`](api/openapi.yaml).

- **Health & diagnostics**: `GET /health` (reports PostgreSQL and Redis status), `GET /hello`, `GET /slow`
- **Authentication & profile**:
  - `POST /auth/register`, `POST /auth/login`, `POST /auth/refresh`, `POST /auth/logout`
  - `POST /auth/forgot-password`, `POST /auth/reset-password`
  - `GET /profile`, `PUT /profile`, `PUT /profile/password`
- **Organizations & memberships**:
  - `POST /organizations`, `GET /organizations`
  - `GET/PUT/DELETE /organizations/{organization_id}`
  - `GET /organizations/{organization_id}/dashboard/metrics`
  - `GET /organizations/{organization_id}/members`, `GET /organizations/{organization_id}/members/{user_id}`
  - `PUT /organizations/{organization_id}/members/{user_id}/role`, `DELETE /organizations/{organization_id}/members/{user_id}`, `DELETE /organizations/{organization_id}/members/me`
- **Invitations**:
  - `POST/GET /organizations/{organization_id}/invitations`, `DELETE /organizations/{organization_id}/invitations/{invitation_id}`
  - `GET /invitations/{token}` (public invitation preview), `POST /invitations/{token}/accept`, `POST /invitations/accept`
- **Notifications**:
  - `GET /organizations/{organization_id}/notifications` (supports `unread_only`, `limit`, `offset`)
  - `PATCH /organizations/{organization_id}/notifications/{notification_id}/read`
- **Projects, Tasks, Comments & Activities**:
  - `POST/GET /organizations/{organization_id}/projects`, `GET/PUT/DELETE /organizations/{organization_id}/projects/{project_id}`
  - `GET /organizations/{organization_id}/tasks` (organization-wide aggregation)
  - `POST/GET /organizations/{organization_id}/projects/{project_id}/tasks`, `GET/PUT/DELETE .../tasks/{task_id}`, `PATCH .../tasks/{task_id}/{status|assignee|priority}`
  - `POST/GET .../tasks/{task_id}/comments`, `PUT/DELETE .../comments/{comment_id}`
  - `GET .../activities`, `GET .../projects/{project_id}/activities`, `GET .../tasks/{task_id}/activities`
- **Internal Operations (admin bearer token required)**:
  - `GET /internal/jobs/queues`
  - `GET /internal/jobs/failed`
  - `POST /internal/jobs/failed/{queue}/{task_id}/retry`
