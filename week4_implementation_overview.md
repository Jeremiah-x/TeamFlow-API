# TeamFlow API — Week 4 Comprehensive Implementation Overview (Milestones 1–7 + Extensions)

This document provides a complete architectural and file-by-file technical reference for all changes implemented across **Week 4 Milestones 1–7**, the **Password-Reset Flow**, and the **OpenAPI & README Documentation Sync** in the TeamFlow API repository.

---

## Table of Contents

1. [System Architecture & End-to-End Data Flows](#1-system-architecture--end-to-end-data-flows)
2. [Core Engineering Decisions Explained](#2-core-engineering-decisions-explained)
3. [Milestone-by-Milestone Implementation Details](#3-milestone-by-milestone-implementation-details)
   - [Milestone 1 — Redis Foundation & Cache-Aside Caching](#milestone-1--redis-foundation--cache-aside-caching)
   - [Milestone 2 — Asynq & Separate Worker Infrastructure](#milestone-2--asynq--separate-worker-infrastructure)
   - [Milestone 3 — Transactional Outbox & Persistent Notifications](#milestone-3--transactional-outbox--persistent-notifications)
   - [Milestone 4 — Organization Invitations & Async Email Delivery](#milestone-4--organization-invitations--async-email-delivery)
   - [Milestone 5 — Due-Date Reminders & Scheduler](#milestone-5--due-date-reminders--scheduler)
   - [Milestone 6 — Retries, Idempotency, Observability & Job Inspection](#milestone-6--retries-idempotency-observability--job-inspection)
   - [Milestone 7 — Distributed Redis-Backed Rate Limiting](#milestone-7--distributed-redis-backed-rate-limiting)
   - [Extension A — Full Password-Reset Flow](#extension-a--full-password-reset-flow)
   - [Extension B — Documentation & OpenAPI Sync](#extension-b--documentation--openapi-sync)
4. [Database Migrations Introduced](#4-database-migrations-introduced)
5. [Environment Variables & Container Configuration](#5-environment-variables--container-configuration)
6. [HTTP Endpoints Added or Updated](#6-http-endpoints-added-or-updated)
7. [Background Job Types, Queues & Retry Matrix](#7-background-job-types-queues--retry-matrix)
8. [Caching & Invalidation Matrix](#8-caching--invalidation-matrix)
9. [Distributed Rate-Limiting Matrix](#9-distributed-rate-limiting-matrix)
10. [File Inventory (Created & Modified)](#10-file-inventory-created--modified)
11. [Verification, Test Results & Known Limitations](#11-verification-test-results--known-limitations)
12. [Local Development & Operations Commands](#12-local-development--operations-commands)

---

## 1. System Architecture & End-to-End Data Flows

TeamFlow remains a Go modular monolith split into **two independently deployable executables**:

- **`cmd/api/main.go`** — HTTP API server handling synchronous client requests, distributed rate limiting, authentication/authorization, cache-aside reads, PostgreSQL transactions, and atomic outbox/reminder persistence.
- **`cmd/worker/main.go`** — Background worker process running three concurrent subsystems cleanly coordinated via `context.Context` and `sync.WaitGroup`:
  1. `outbox.Publisher` (polls `outbox_events` with `FOR UPDATE SKIP LOCKED` and dispatches to Asynq)
  2. `reminder.Scheduler` (polls due `task_reminders` with `FOR UPDATE SKIP LOCKED` and dispatches to Asynq)
  3. `asynq.Server` (consumes `critical`, `default`, and `low` queues and executes domain processors)

```mermaid
flowchart LR
    Client["HTTP Client"] --> API["TeamFlow API (cmd/api)"]
    API --> RL["RateLimit Middleware (Redis Lua)"]
    API --> Auth["Auth & Org RBAC Middleware"]
    Auth --> Cache["RedisCache (Cache-Aside)"]
    Auth --> PG[("PostgreSQL 17 (Source of Truth)")]

    PG -->|"outbox_events"| Pub["Outbox Publisher (cmd/worker)"]
    PG -->|"task_reminders"| Sched["Reminder Scheduler (cmd/worker)"]
    Pub -->|"Asynq Client"| RedisQ[("Redis 7 / Asynq Queues")]
    Sched -->|"Asynq Client"| RedisQ
    RedisQ -->|"critical / default / low"| Worker["Asynq Server (cmd/worker)"]

    Worker -->|"notification:process"| PG
    Worker -->|"invitation:send / email:send / task:due_reminder"| Resend["Resend Email Provider"]
    Worker -->|"Delivery Status & Notifications"| PG
```

### Transactional Outbox Sequence (Task Assignment, Invitations, Password Reset)

```mermaid
sequenceDiagram
    participant C as Client
    participant S as Service + TxManager
    participant DB as PostgreSQL
    participant P as Outbox Publisher
    participant R as Redis / Asynq
    participant W as Worker Processor

    C->>S: HTTP Mutation (Assign Task / Invite / Forgot Password)
    S->>DB: BEGIN TX
    S->>DB: Write domain row + audit activity
    S->>DB: INSERT INTO outbox_events (status='pending')
    S->>DB: COMMIT TX
    S-->>C: HTTP 200/201/202 (fast response)
    P->>DB: ClaimPendingEvents (FOR UPDATE SKIP LOCKED)
    P->>R: Enqueue Asynq task (TaskID="outbox:<event_id>")
    P->>DB: MarkPublished (status='published')
    R->>W: Deliver job to handler
    W->>DB: Verify live state + idempotent DB write
```

---

## 2. Core Engineering Decisions Explained

### Why the Transactional Outbox Is Needed
If an HTTP handler commits a PostgreSQL write (e.g., assigning a task or creating an invitation) and then calls Redis directly to enqueue a job, two failure modes arise because PostgreSQL and Redis do not share a two-phase commit:
1. **Lost events**: PostgreSQL commits, then Redis is temporarily unreachable or the API process crashes before enqueuing — the notification or invitation email is permanently lost.
2. **Phantom events**: Redis enqueues the job before PostgreSQL commits, and PostgreSQL then rolls back — the worker executes a job for data that never existed.

Inserting into `outbox_events` inside the exact same `database.TxManager.RunInTx` context (using `database.Conn(ctx, r.pool)`) guarantees **atomicity**: either both the domain change and the event are persisted, or neither is.

### How Asynq Interacts with Redis
Both `jobs.Client` (`asynq.NewClientFromRedisClient`) and `jobs.NewServer` (`asynq.NewServerFromRedisClient`) share the single initialized `*redis.Client`. Asynq persists tasks in Redis lists and sorted sets keyed by queue (`critical`, `default`, `low`) and lifecycle state (`pending`, `active`, `scheduled`, `retry`, `archived`, `completed`). Weighted queue priorities (`critical: 6`, `default: 3`, `low: 1`) ensure high-priority jobs get higher dispatch share without starving `low`-priority due-date reminders.

### Why Background Jobs Must Be Idempotent
At-least-once delivery means any job can execute more than once (for example, if a worker sends an email via Resend and crashes before committing PostgreSQL's `sent` status, or if an outbox publisher crashes after enqueuing and a stale lock is reclaimed). Every TeamFlow job handler therefore enforces **database-backed idempotency** and **provider idempotency**:
- `notifications` uses a partial unique index `uq_notifications_source_event_user (source_event_id, user_id)` with `ON CONFLICT DO NOTHING`.
- `organization_invitations` short-circuits immediately when `delivery_status == 'sent'` and sends `Idempotency-Key: invitation:{invitation_id}` to Resend.
- `task_reminders` short-circuits when `status == 'sent'` and sends `Idempotency-Key: task-reminder:{reminder_id}:{expected_due_unix}`.
- `email:send` attaches `Idempotency-Key: email:{outbox_event_id}` when invoked from an outbox event.

### How Retries & Error Classification Work
`asynq.Config.RetryDelayFunc` uses `jobs.ExponentialRetryDelayFunc` (`15s * 2^attempt`, capped at `30m`, with `±20%` jitter). Handlers and domain processors distinguish:
- **Permanent errors** (wrapped in `asynq.SkipRetry`, immediately archived without wasting retries): malformed payloads (`jobs.ErrInvalidPayload`), HTTP `4xx` rejections from Resend other than `429` (`email.ErrPermanent`), missing `RESEND_API_KEY`, revoked/accepted/expired invitations, completed/cancelled/deleted tasks, or non-member recipients.
- **Temporary errors** (retried with exponential backoff): HTTP `429`, HTTP `5xx`, network/context timeouts (`email.ErrTemporary`), and transient PostgreSQL/Redis failures.

### Why Business Status Differs from Queue Status
Asynq tracks **queue execution** (`pending`, `active`, `scheduled`, `retry`, `archived`, `completed`), whereas PostgreSQL tracks **business state** (`organization_invitations.delivery_status`, `provider_message_id`, `delivery_error`; `task_reminders.status`, `sent_at`; `notifications.read_at`). A job succeeding in Asynq only means the worker finished without returning an error; PostgreSQL remains the authoritative record of whether an email was delivered or a reminder was cancelled due to task completion.

### How Cache Invalidation Preserves Consistency
1. **Tenant isolation**: Every cache key embeds the `organization_id` (`org:{id}:details`, `org:{id}:project:{id}`, `org:{id}:member:{user_id}:role`).
2. **Post-commit invalidation**: `OrganizationService` and `ProjectService` delete cache keys **only after** `runInTx(...)` or the repository delete returns `nil`, preventing stale reads or premature invalidation on rolled-back transactions.
3. **Fail-open reads**: Cache misses (`cache.ErrCacheMiss`), Redis outages, or corrupted JSON payloads fall back seamlessly to PostgreSQL. Negative membership checks (`ErrMembershipNotFound`) are never cached so newly invited members are authorized immediately upon acceptance.

### How Distributed Rate Limiting Stays Consistent Across API Instances
Counters reside in Redis rather than in-process memory so horizontally scaled API pods share identical limits. `ratelimit.RedisLimiter.Allow` runs a single **Lua script** executing `INCR`, conditional `PEXPIRE` on first increment, and `PTTL` recovery so no key can ever be incremented without an expiration window.

---

## 3. Milestone-by-Milestone Implementation Details

### Milestone 1 — Redis Foundation & Cache-Aside Caching
- **Configuration (`internal/config/config.go`)**: Added `REDIS_ADDR`, `REDIS_PASSWORD`, `REDIS_DB`, `CACHE_ORG_TTL` (`5m`), `CACHE_PROJECT_TTL` (`2m`), and `CACHE_ROLE_TTL` (`1m`) with validation.
- **Cache Abstraction (`internal/cache/cache.go`, `internal/cache/redis.go`)**:
  - Defined `Cache` interface (`Get`, `Set`, `Delete`), `ErrCacheMiss`, and tenant-scoped key builders (`OrgDetailsKey`, `ProjectDetailsKey`, `MemberRoleKey`).
  - `NewRedisClient` validates connectivity via a 5s `Ping` check; `RedisCache` marshals/unmarshals JSON with 2s per-op timeouts and returns typed decode/transport errors separately from `ErrCacheMiss`.
- **Service Integration (`internal/service/organization_service.go`, `internal/service/project_service.go`)**:
  - Wired via optional `.WithCache(...)` builders so existing unit-test constructors remain untouched.
  - Cached `GetOrganizationByID`, `AuthorizeAction` (`getMemberRoleCached`), and `GetProjectByID`.
  - Invalidated keys post-commit on `UpdateOrganization`, `DeleteOrganization`, `UpdateMemberRole`, `RemoveMember`, `LeaveOrganization`, `UpdateProject`, and `DeleteProject`.
- **Lifecycle & Health (`cmd/api/main.go`, `internal/server/router.go`)**: Initialized one shared `*redis.Client` with deferred `Close()` and added optional `WithRedisHealth(redisCache)` reporting `"redis": "connected" | "disconnected"` on `/health`.

### Milestone 2 — Asynq & Separate Worker Infrastructure
- **Dependency**: Added `github.com/hibiken/asynq v0.26.0` to `go.mod`.
- **Job Types & Payloads (`internal/jobs/types.go`, `internal/jobs/payloads.go`)**:
  - Job types: `TypeEmailSend` (`email:send`), `TypeNotificationProcess` (`notification:process`), `TypeInvitationSend` (`invitation:send`), `TypeTaskDueReminder` (`task:due_reminder`).
  - Queue weights: `critical` (`6`), `default` (`3`), `low` (`1`).
  - Typed payloads (`SendEmailPayload`, `ProcessNotificationPayload`, `SendInvitationEmailPayload`, `TaskDueReminderPayload`) with `DecodePayload[T]`.
- **Client, Server & Handler Registry (`internal/jobs/client.go`, `internal/jobs/server.go`, `internal/jobs/handlers/*.go`)**:
  - `jobs.Client` exposes `Enqueuer` methods configured with queue, max retry (`5`), and timeout (`30s`).
  - `jobs.NewServer` + `jobs.RunServer` handle graceful startup and `SIGINT`/`SIGTERM` drain (`15s` shutdown timeout).
  - `handlers.Register` mounts dedicated handlers delegating to `EmailProcessor`, `NotificationProcessor`, `InvitationProcessor`, and `ReminderProcessor`.
- **Worker & Containers (`cmd/worker/main.go`, `Dockerfile`, `docker-compose.yml`)**: Created standalone worker binary, multi-binary Alpine `Dockerfile`, and Compose services `postgres`, `redis`, `api`, and `worker`.

### Milestone 3 — Transactional Outbox & Persistent Notifications
- **Schema (`migrations/20261221001000_*`, `migrations/20261221002000_*`)**: Added `outbox_events` and `notifications`.
- **Outbox Persistence & Publisher (`internal/repository/outbox_repository.go`, `internal/outbox/publisher.go`)**:
  - `EnqueueOutboxEvent` participates in active `database.Conn` transactions.
  - `ClaimPendingEvents` claims available rows atomically using `FOR UPDATE SKIP LOCKED`.
  - `RecordFailure` increments `attempts`, applies exponential retry backoff, or transitions to `failed`.
  - `ReclaimStaleEvents` recovers abandoned `processing` locks older than `StaleTimeout` (`2m`).
  - `Publisher.PublishBatch` dispatches each event type onto Asynq using deterministic `TaskID = "outbox:" + event.ID`.
- **Task Assignment Integration (`internal/service/task_service.go`)**: Wired `.WithOutbox(txManager, outboxRepo)` so `CreateTask` (with assignee) and `UpdateTask` / `UpdateTaskAssignee` emit `notification:process` (`task.assigned`) in the same transaction as task persistence and activity logging.
- **Notifications API (`internal/repository/notification_repository.go`, `internal/service/notification_service.go`, `internal/handler/notification_handler.go`)**:
  - Worker `ProcessNotification` verifies active membership and persists idempotently via `uq_notifications_source_event_user`.
  - Mounted `GET /organizations/{organization_id}/notifications` (`?unread_only=`, `?limit=`, `?offset=`) and `PATCH /organizations/{organization_id}/notifications/{notification_id}/read`, strictly scoped to `organization_id` and authenticated `user_id`.

### Milestone 4 — Organization Invitations & Async Email Delivery
- **Email Provider (`internal/email/provider.go`, `message.go`, `resend.go`, `templates/invitation.html`)**:
  - Defined `email.Provider`, `ErrPermanent`, and `ErrTemporary`.
  - Built `ResendProvider` (`POST /emails` against `https://api.resend.com`) with 10s context timeouts, configurable `EMAIL_FROM` (`onboarding@resend.dev` default), `Idempotency-Key` support, and HTML-escaped invitation templates.
- **Delivery Tracking Schema (`migrations/20261221003000_*`)**: Extended existing `organization_invitations` with `delivery_status` (`pending`/`processing`/`sent`/`failed`), `provider_message_id`, `delivery_error`, `delivery_attempted_at`, `delivered_at`, and `updated_at`.
- **Invitation Workflow (`internal/repository/invitation_repository.go`, `internal/service/invitation_service.go`, `internal/handler/invitation_handler.go`)**:
  - `InviteMember` emits `invitation:send` into `outbox_events` in the same transaction and **omits the raw token** from the HTTP response when outbox delivery is enabled.
  - `ProcessInvitationSend` verifies `delivery_status != 'sent'`, checks pending/unexpired status and token hash, transitions to `processing`, renders `{APP_BASE_URL}/invitations/{token}`, sends via Resend, and records `sent` or `failed`.
  - Added `GET /invitations/{token}` (public invitation preview) and `POST /invitations/{token}/accept` (authenticated acceptance) alongside existing `POST /invitations/accept`. Note: repository queries join `organizations` using `o.organization_name`.

### Milestone 5 — Due-Date Reminders & Scheduler
- **Schema (`migrations/20261221004000_*`)**: Added `task_reminders` with `UNIQUE (task_id, user_id, reminder_type)` (`due_24h` policy) and partial indexes for due `pending` and stale `queued` rows.
- **Lifecycle Sync (`internal/service/task_service.go`, `internal/service/reminder_service.go`, `internal/repository/reminder_repository.go`)**:
  - Wired `.WithReminders(txManager, reminderService)` in `cmd/api/main.go`.
  - Task create/update upserts `scheduled_at = due_date - 24h` (`expected_due_at = due_date`), cancels prior assignees' reminders when `assignee_id` changes, and cancels pending/queued reminders when due date is removed, task status becomes `completed`/`cancelled`, or `DeleteTask` runs.
- **DB Scheduler & Worker Re-Checks (`internal/reminder/scheduler.go`, `cmd/worker/main.go`)**:
  - `Scheduler` polls every `15s`, reclaims `queued` rows stale `> 5m`, claims due rows via `FOR UPDATE OF r SKIP LOCKED`, and enqueues `task:due_reminder` onto the `low` queue (`TaskID = reminder:{id}:{expected_due_unix}`), requeueing to `pending` on Redis errors.
  - `ProcessTaskDueReminder` loads live task/org/member state from PostgreSQL and re-verifies existence, status (`!= completed/cancelled`), `expected_due_at`, `assignee_id`, and org membership before rendering `reminder.html` and sending via Resend + creating a `task.due_reminder` notification.

### Milestone 6 — Retries, Idempotency, Observability & Job Inspection
- **Backoff & Error Helpers (`internal/jobs/errors.go`, `internal/jobs/server.go`)**: Added `IsPermanentError`, `ClassifyError`, `CalculateExponentialBackoff`, `ExponentialRetryDelayFunc`, and `ExtractSafeLogFields` (extracts only `record_id` and `organization_id` — never tokens, passwords, or email content).
- **Centralized Observability (`internal/jobs/handlers/register.go` + all 4 handlers)**: Wrapped task execution with `runWithObservability` logging `job_type`, `job_id`, `record_id`, `organization_id`, `attempt`, and `error_classification`.
- **Generic Email Processor (`internal/service/email_service.go`)**: Implemented `ProcessEmailSend` for `email:send` jobs and wired it into `cmd/worker/main.go`.
- **Protected Operational Inspection (`internal/jobs/inspector.go`, `internal/middleware/internal_admin.go`, `internal/handler/jobs_handler.go`)**:
  - `jobs.Inspector` wraps `asynq.Inspector` to list queue summaries, list redacted `FailedJobInfo` records, and retry archived tasks.
  - Mounted `/internal/jobs/queues`, `/internal/jobs/failed`, and `/internal/jobs/failed/{queue}/{task_id}/retry` behind `InternalAdminMiddleware(cfg.InternalAdminToken)` (returns `403` when unconfigured/disabled or wrong token, `401` when missing bearer auth, completely inaccessible to normal org members).

### Milestone 7 — Distributed Redis-Backed Rate Limiting
- **Atomic Lua Limiter (`internal/ratelimit/limiter.go`, `internal/ratelimit/redis.go`)**: Implemented `RedisLimiter` executing `INCR` + `PEXPIRE` + `PTTL` in one atomic script with `AuthKey`, `UserKey`, `InvitationKey`, and `PasswordResetKey`.
- **Middleware & Trusted Proxies (`internal/middleware/ratelimit.go`)**:
  - Sets `X-RateLimit-Limit`, `X-RateLimit-Remaining`, `X-RateLimit-Reset`, and `Retry-After` on HTTP `429`.
  - `ClientIP` ignores `X-Forwarded-For` / `X-Real-IP` unless `r.RemoteAddr` matches `RATE_LIMIT_TRUSTED_PROXIES` CIDRs/IPs, resolving the rightmost untrusted address from `X-Forwarded-For`.
  - Explicit failure modes: `FailClosed` (`503`) for security-sensitive routes, `FailOpen` (logged via `slog.Error`) for general authenticated user traffic.
- **Router Wiring (`internal/server/router.go`, `cmd/api/main.go`)**: Applied via `server.WithRateLimiter(...)` across auth routes (`5/min/IP`), forgot-password (`5/hr/IP`), authenticated API routes (`120/min/user`), and invitation creation (`10/hr/user` across all orgs).

### Extension A — Full Password-Reset Flow
- **Schema & Repository (`migrations/20261221010000_*`, `internal/repository/password_reset_repository.go`)**: Added `password_reset_tokens` storing only SHA-256 `token_hash` with single-use `used_at` enforcement; creating a new token invalidates prior unused tokens for the user.
- **Service (`internal/service/user_service.go`, `internal/email/templates/password_reset.html`)**:
  - `RequestPasswordReset`: returns `nil` silently for unknown emails (anti-enumeration), stores hashed `30m` reset token, and inserts an `email:send` outbox event carrying `{APP_BASE_URL}/reset-password?token=...` HTML + text bodies.
  - `ResetPassword`: atomically consumes the token (`FOR UPDATE`), updates `users.password_hash` (Argon2id), and revokes all active `refresh_tokens` for the user.
- **Endpoints (`internal/handler/auth_handler.go`, `internal/server/router.go`)**:
  - `POST /auth/forgot-password` (`202 Accepted`, rate-limited by `PasswordResetIPRateLimit` at `5/hr/IP`, fail-closed).
  - `POST /auth/reset-password` (`200 OK`, rate-limited by `AuthIPRateLimit` at `5/min/IP`, fail-closed).

### Extension B — Documentation & OpenAPI Sync
- Updated [README.md](README.md) with architecture, PostgreSQL + Redis + Docker Compose setup, environment variables, rate-limit/reliability policies, and all routes.
- Updated [api/openapi.yaml](api/openapi.yaml) (`OpenAPI 3.1.0`, `41` paths, `44` schemas) covering all Week 4 and password-reset endpoints, schemas, rate-limit headers, and error responses.

---

## 4. Database Migrations Introduced

All migrations include reversible `-- +goose Up` and `-- +goose Down` blocks and were verified with `goose up` -> `down` -> `up`:

| Migration File | Tables / Columns Added | Key Indexes & Constraints |
|---|---|---|
| `20261221001000_create_outbox_events_table.sql` | `outbox_events` (`id`, `event_type`, `aggregate_type`, `aggregate_id`, `organization_id`, `payload`, `status`, `attempts`, `max_attempts`, `available_at`, `locked_at`, `locked_by`, `created_at`, `published_at`, `last_error`) | Status check (`pending`, `processing`, `published`, `failed`); partial indexes on pending `available_at` & processing `locked_at` |
| `20261221002000_create_notifications_table.sql` | `notifications` (`id`, `organization_id`, `user_id`, `source_event_id`, `type`, `title`, `body`, `data`, `read_at`, `created_at`) | Unique partial index `uq_notifications_source_event_user (source_event_id, user_id)`; user inbox & unread partial indexes |
| `20261221003000_add_invitation_delivery_tracking.sql` | Alters `organization_invitations` adding `delivery_status`, `provider_message_id`, `delivery_error`, `delivery_attempted_at`, `delivered_at`, `updated_at` | Check constraint (`pending`, `processing`, `sent`, `failed`); `idx_organization_invitations_delivery_status` |
| `20261221004000_create_task_reminders_table.sql` | `task_reminders` (`id`, `organization_id`, `task_id`, `user_id`, `reminder_type`, `scheduled_at`, `expected_due_at`, `status`, `queued_at`, `sent_at`, `last_error`, `created_at`, `updated_at`) | `UNIQUE (task_id, user_id, reminder_type)`; status check (`pending`, `queued`, `sent`, `cancelled`, `failed`); partial due & queued indexes |
| `20261221010000_create_password_reset_tokens_table.sql` | `password_reset_tokens` (`id`, `user_id`, `token_hash`, `expires_at`, `used_at`, `created_at`) | Unique `token_hash`; user created index; partial index on active (`used_at IS NULL`) tokens |

---

## 5. Environment Variables & Container Configuration

### New Environment Variables (`internal/config/config.go` & `.env.example`)

| Variable | Default | Validation / Purpose |
|---|---|---|
| `REDIS_ADDR` | `localhost:6379` | Redis host:port shared by cache, Asynq, and rate limiter |
| `REDIS_PASSWORD` | `""` | Optional Redis auth secret |
| `REDIS_DB` | `0` | Non-negative integer Redis DB index |
| `CACHE_ORG_TTL` | `5m` | Positive duration TTL for `org:{id}:details` |
| `CACHE_PROJECT_TTL` | `2m` | Positive duration TTL for `org:{id}:project:{id}` |
| `CACHE_ROLE_TTL` | `1m` | Positive duration TTL for `org:{id}:member:{user_id}:role` |
| `WORKER_CONCURRENCY` | `10` | Positive integer Asynq concurrency |
| `RESEND_API_KEY` | `""` | Resend Bearer API key used by worker email delivery |
| `EMAIL_FROM` | `onboarding@resend.dev` | Default sender email address |
| `APP_BASE_URL` | `http://localhost:3000` | Base URL for invitation and password-reset links |
| `INTERNAL_ADMIN_TOKEN` | `""` | Bearer secret enabling `/internal/jobs/*` (empty disables endpoints) |
| `RATE_LIMIT_AUTH_PER_MIN` | `5` | Requests/min per IP on `/auth/*` |
| `RATE_LIMIT_USER_PER_MIN` | `120` | Requests/min per user on authenticated endpoints |
| `RATE_LIMIT_INVITATION_PER_HOUR` | `10` | Requests/hr per user on `POST .../invitations` |
| `RATE_LIMIT_PASSWORD_RESET_PER_HOUR` | `5` | Requests/hr per IP on `POST /auth/forgot-password` |
| `RATE_LIMIT_TRUSTED_PROXIES` | `""` | Comma-separated proxy IPs/CIDRs allowed to set forwarding headers |

### Docker & Docker Compose
- **`Dockerfile`**: Multi-stage build (`golang:1.26-alpine` -> `alpine:3.21` with `ca-certificates` and `tzdata`) compiling both `/usr/local/bin/teamflow-api` and `/usr/local/bin/teamflow-worker` and bundling `/app/migrations`.
- **`docker-compose.yml`**: Runs `postgres` (`postgres:17-alpine`, port `5433:5432`), `redis` (`redis:7-alpine`, port `6379:6379` with `redis-cli ping` healthcheck), `api` (`8080:8080`), and `worker`, with `api` and `worker` waiting for `service_healthy` on both `postgres` and `redis`.

---

## 6. HTTP Endpoints Added or Updated

| Method & Path | Auth / Middleware | Rate Limit | Summary |
|---|---|---|---|
| `GET /health` | Public | None | PostgreSQL readiness check + optional `"redis": "connected" \| "disconnected"` status |
| `POST /auth/forgot-password` | Public | `5/hr` per IP (fail-closed) | Issues `30m` reset token & `email:send` outbox event; `202` regardless of email existence |
| `POST /auth/reset-password` | Public | `5/min` per IP (fail-closed) | Consumes reset token, updates password hash, revokes all active refresh tokens |
| `GET /invitations/{token}` | Public | None | Validates token & returns `InvitationPreviewResponse` (`organization_name`, `email`, `role`, `status`, `expires_at`) |
| `POST /invitations/{token}/accept` | JWT (`AuthMiddleware`) | `120/min` per user | Accepts invitation via URL token parameter in one PostgreSQL transaction |
| `POST /organizations/{organization_id}/invitations` | JWT + Org `create` + Invite limit | `10/hr` per user across orgs (fail-closed) | Emits `invitation:send` outbox event; returns `delivery_status: "pending"` without raw token |
| `GET /organizations/{organization_id}/notifications` | JWT + Org `read` | `120/min` per user | Lists caller's own notifications in the org (`?unread_only=`, `?limit=`, `?offset=`) |
| `PATCH /organizations/{organization_id}/notifications/{notification_id}/read` | JWT + Org `read` | `120/min` per user | Marks caller's own notification as read (`404` for other users or orgs) |
| `GET /internal/jobs/queues` | `InternalAdminMiddleware` | None | Lists Asynq queue depths & counters (disabled with `403` unless `INTERNAL_ADMIN_TOKEN` matches) |
| `GET /internal/jobs/failed` | `InternalAdminMiddleware` | None | Lists archived failed jobs (`?queue=`, `?page=`, `?page_size=`) with redacted metadata |
| `POST /internal/jobs/failed/{queue}/{task_id}/retry` | `InternalAdminMiddleware` | None | Re-queues an archived failed task for immediate retry |

---

## 7. Background Job Types, Queues & Retry Matrix

| Job Type | Queue | Max Retry | Payload Identifiers | Processor | Permanent (`SkipRetry`) Cases |
|---|---|---|---|---|---|
| `notification:process` | `default` (`3`) | `5` | `OutboxEventID`, `OrganizationID`, `UserID`, `Type`, `EntityID` | `NotificationService.ProcessNotification` | Invalid payload/UUIDs, non-member recipient |
| `invitation:send` | `default` (`3`) | `5` | `InvitationID`, `RawToken` (worker-only) | `InvitationService.ProcessInvitationSend` | Invalid payload/UUID, missing/revoked/accepted/expired invitation, token mismatch, `email.ErrPermanent` |
| `email:send` | `default` (`3`) | `5` | `OutboxEventID`, `To`, `Subject`, `Body`, `HTML` | `EmailService.ProcessEmailSend` | Invalid payload, missing provider, `email.ErrPermanent` |
| `task:due_reminder` | `low` (`1`) | `5` | `ReminderID` | `ReminderService.ProcessTaskDueReminder` | Invalid payload/UUID, cancelled/missing reminder, task deleted/completed/cancelled, due date or assignee changed, non-member, `email.ErrPermanent` |

---

## 8. Caching & Invalidation Matrix

| Resource | Cache Key Format | Default TTL | Read Failure Mode | Invalidation Triggers (Post-Commit Only) |
|---|---|---|---|---|
| Organization details | `org:{organization_id}:details` | `5m` | Fail open -> PostgreSQL | `UpdateOrganization`, `DeleteOrganization` |
| Project details | `org:{organization_id}:project:{project_id}` | `2m` | Fail open -> PostgreSQL | `UpdateProject`, `DeleteProject` |
| Member role (`AuthorizeAction`) | `org:{organization_id}:member:{user_id}:role` | `1m` | Fail open -> PostgreSQL (negative results never cached) | `UpdateMemberRole`, `RemoveMember`, `LeaveOrganization` |

---

## 9. Distributed Rate-Limiting Matrix

| Scope | Key Format | Default Policy | Backend Failure Mode |
|---|---|---|---|
| Unauthenticated `/auth/*` | `rate_limit:auth:{ip}` | `5` req / `1m` per IP | **Fail-closed** (`503`) |
| Password reset requests (`/auth/forgot-password`) | `rate_limit:password_reset:{ip}` | `5` req / `1h` per IP | **Fail-closed** (`503`) |
| Invitation creation (`POST .../invitations`) | `rate_limit:invitation:{user_id}` | `10` req / `1h` per user across all orgs | **Fail-closed** (`503`) |
| Authenticated API requests | `rate_limit:user:{user_id}` | `120` req / `1m` per user | **Fail-open** (logged via `slog.Error`) |

---

## 10. File Inventory (Created & Modified)

### Created Files
- **Migrations**:
  - `migrations/20261221001000_create_outbox_events_table.sql`
  - `migrations/20261221002000_create_notifications_table.sql`
  - `migrations/20261221003000_add_invitation_delivery_tracking.sql`
  - `migrations/20261221004000_create_task_reminders_table.sql`
  - `migrations/20261221010000_create_password_reset_tokens_table.sql`
- **Worker & Containers**:
  - `cmd/worker/main.go`
  - `Dockerfile`
- **Redis Cache**:
  - `internal/cache/cache.go`
  - `internal/cache/redis.go`
  - `internal/cache/redis_test.go`
  - `internal/service/cache_integration_test.go`
- **Asynq Jobs, Handlers & Inspector**:
  - `internal/jobs/types.go`, `payloads.go`, `client.go`, `server.go`, `errors.go`, `inspector.go`
  - `internal/jobs/jobs_test.go`, `errors_inspector_test.go`
  - `internal/jobs/handlers/register.go`, `email_handler.go`, `notification_handler.go`, `invitation_handler.go`, `reminder_handler.go`, `handlers_test.go`
  - `internal/handler/jobs_handler.go`, `internal/handler/jobs_handler_test.go`
  - `internal/middleware/internal_admin.go`, `internal/middleware/internal_admin_test.go`
- **Transactional Outbox & Notifications**:
  - `internal/repository/outbox_repository.go`, `internal/repository/notification_repository.go`
  - `internal/repository/outbox_notification_repository_test.go`
  - `internal/outbox/publisher.go`, `internal/outbox/publisher_test.go`
  - `internal/service/notification_service.go`, `internal/service/notification_service_test.go`
  - `internal/handler/notification_handler.go`, `internal/handler/notification_handler_test.go`
- **Email Delivery & Invitations**:
  - `internal/email/provider.go`, `message.go`, `resend.go`, `resend_test.go`
  - `internal/email/templates/invitation.html`, `password_reset.html`, `reminder.html`
  - `internal/service/email_service.go`, `internal/service/email_service_test.go`
  - `internal/service/invitation_delivery_test.go`
- **Due-Date Reminders**:
  - `internal/repository/reminder_repository.go`, `internal/repository/reminder_repository_test.go`
  - `internal/reminder/scheduler.go`, `internal/reminder/scheduler_test.go`
  - `internal/service/reminder_service.go`, `internal/service/reminder_service_test.go`
- **Rate Limiting & Password Reset**:
  - `internal/ratelimit/limiter.go`, `internal/ratelimit/redis.go`, `internal/ratelimit/redis_test.go`
  - `internal/middleware/ratelimit.go`, `internal/middleware/ratelimit_test.go`
  - `internal/server/router_ratelimit_test.go`
  - `internal/repository/password_reset_repository.go`, `internal/repository/password_reset_repository_test.go`
  - `internal/service/password_reset_service_test.go`

### Modified Files
- `go.mod`, `go.sum`
- `docker-compose.yml`, `.env.example`, `README.md`, `api/openapi.yaml`
- `cmd/api/main.go`
- `internal/config/config.go`, `internal/config/config_test.go`
- `internal/repository/models.go`, `internal/repository/invitation_repository.go`, `internal/repository/invitation_repository_test.go`
- `internal/service/organization_service.go`, `internal/service/project_service.go`, `internal/service/task_service.go`, `internal/service/invitation_service.go`, `internal/service/invitation_service_test.go`, `internal/service/user_service.go`
- `internal/handler/invitation_handler.go`, `internal/handler/invitation_handler_test.go`, `internal/handler/auth_handler.go`, `internal/handler/auth_handler_test.go`
- `internal/server/router.go`, `internal/server/router_test.go`, `internal/server/health_test.go`

---

## 11. Verification, Test Results & Known Limitations

- **Verified Checks** (all passing after the final code/migration changes, prior to documentation markdown edits; OpenAPI YAML validated after the doc edits):
  - `docker compose config -q` -> exit `0`
  - `goose -dir migrations postgres "..." status` -> all 17 migrations applied (`20261207230540` through `20261221010000`)
  - `go vet ./... && go build ./...` -> exit `0`
  - `go test -count=1 ./...` and `go test -race -count=1 ./...` -> exit `0` across all 14 tested packages (`auth`, `cache`, `config`, `email`, `handler`, `jobs`, `jobs/handlers`, `middleware`, `outbox`, `ratelimit`, `reminder`, `repository`, `server`, `service`)
  - `ruby -ryaml -e 'YAML.safe_load(File.read("api/openapi.yaml"))'` -> `Valid OpenAPI 3.1.0, paths=41, schemas=44`
- **Known Limitations**:
  - Live Resend delivery was verified against `httptest.Server` HTTP doubles rather than a live Resend API key/verified sending domain.
  - Reminder schedules trigger 24 hours before `tasks.due_date` (`TIMESTAMPTZ` UTC); date-only inputs stored at `00:00:00Z` remind 24h before that UTC midnight timestamp.

---

## 12. Local Development & Operations Commands

```bash
# 1. Start PostgreSQL and Redis containers
docker compose up -d postgres redis

# 2. Apply all Goose migrations
export DATABASE_URL="postgres://teamflow:teamflow_dev_password@localhost:5433/teamflow?sslmode=disable"
goose -dir migrations postgres "$DATABASE_URL" up

# 3. Start the HTTP API (Terminal 1)
go run ./cmd/api

# 4. Start the background worker (Terminal 2)
go run ./cmd/worker

# 5. Run the full test suite (including integration tests and -race)
go test -race -count=1 ./...
```
