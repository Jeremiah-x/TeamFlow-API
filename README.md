# TeamFlow API

Multi-tenant project and task management backend built with Go, Chi v5, PostgreSQL 17, `pgx/v5`, and Goose migrations.

## Architecture

The codebase follows a layered modular-monolith architecture:

```text
HTTP Request -> Router -> Middleware (Auth / Organization RBAC) -> Handler -> Service -> Repository -> PostgreSQL
```

- `cmd/api/main.go`: Composition root, configuration loading, dependency wiring, and graceful HTTP server shutdown.
- `internal/config`: Environment variable loading (`PORT`, `APP_ENV`, `DATABASE_URL`, `JWT_SECRET`).
- `internal/database`: `pgxpool` setup, PostgreSQL error helpers, and `TxManager` for cross-repository transactions.
- `internal/auth`: Argon2id password hashing/verification, HS256 JWT issuance/validation, and request user context helpers.
- `internal/middleware`: JWT authentication (`AuthMiddleware`) and organization role authorization (`OrganizationAuthMiddleware`).
- `internal/repository`: Explicit SQL queries with tenant (`organization_id`) scoping and PostgreSQL integration tests.
- `internal/service`: Input validation, defaults, authorization rules, error translation, and transactional activity logging.
- `internal/handler`: Request decoding, query/path parsing, HTTP error mapping, and JSON responses.
- `internal/server`: Chi router configuration and middleware-chain integration tests.
- `migrations`: Goose SQL migrations with `Up` and `Down` definitions.
- `api/openapi.yaml`: OpenAPI 3.1 specification covering all implemented endpoints.

## Prerequisites

- Go 1.25+
- PostgreSQL 17 (or Docker Compose)
- [Goose](https://github.com/pressly/goose) CLI for running migrations

## Environment Variables

| Variable | Required | Default | Description |
|---|---|---|---|
| `PORT` | No | `8080` | HTTP server listen port |
| `APP_ENV` | No | `development` | Environment (`development` or `production`) |
| `DATABASE_URL` | Yes | — | PostgreSQL connection string |
| `JWT_SECRET` | Yes in `production` | dev fallback in non-production | HMAC-SHA256 signing secret for access tokens |

Example local `DATABASE_URL`:

```bash
export DATABASE_URL="postgres://teamflow:teamflow_dev_password@127.0.0.1:5433/teamflow?sslmode=disable"
export JWT_SECRET="replace-with-a-strong-secret"
```

## Local Setup

1. **Start PostgreSQL** (listening on `127.0.0.1:5433`):

   ```bash
   docker compose up -d
   ```

2. **Apply database migrations**:

   ```bash
   goose -dir migrations postgres "$DATABASE_URL" up
   ```

   To inspect status or roll back:

   ```bash
   goose -dir migrations postgres "$DATABASE_URL" status
   goose -dir migrations postgres "$DATABASE_URL" down
   ```

3. **Run the API server**:

   ```bash
   go run ./cmd/api
   ```

## Running Tests

Ensure PostgreSQL is running on port `5433` for repository and auth integration tests:

```bash
go test -count=1 ./...
go test -race -count=1 ./...
```

## API Overview

Full request/response schemas and status codes are documented in [`api/openapi.yaml`](api/openapi.yaml).

- **Health & diagnostics**: `GET /health`, `GET /hello`, `GET /slow`
- **Authentication & profile**:
  - `POST /auth/register`, `POST /auth/login`, `POST /auth/refresh`, `POST /auth/logout`
  - `GET /profile`, `PUT /profile`, `PUT /profile/password`
- **Organizations & memberships**:
  - `POST /organizations`, `GET /organizations`
  - `GET /organizations/{organization_id}`, `PUT /organizations/{organization_id}`, `DELETE /organizations/{organization_id}`
  - `GET /organizations/{organization_id}/dashboard/metrics`
  - `GET /organizations/{organization_id}/members`, `GET /organizations/{organization_id}/members/{user_id}`
  - `PUT /organizations/{organization_id}/members/{user_id}/role`, `DELETE /organizations/{organization_id}/members/{user_id}`, `DELETE /organizations/{organization_id}/members/me`
- **Invitations**:
  - `POST /organizations/{organization_id}/invitations`, `GET /organizations/{organization_id}/invitations`, `DELETE /organizations/{organization_id}/invitations/{invitation_id}`
  - `POST /invitations/accept`
- **Projects**:
  - `POST /organizations/{organization_id}/projects`, `GET /organizations/{organization_id}/projects`
  - `GET /organizations/{organization_id}/projects/{project_id}`, `PUT /organizations/{organization_id}/projects/{project_id}`, `DELETE /organizations/{organization_id}/projects/{project_id}`
- **Tasks**:
  - `GET /organizations/{organization_id}/tasks` (organization-wide aggregation; supports `project_id`, `status`, `priority`, `assignee_id`, `search`, `due_before`, `due_after`, `limit`, `offset`)
  - `POST /organizations/{organization_id}/projects/{project_id}/tasks`, `GET /organizations/{organization_id}/projects/{project_id}/tasks` (supports `status`, `priority`, `assignee_id`, `search`, `limit`, `offset`)
  - `GET/PUT/DELETE /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}`
  - `PATCH /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/{status|assignee|priority}`
- **Task comments**:
  - `POST/GET /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/comments`
  - `PUT/DELETE /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/comments/{comment_id}`
- **Activity history**:
  - `GET /organizations/{organization_id}/activities`
  - `GET /organizations/{organization_id}/projects/{project_id}/activities`
  - `GET /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/activities`
