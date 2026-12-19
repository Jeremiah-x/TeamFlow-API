# TeamFlow API — Backend Implementation Specification

**Project:** TeamFlow  
**Repository:** `github.com/jeremiah-x2/teamflow-api`  
**Language:** Go 1.25.6  
**Framework:** Chi v5  
**Database:** PostgreSQL 17  
**Database driver:** pgx/v5  
**Migration tool:** Goose  
**Architecture:** Modular monolith, layered architecture  
**API style:** REST  
**Primary objective:** Complete a production-quality, multi-tenant project and task management backend suitable for demonstrating practical backend engineering skills.

---

# 1. Instructions to the AI coding agent

You are working on an existing Go backend project called TeamFlow.

Your responsibility is to analyze the existing codebase and implement the remaining backend functionality end-to-end.

This is not a greenfield project.

**Do not recreate the application from scratch. Do not replace working implementations simply because you prefer a different approach. Do not introduce unnecessary abstractions or restructure the entire codebase.**

The existing implementation already establishes important architectural patterns, database conventions, authentication mechanisms, authorization rules, and testing practices.

You must first inspect the existing repository and understand how these patterns work.

## 1.1 Mandatory initial analysis

Before writing or modifying code:

1. Inspect the entire project directory structure.
2. Read `go.mod` and identify the existing dependencies.
3. Inspect `cmd/api/main.go`.
4. Inspect the router implementation in `internal/server`.
5. Review all existing handlers, services, repositories, middleware, configuration, and database packages.
6. Review existing Goose migrations to understand the database schema.
7. Inspect existing repository, service, handler, and router tests.
8. Identify which endpoints and features are already implemented.
9. Identify incomplete features and missing functionality.
10. Produce a concise implementation assessment before making changes.

Pay particular attention to the existing Project CRUD implementation because it should serve as the reference implementation for subsequent resources.

Do not assume that the descriptions in this document override the actual codebase. When something differs, inspect the existing implementation and preserve established conventions unless there is a clear correctness or security issue.

## 1.2 Implementation expectations

Every feature must be implemented across all applicable layers:

- Database migration.
- Repository/model.
- Service/business logic.
- HTTP handler.
- Router registration.
- Middleware and authorization integration.
- Dependency injection in `main.go`.
- Unit tests.
- Integration tests.
- HTTP handler tests.
- Router and authorization integration tests.

Do not implement endpoints as isolated HTTP handlers containing SQL queries or business logic.

Do not leave placeholder methods, TODO implementations, fake success responses, or incomplete routes.

After each feature, run the relevant tests and resolve failures before moving on.

---

# 2. Project overview

TeamFlow is a multi-tenant project management application.

Organizations can create projects, manage tasks, assign tasks to members, track progress, and collaborate through comments and activity history.

The application is intended to demonstrate production-oriented backend engineering concepts, including:

- REST API development.
- PostgreSQL database design.
- Relational integrity and constraints.
- Database migrations.
- Multi-tenant architecture.
- Authentication and authorization.
- Role-based access control.
- Repository and service patterns.
- Transaction management.
- Input validation.
- Error handling.
- Integration testing.
- Performance optimization.
- Background processing.
- Caching and reliability.

The application should remain a modular monolith rather than being split into microservices.

---

# 3. Technology stack

Use the existing dependencies wherever possible.

| Area | Technology |
|---|---|
| Language | Go 1.25.6 |
| HTTP router | Chi v5 |
| Database | PostgreSQL 17 |
| PostgreSQL driver | pgx/v5 |
| Migrations | Goose |
| Authentication | JWT |
| Password hashing | Argon2id |
| Containerization | Docker |
| Local database | Docker Compose |
| Testing | Go testing package |
| Logging | Standard Go logging / existing project logger |
| API documentation | OpenAPI |
| Future caching | Redis |
| Future background jobs | Asynq |

Do not introduce an ORM.

Continue using pgx and explicit SQL queries.

Do not introduce a new dependency unless it provides a meaningful benefit and is compatible with the current architecture.

---

# 4. Existing architecture

TeamFlow follows a layered architecture.

The primary request flow is:

HTTP Request → Router → Middleware → Handler → Service → Repository → PostgreSQL

The response follows the reverse path.

## 4.1 Directory structure

The existing project follows this structure:

```text
teamflow-api/
│
├── cmd/
│   └── api/
│       └── main.go
│
├── internal/
│   ├── auth/
│   │
│   ├── config/
│   │
│   ├── database/
│   │
│   ├── handler/
│   │
│   ├── middleware/
│   │
│   ├── repository/
│   │
│   ├── server/
│   │
│   └── service/
│
├── migrations/
│
├── docker-compose.yml
├── go.mod
├── go.sum
└── README.md
```

Preserve the existing structure.

Add files within the appropriate packages rather than creating an entirely different project organization.

For example:

```text
internal/
├── handler/
│   ├── auth_handler.go
│   ├── user_handler.go
│   ├── organization_handler.go
│   ├── project_handler.go
│   ├── task_handler.go
│   ├── comment_handler.go
│   └── invitation_handler.go
│
├── repository/
│   ├── user_repository.go
│   ├── organization_repository.go
│   ├── project_repository.go
│   ├── task_repository.go
│   ├── comment_repository.go
│   └── invitation_repository.go
│
├── service/
│   ├── auth_service.go
│   ├── user_service.go
│   ├── organization_service.go
│   ├── project_service.go
│   ├── task_service.go
│   ├── comment_service.go
│   └── invitation_service.go
│
└── server/
    └── router.go
```

These are suggested filenames, not instructions to rename existing files.

## 4.2 Repository layer

Repositories are responsible exclusively for database access.

Responsibilities:

- Execute SQL queries.
- Insert, retrieve, update, and delete records.
- Map database results into Go models.
- Handle database-specific errors.
- Return domain-relevant repository errors where appropriate.

Repositories must not:

- Validate HTTP requests.
- Read JWT claims.
- Make authorization decisions.
- Return HTTP status codes.
- Contain business rules.

Use context-aware pgx operations.

For example:

```go
func (r *ProjectRepository) CreateProject(
    ctx context.Context,
    project Project,
) (*Project, error)
```

Use `QueryRow`, `Query`, and `Exec` appropriately.

Use `RETURNING` when an operation needs the inserted or updated database record.

Wrap errors with context:

```go
return nil, fmt.Errorf("failed to create project: %w", err)
```

Use `errors.Is` and `errors.As` when checking wrapped errors.

## 4.3 Service layer

Services contain application business logic.

Responsibilities:

- Validate business rules.
- Validate required fields.
- Apply defaults.
- Coordinate repository operations.
- Enforce business-level authorization where appropriate.
- Translate repository errors into meaningful service errors.
- Coordinate transactions when an operation spans multiple database actions.

Services should not know about HTTP request or response objects.

Example:

```go
func (s *ProjectService) CreateProject(
    ctx context.Context,
    organizationID string,
    name string,
    description string,
) (*repository.Project, error)
```

Use sentinel errors for expected business failures.

Examples:

```go
var ErrProjectNotFound = errors.New("project not found")
var ErrTaskNotFound = errors.New("task not found")
var ErrInvalidInput = errors.New("invalid input")
var ErrInsufficientPermissions = errors.New("insufficient permissions")
```

Preserve existing errors and naming conventions where already implemented.

## 4.4 Handler layer

Handlers are responsible for HTTP concerns.

Responsibilities:

- Parse URL parameters.
- Decode JSON request bodies.
- Validate basic request structure.
- Call services.
- Map errors to appropriate HTTP status codes.
- Return consistent JSON responses.

Handlers should not execute SQL or contain substantial business logic.

Use the existing response conventions in the project.

Do not introduce a new response envelope if the existing API already uses another convention.

## 4.5 Router

The router should primarily map endpoints to handlers and attach the appropriate middleware.

It should not construct repositories or services.

Dependencies must be injected into the router.

## 4.6 Dependency injection

The application composition root is `cmd/api/main.go`.

Construct dependencies there:

1. Load configuration.
2. Initialize the PostgreSQL connection pool.
3. Initialize repositories.
4. Initialize services.
5. Initialize handlers.
6. Construct the router with the required dependencies.
7. Start the HTTP server.

Example of the existing architectural approach:

```go
userRepository := repository.NewUserRepository(pool)
organizationRepository := repository.NewOrganizationRepository(pool)
projectRepository := repository.NewProjectRepository(pool)

userService := service.NewUserService(userRepository)
organizationService := service.NewOrganizationService(organizationRepository)
projectService := service.NewProjectService(projectRepository)

userHandler := handler.NewUserHandler(userService)
projectHandler := handler.NewProjectHandler(projectService)

router := server.NewRouter(
    pool,
    userHandler,
    projectHandler,
    organizationService,
    jwtSecret,
)
```

This is illustrative. Preserve the actual constructor signatures and dependency structure already present in the repository.

---

# 5. Database architecture and conventions

PostgreSQL is the primary source of truth.

Use a shared-schema multi-tenant architecture.

Multiple organizations share the same database and tables, with organization ownership enforced through `organization_id`.

## 5.1 Database connection

The application uses `pgxpool.Pool`.

The existing database package exposes:

```go
database.NewPostgresPool(ctx, databaseURL)
```

Preserve its connection configuration and health-check behavior.

The local PostgreSQL container uses:

```yaml
services:
  postgres:
    image: postgres:17-alpine
    container_name: teamflow-postgres
    restart: unless-stopped
    environment:
      POSTGRES_USER: teamflow
      POSTGRES_PASSWORD: teamflow_dev_password
      POSTGRES_DB: teamflow
    ports:
      - "5433:5432"
    volumes:
      - postgres_data:/var/lib/postgresql/data
```

Local database URL:

```bash
DATABASE_URL="postgres://teamflow:teamflow_dev_password@127.0.0.1:5433/teamflow?sslmode=disable"
```

Never hardcode production credentials.

## 5.2 Migration conventions

Use Goose migrations.

Every new table or schema change must have a migration.

Migration filenames should follow the existing timestamp-based naming convention.

Example:

```text
20261219130000_create_comments_table.sql
```

Every migration must include both Up and Down sections.

Example:

```sql
-- +goose Up

CREATE TABLE example (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid()
);

-- +goose Down

DROP TABLE example;
```

Use transactions where appropriate.

For PL/pgSQL functions and triggers, use Goose statement delimiters where necessary.

Do not modify already-applied migrations to change an existing schema. Create new migrations instead.

## 5.3 UUIDs

Use PostgreSQL-generated UUIDs:

```sql
id UUID PRIMARY KEY DEFAULT gen_random_uuid()
```

Use `pgtype.UUID` in repository models.

## 5.4 Timestamps

Use:

```sql
created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
```

The project already has a shared `update_updated_at()` trigger function.

Reuse it for tables that need automatic `updated_at` updates.

Do not create duplicate trigger functions.

## 5.5 Tenant isolation

Every organization-owned record must be scoped by `organization_id`.

For example:

```sql
SELECT *
FROM projects
WHERE organization_id = $1
  AND id = $2;
```

Never retrieve an organization-owned resource using only its UUID when the organization context is available.

For tasks, also scope operations by `project_id`.

Example:

```sql
SELECT *
FROM tasks
WHERE organization_id = $1
  AND project_id = $2
  AND id = $3;
```

Tenant isolation must be enforced in repositories, not merely in handlers or middleware.

## 5.6 Relational integrity

Use foreign keys, unique constraints, check constraints, and indexes to enforce important invariants.

Do not rely exclusively on application-level validation.

For relationships between organization-owned records, use composite foreign keys where appropriate.

This prevents accidentally linking records belonging to different organizations.

## 5.7 Nullable columns

Use pgx nullable types when a PostgreSQL column allows NULL.

Examples:

```go
AssigneeID pgtype.UUID
DueDate    pgtype.Timestamptz
```

Their `Valid` fields determine whether a value is present.

Follow the existing Project model convention for nullable descriptions, where a Go `string` represents an empty description.

---

# 6. Existing database schema

The following schema has already been established.

Do not recreate these tables or duplicate their migrations.

## 6.1 Users

```sql
CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email VARCHAR(255) NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    full_name VARCHAR(255) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
```

An `updated_at` trigger is already configured.

## 6.2 Organizations

The organizations table contains:

- UUID primary key.
- Organization name.
- Unique slug.
- Creation and update timestamps.

Inspect the actual migration for exact column names and constraints.

## 6.3 Organization memberships

The `organization_members` table connects users to organizations.

Its established design includes:

- `organization_id`.
- `user_id`.
- `role`, defaulting to `member`.
- `joined_at`.
- Composite primary key `(organization_id, user_id)`.
- Foreign keys to organizations and users.
- Cascading deletes.

This table is central to organization authorization.

## 6.4 Projects

Existing schema:

```sql
CREATE TABLE projects (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL
        REFERENCES organizations(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL,
    description VARCHAR(500),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT unique_project_name_per_organization
        UNIQUE (organization_id, name)
);
```

An additional composite unique constraint exists:

```sql
UNIQUE (organization_id, id)
```

This allows tasks to reference a project while guaranteeing that the project belongs to the same organization.

An `updated_at` trigger is already configured.

## 6.5 Tasks

The tasks migration has already been created and successfully applied.

**Do not recreate this migration or create a duplicate tasks table.**

The existing schema:

```sql
CREATE TABLE tasks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL,
    project_id UUID NOT NULL,
    title VARCHAR(255) NOT NULL,
    description TEXT,
    status VARCHAR(20) NOT NULL DEFAULT 'todo',
    priority VARCHAR(20) NOT NULL DEFAULT 'medium',
    assignee_id UUID,
    due_date TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT tasks_valid_status
        CHECK (
            status IN (
                'todo',
                'in_progress',
                'in_review',
                'completed',
                'cancelled'
            )
        ),

    CONSTRAINT tasks_valid_priority
        CHECK (
            priority IN (
                'low',
                'medium',
                'high',
                'urgent'
            )
        ),

    CONSTRAINT tasks_project_organization_fk
        FOREIGN KEY (organization_id, project_id)
        REFERENCES projects (organization_id, id)
        ON DELETE CASCADE,

    CONSTRAINT tasks_assignee_organization_fk
        FOREIGN KEY (organization_id, assignee_id)
        REFERENCES organization_members (organization_id, user_id)
        ON DELETE SET NULL (assignee_id)
);
```

Existing indexes:

```sql
CREATE INDEX idx_tasks_organization_project
ON tasks (organization_id, project_id);

CREATE INDEX idx_tasks_assignee
ON tasks (organization_id, assignee_id)
WHERE assignee_id IS NOT NULL;

CREATE INDEX idx_tasks_status
ON tasks (organization_id, project_id, status);
```

An `updated_at` trigger is also configured.

The composite assignee foreign key ensures that a task cannot be assigned to someone who is not a member of its organization.

---

# 7. Existing authentication and authorization

Authentication and organization-level authorization are already implemented.

Preserve the current implementations.

## 7.1 Password hashing

Passwords are hashed using Argon2id.

The existing configuration includes:

- 16-byte random salt.
- Memory: 65536.
- Iterations: 1.
- Parallelism: 2.

Never store plaintext passwords or return password hashes in API responses.

## 7.2 JWT authentication

The existing JWT implementation uses:

- HS256 signing.
- `teamflow-api` issuer.
- User UUID as the subject.
- 15-minute expiration.
- Explicit valid signing-method verification.

The JWT should contain only essential identity information.

Organization memberships and permissions must not be embedded as the source of truth in the token.

## 7.3 Authentication middleware

The existing middleware:

- Reads the `Authorization` header.
- Expects a Bearer token.
- Validates the JWT.
- Extracts the subject.
- Places the authenticated user ID into the request context.

Existing helpers include:

```go
ContextWithUserID(...)
GetUserID(...)
```

Preserve these helpers.

## 7.4 Organization authorization

The existing architecture separates authentication from organization authorization.

The authentication middleware establishes the user identity.

The organization authorization middleware checks whether the authenticated user has permission to perform a particular action in the organization.

Example:

```go
r.With(
    customMiddleware.OrganizationAuthMiddleware(
        organizationService,
        "update",
    ),
).Put("/projects/{project_id}", projectHandler.UpdateProject)
```

The organization ID is obtained from the URL, not from the JWT.

The existing authorization service exposes the equivalent of:

```go
AuthorizeAction(ctx, userID, organizationID, action)
```

It checks organization membership and the permissions map.

Current middleware behavior:

| Situation | HTTP status |
|---|---:|
| Missing or invalid authentication | 401 |
| Missing organization URL parameter | 400 |
| User is not a member | 403 |
| Insufficient permissions | 403 |
| Unexpected authorization error | 500 |

Membership and permission checks must remain server-side.

Do not bypass organization authorization when adding routes.

Use the existing roles and permission map. Do not silently introduce new roles or change existing permission assignments.

---

# 8. Existing endpoints and implementation status

The following routes and features have already been established.

The AI agent must inspect their exact implementations before changing anything.

| Feature | Endpoint | Status |
|---|---|---|
| Health | `GET /health` | Implemented |
| Hello | `GET /hello` | Implemented |
| Slow request | `GET /slow` | Development/testing route |
| Registration | `POST /auth/register` | Implemented |
| Login | `POST /auth/login` | Inspect current implementation |
| Profile | `GET /profile` | Protected route implemented |
| Project creation | `POST /organizations/{organization_id}/projects` | Implemented |
| Project listing | `GET /organizations/{organization_id}/projects` | Implemented |
| Project retrieval | `GET /organizations/{organization_id}/projects/{project_id}` | Implemented |
| Project update | `PUT /organizations/{organization_id}/projects/{project_id}` | Implemented |
| Project deletion | `DELETE /organizations/{organization_id}/projects/{project_id}` | Implemented |

Project creation, updating, and deletion have been integrated with organization authorization.

The project repository, service, handler, and router tests have been implemented.

Do not duplicate these features.

Where an existing endpoint is incomplete, improve the existing implementation rather than introducing a second endpoint for the same operation.

---

# 9. Required endpoint implementation

Implement the remaining functionality in logical modules.

All organization-owned endpoints must be authenticated and protected by organization authorization.

Use the established route structure:

```text
/organizations/{organization_id}/...
```

The following endpoint catalog defines the intended API surface.

Some endpoints may already exist. Verify before implementing.

## 9.1 Authentication and users

### Registration

```http
POST /auth/register
```

Request:

```json
{
  "email": "john@example.com",
  "password": "securePassword123",
  "full_name": "John Doe"
}
```

Expected behavior:

- Validate required fields.
- Validate email format.
- Enforce the existing password length requirement.
- Hash the password with Argon2id.
- Reject duplicate email addresses.
- Create the user.
- Never return password hashes.

Suggested response: `201 Created`.

### Login

```http
POST /auth/login
```

Request:

```json
{
  "email": "john@example.com",
  "password": "securePassword123"
}
```

Expected behavior:

- Retrieve user by email.
- Verify password hash.
- Return a signed access token.
- Return a generic invalid-credentials error for incorrect email or password.

Suggested response:

```json
{
  "access_token": "jwt-token",
  "token_type": "Bearer",
  "expires_in": 900
}
```

Preserve the existing JWT conventions.

### Current user profile

```http
GET /profile
```

Authentication required.

Return the authenticated user's public profile.

Do not expose password hashes or internal authentication data.

### Update profile

```http
PUT /profile
```

Request:

```json
{
  "full_name": "John Updated Doe"
}
```

Allow updating appropriate profile fields.

Do not allow users to modify protected identifiers or privilege-related fields through this endpoint.

### Change password

```http
PUT /profile/password
```

Request:

```json
{
  "current_password": "oldPassword123",
  "new_password": "newPassword123"
}
```

Verify the current password before updating the hash.

Apply the existing password policy.

Do not return the password or hash.

If refresh-token functionality is introduced, account for token revocation when passwords change.

### Authentication extension: refresh tokens and logout

Inspect the current authentication implementation first.

If refresh tokens are not implemented, design and implement a secure refresh-token mechanism.

Intended endpoints:

```http
POST /auth/refresh
POST /auth/logout
```

Requirements:

- Short-lived access tokens.
- Secure, high-entropy refresh tokens.
- Store only hashes of refresh tokens.
- Support token rotation.
- Revoke refresh tokens on logout.
- Prevent reuse of rotated or revoked tokens.
- Associate refresh tokens with the owning user.
- Use database transactions for rotation and revocation.
- Avoid storing sensitive token material in logs.

Create a new migration for refresh-token storage if necessary.

Do not replace the existing JWT authentication implementation unnecessarily.

---

## 9.2 Organizations

Organizations provide the tenant boundary for the application.

Implement any missing operations.

### Create organization

```http
POST /organizations
```

Request:

```json
{
  "name": "Acme Technologies",
  "slug": "acme-technologies"
}
```

Expected behavior:

- Validate name and slug.
- Ensure slug uniqueness.
- Create the organization.
- Automatically add the creating user as an organization member with the appropriate administrative role.
- Use a transaction so organization creation and membership creation either both succeed or both fail.

### List my organizations

```http
GET /organizations
```

Return organizations the authenticated user belongs to.

Do not return organizations belonging to other users.

### Get organization

```http
GET /organizations/{organization_id}
```

Require membership and the appropriate read permission.

### Update organization

```http
PUT /organizations/{organization_id}
```

Request:

```json
{
  "name": "Acme Technologies Updated"
}
```

Only authorized members should be able to update organization details.

### Delete organization

```http
DELETE /organizations/{organization_id}
```

Restrict this operation to the role currently authorized by the application's permission model.

Use existing cascading relationships appropriately.

---

## 9.3 Organization memberships

Membership management is essential to multi-tenant authorization.

### List members

```http
GET /organizations/{organization_id}/members
```

Return the organization's members.

Include appropriate public user information and membership roles.

Never return password hashes.

### Get member

```http
GET /organizations/{organization_id}/members/{user_id}
```

Retrieve a specific member.

### Update member role

```http
PUT /organizations/{organization_id}/members/{user_id}/role
```

Request:

```json
{
  "role": "admin"
}
```

Expected behavior:

- Validate the requested role against supported roles.
- Ensure the requesting user has permission.
- Prevent unauthorized privilege escalation.
- Prevent removing or demoting the last required administrator.
- Do not allow users to assign roles they are not permitted to grant.

### Remove member

```http
DELETE /organizations/{organization_id}/members/{user_id}
```

Expected behavior:

- Require the appropriate permission.
- Prevent removal of the last required administrator.
- Remove the membership.
- Account for assigned tasks through the existing database foreign-key behavior.

### Leave organization

```http
DELETE /organizations/{organization_id}/members/me
```

Allow an authenticated member to leave an organization, subject to the same last-administrator protection.

---

## 9.4 Organization invitations

Introduce invitations so organization administrators can invite users who do not yet belong to the organization.

This requires a new migration.

Suggested table:

```sql
CREATE TABLE organization_invitations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL
        REFERENCES organizations(id) ON DELETE CASCADE,
    email VARCHAR(255) NOT NULL,
    role VARCHAR(50) NOT NULL DEFAULT 'member',
    token_hash TEXT NOT NULL UNIQUE,
    invited_by UUID NOT NULL REFERENCES users(id),
    expires_at TIMESTAMPTZ NOT NULL,
    accepted_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    UNIQUE (organization_id, email)
);
```

Review and improve this schema as necessary.

Do not store raw invitation tokens.

### Invite member

```http
POST /organizations/{organization_id}/invitations
```

Request:

```json
{
  "email": "newuser@example.com",
  "role": "member"
}
```

Expected behavior:

- Require invitation permission.
- Validate the email and requested role.
- Prevent duplicate active invitations.
- Generate a cryptographically secure token.
- Store only its hash.
- Set an expiration date.
- Return an invitation identifier and appropriate delivery information.

Actual email delivery may be deferred if no email provider exists. Structure the application so that delivery can later be handled by a background job.

### List invitations

```http
GET /organizations/{organization_id}/invitations
```

Allow authorized administrators to view invitations.

### Revoke invitation

```http
DELETE /organizations/{organization_id}/invitations/{invitation_id}
```

Revoke an active invitation.

### Accept invitation

```http
POST /invitations/accept
```

Request:

```json
{
  "token": "raw-invitation-token"
}
```

Expected behavior:

- Require authentication.
- Hash and validate the supplied token.
- Check expiration and revocation.
- Verify the authenticated user's email matches the invited email.
- Create organization membership.
- Mark the invitation as accepted.
- Use a transaction to ensure consistency.

---

## 9.5 Projects

Project CRUD already exists.

Preserve the current implementation.

Required route catalog:

```http
POST   /organizations/{organization_id}/projects
GET    /organizations/{organization_id}/projects
GET    /organizations/{organization_id}/projects/{project_id}
PUT    /organizations/{organization_id}/projects/{project_id}
DELETE /organizations/{organization_id}/projects/{project_id}
```

Existing project model:

```go
type Project struct {
    ID             pgtype.UUID
    OrganizationID pgtype.UUID
    Name           string
    Description    string
    CreatedAt      pgtype.Timestamptz
    UpdatedAt      pgtype.Timestamptz
}
```

Existing repository operations:

```go
CreateProject(...)
GetProjectByID(...)
ListProjects(...)
UpdateProject(...)
DeleteProject(...)
```

Project queries must always be scoped by organization ID.

The project name must remain unique within an organization.

---

## 9.6 Tasks

Task management is the next major module.

The tasks database migration has already been applied.

The Go task model and repository constructor have been started.

The existing model:

```go
type Task struct {
    ID             pgtype.UUID
    OrganizationID pgtype.UUID
    ProjectID      pgtype.UUID
    Title          string
    Description    string
    Status         string
    Priority       string
    AssigneeID     pgtype.UUID
    DueDate        pgtype.Timestamptz
    CreatedAt      pgtype.Timestamptz
    UpdatedAt      pgtype.Timestamptz
}
```

Existing declarations:

```go
var ErrTaskNotFound = errors.New("task not found")

type TaskRepository struct {
    pool *pgxpool.Pool
}

func NewTaskRepository(pool *pgxpool.Pool) *TaskRepository
```

A `CreateTask` repository method has also been started.

Inspect and complete this implementation rather than replacing the file.

### Task statuses

Supported values:

- `todo`
- `in_progress`
- `in_review`
- `completed`
- `cancelled`

### Task priorities

Supported values:

- `low`
- `medium`
- `high`
- `urgent`

### Create task

```http
POST /organizations/{organization_id}/projects/{project_id}/tasks
```

Request:

```json
{
  "title": "Implement authentication",
  "description": "Complete JWT authentication and authorization",
  "status": "todo",
  "priority": "high",
  "assignee_id": "user-uuid",
  "due_date": "2027-01-15T12:00:00Z"
}
```

Expected behavior:

- Validate title.
- Validate status.
- Validate priority.
- Apply defaults when status or priority is omitted.
- Verify the project belongs to the organization.
- Verify the assignee belongs to the organization.
- Permit tasks without an assignee.
- Permit tasks without a due date.
- Return the created task.

Default values:

```text
status = todo
priority = medium
```

### List tasks

```http
GET /organizations/{organization_id}/projects/{project_id}/tasks
```

Support filtering and pagination.

Suggested query parameters:

```text
?status=in_progress
?priority=high
?assignee_id=uuid
?search=authentication
?limit=20
?offset=0
```

Support combinations of filters.

Requirements:

- Always scope by organization and project.
- Validate filter values.
- Apply sensible pagination defaults.
- Enforce a maximum page size.
- Use parameterized SQL.
- Avoid building SQL with untrusted string concatenation.
- Return a stable ordering, preferably newest first or a clearly documented ordering.

### Get task

```http
GET /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}
```

Retrieve one task.

Always verify the organization and project scope.

### Update task

```http
PUT /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}
```

Request:

```json
{
  "title": "Implement complete authentication",
  "description": "Include refresh-token rotation",
  "status": "in_progress",
  "priority": "urgent",
  "assignee_id": "user-uuid",
  "due_date": "2027-01-20T12:00:00Z"
}
```

Expected behavior:

- Validate all supplied values.
- Verify the task belongs to the specified project and organization.
- Verify the new assignee is an organization member.
- Allow clearing an assignee.
- Allow clearing a due date.
- Update the timestamp through the existing database trigger.

Important: Design request handling so omitted fields and explicit `null` values can be distinguished where necessary. A plain string or pointer alone may not be sufficient for all update semantics.

### Delete task

```http
DELETE /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}
```

Delete the task.

Return `204 No Content` on success.

### Additional task operations

Implement these as useful dedicated operations rather than forcing clients to update unrelated task fields.

```http
PATCH /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/status
PATCH /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/assignee
PATCH /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/priority
```

Example status request:

```json
{
  "status": "completed"
}
```

Example assignment request:

```json
{
  "assignee_id": "user-uuid"
}
```

These operations must reuse service validation and repository methods where appropriate.

---

## 9.7 Task comments

Implement comments to support collaboration on tasks.

Introduce a new migration.

Suggested schema:

```sql
CREATE TABLE task_comments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL,
    task_id UUID NOT NULL,
    user_id UUID NOT NULL REFERENCES users(id),
    content TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT task_comments_task_fk
        FOREIGN KEY (organization_id, task_id)
        REFERENCES tasks (organization_id, id)
        ON DELETE CASCADE
);
```

Add a composite unique constraint to `tasks (organization_id, id)` if it does not already exist. Inspect the existing migrations before doing so.

Create an appropriate index for retrieving comments by task and creation time.

### Create comment

```http
POST /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/comments
```

Request:

```json
{
  "content": "Authentication implementation is ready for review."
}
```

The authenticated user should be recorded as the comment author.

### List comments

```http
GET /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/comments
```

Return comments in chronological order.

Support pagination if appropriate.

### Update comment

```http
PUT /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/comments/{comment_id}
```

Only the author or a specifically authorized administrator should be allowed to edit the comment.

### Delete comment

```http
DELETE /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/comments/{comment_id}
```

Enforce author/admin permissions.

Ensure all comment queries are scoped by organization and task.

---

## 9.8 Activity history

Introduce activity tracking to provide an audit trail of important actions.

Examples:

- Project created.
- Project updated.
- Task created.
- Task assigned.
- Task status changed.
- Task priority changed.
- Task completed.
- Comment added.
- Member invited.
- Member removed.

Suggested schema:

```sql
CREATE TABLE organization_activities (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organization_id UUID NOT NULL
        REFERENCES organizations(id) ON DELETE CASCADE,
    actor_id UUID REFERENCES users(id) ON DELETE SET NULL,
    entity_type VARCHAR(50) NOT NULL,
    entity_id UUID NOT NULL,
    action VARCHAR(100) NOT NULL,
    metadata JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
```

Add useful indexes:

- `(organization_id, created_at DESC)`
- `(organization_id, entity_type, entity_id)`

### List organization activity

```http
GET /organizations/{organization_id}/activities
```

Support pagination and optional filtering by entity type, actor, and action.

### List project activity

```http
GET /organizations/{organization_id}/projects/{project_id}/activities
```

Return activity associated with a project and its tasks.

### List task activity

```http
GET /organizations/{organization_id}/projects/{project_id}/tasks/{task_id}/activities
```

Record activities when important operations occur.

**Consistency requirement:** If a business operation and its activity record must succeed or fail together, persist both within the same database transaction.

Do not introduce a distributed event system or microservices for this feature.

---

# 10. API response conventions

Inspect the existing response format before changing anything.

All endpoints should follow consistent response behavior.

Suggested error response:

```json
{
  "error": "task not found"
}
```

Suggested paginated response:

```json
{
  "data": [],
  "pagination": {
    "limit": 20,
    "offset": 0,
    "total": 100
  }
}
```

Use appropriate HTTP status codes.

| Status | Usage |
|---|---|
| 200 | Successful retrieval or update |
| 201 | Successful resource creation |
| 204 | Successful deletion |
| 400 | Invalid request or malformed input |
| 401 | Missing or invalid authentication |
| 403 | Insufficient permissions |
| 404 | Resource not found |
| 409 | Resource conflict |
| 422 | Semantically invalid input, if consistent with existing conventions |
| 500 | Unexpected server error |

Do not leak:

- SQL error messages.
- Database credentials.
- Password hashes.
- JWT signing secrets.
- Internal stack traces.

Log useful internal error context without exposing it to API clients.

---

# 11. Error handling conventions

Use sentinel errors for predictable failures.

Examples:

```go
var ErrTaskNotFound = errors.New("task not found")
var ErrTaskAlreadyExists = errors.New("task already exists")
var ErrInvalidTaskStatus = errors.New("invalid task status")
var ErrInvalidTaskPriority = errors.New("invalid task priority")
```

Use PostgreSQL error codes when translating database errors.

The existing project has a helper equivalent to:

```go
IsUniqueViolation(err)
```

It detects PostgreSQL unique-constraint violations using SQLSTATE `23505`.

Reuse it rather than implementing duplicate error detection.

Map expected failures at the service or handler boundary.

Unexpected database errors should remain internal errors and must not be returned verbatim to clients.

---

# 12. Testing requirements

Testing is a critical part of this project.

Do not consider a feature complete simply because the server starts or a successful request works.

Follow the existing test structure and conventions.

The project already uses Go's standard testing package.

Inspect existing test helpers before introducing new ones.

## 12.1 Repository tests

Repository tests should use a real PostgreSQL test database, following the existing integration-test setup.

Test:

- Successful inserts.
- Successful retrieval.
- Updates.
- Deletes.
- Missing records.
- Unique constraint violations.
- Foreign-key violations.
- Invalid UUIDs.
- Nullable fields.
- Organization isolation.
- Project isolation.
- Database-generated IDs and timestamps.
- Filtering and pagination.
- Cascading behavior where relevant.

Do not mock PostgreSQL for tests intended to validate SQL behavior.

## 12.2 Service tests

Use fake or mock repository dependencies following existing project conventions.

Test:

- Valid input.
- Invalid input.
- Business defaults.
- Missing resources.
- Duplicate resources.
- Authorization-related business rules where applicable.
- Correct repository invocation.
- Repository error translation.
- Unexpected errors.

## 12.3 Handler tests

Use `httptest`.

Test:

- Successful responses.
- Invalid JSON.
- Missing fields.
- Invalid path parameters.
- Invalid query parameters.
- Correct HTTP status codes.
- Correct response bodies.
- Internal errors not leaking implementation details.

## 12.4 Router integration tests

Test the actual middleware and routing chain.

Particularly verify:

- Requests without JWT return 401.
- Invalid JWT returns 401.
- Organization membership is checked.
- Insufficient permissions return 403.
- Unexpected authorization errors return 500.
- Authorized requests reach the handler.
- Unauthorized requests never invoke the service.
- Correct organization and resource IDs reach the service.
- Update and delete operations require the appropriate permissions.

Preserve the existing fake organization authorizer and project service patterns where appropriate.

## 12.5 Test quality

Avoid tests that merely repeat implementation details.

Prefer behavior-focused tests.

Use table-driven tests for multiple validation and authorization scenarios.

Ensure test cleanup is reliable.

Run:

```bash
go test ./...
```

Also run:

```bash
go test -race ./...
```

Resolve all failures before considering the implementation complete.

---

# 13. Security requirements

Security must be considered at every layer.

Required practices:

1. Never store plaintext passwords.
2. Never expose password hashes.
3. Never trust organization IDs supplied by the client without authorization checks.
4. Scope every organization-owned database query.
5. Use parameterized SQL.
6. Validate UUIDs before passing them into repository operations.
7. Validate user-controlled enum values.
8. Prevent cross-organization assignments.
9. Prevent privilege escalation.
10. Avoid exposing internal database errors.
11. Avoid logging secrets or sensitive authentication material.
12. Apply request body size limits where appropriate.
13. Use appropriate server timeouts.
14. Prevent accidental modification of protected fields.
15. Ensure refresh and invitation tokens are securely generated and stored as hashes.

Do not implement authorization only in the frontend.

The backend must independently enforce all access restrictions.

---

# 14. Pagination, filtering, and search

Implement pagination for collection endpoints where it makes sense.

Use a consistent convention:

```text
limit
offset
```

Recommended defaults:

```text
limit = 20
offset = 0
maximum limit = 100
```

Validate negative values and unreasonable limits.

For task listing, support:

- Status.
- Priority.
- Assignee.
- Search by title.
- Pagination.

Use parameterized SQL and appropriate indexes.

Do not implement a complicated search engine or external search service at this stage.

PostgreSQL search capabilities are sufficient for the current project scope.

---

# 15. Transaction management

Use database transactions whenever multiple database operations must succeed or fail together.

Examples:

- Creating an organization and its initial membership.
- Accepting an invitation and creating membership.
- Rotating refresh tokens.
- Creating a business resource and its activity record.
- Any operation involving multiple related records that must remain consistent.

Use pgx transactions.

Follow a clear transaction lifecycle:

1. Begin transaction.
2. Execute required operations.
3. Roll back on failure.
4. Commit only after all operations succeed.

Do not put unrelated transaction logic in handlers.

Place orchestration in the service layer or use repository methods that accept a transaction-compatible interface where appropriate.

---

# 16. Logging and HTTP server

Preserve the existing HTTP server architecture.

The application already uses:

- Chi router.
- Chi Logger.
- Chi Recoverer.
- Graceful shutdown.
- Signal-aware context.
- HTTP server timeouts.

Existing timeout configuration:

```text
ReadHeaderTimeout: 5 seconds
ReadTimeout:       15 seconds
WriteTimeout:      30 seconds
IdleTimeout:       60 seconds
```

Preserve these unless there is a concrete reason to change them.

Keep `/health` operational.

Do not remove existing development/testing routes without understanding their use.

Use structured logging where already established.

---

# 17. Caching and CDN — explicitly deferred

**Do not implement Redis caching or CDN integration as part of this task.**

We will review and implement caching separately after the remaining database and API functionality has been completed.

Do not:

- Add Redis dependencies.
- Add Redis containers.
- Introduce caching middleware.
- Cache repository responses.
- Add CDN integrations.
- Introduce cache invalidation logic.

However, keep the architecture suitable for future caching.

In particular:

- Keep repository access isolated from handlers.
- Keep services responsible for application behavior.
- Avoid returning mutable shared state.
- Keep organization IDs in relevant service and repository method signatures.
- Use stable resource identifiers.
- Keep response structures predictable.
- Avoid designing endpoints that require unsafe cross-tenant cache sharing.

We will later decide which data should be cached, the cache keys, TTLs, invalidation strategy, and whether a CDN is appropriate for any public/static content.

---

# 18. API documentation

Inspect the existing project for OpenAPI documentation.

If it is not yet established, create or extend:

```text
api/openapi.yaml
```

Document:

- Every implemented endpoint.
- Request parameters.
- Request bodies.
- Response bodies.
- Authentication requirements.
- Authorization requirements.
- Error responses.
- Pagination and filters.

Keep documentation aligned with actual behavior.

Do not document endpoints that are not implemented.

---

# 19. Implementation order

Implement the remaining features in manageable phases.

Do not generate the entire application in one enormous change.

## Phase 1 — Complete task management

1. Review the existing Task model and repository.
2. Complete Task repository CRUD.
3. Add repository integration tests.
4. Implement Task service.
5. Add service tests.
6. Implement Task handlers.
7. Add handler tests.
8. Register Task routes.
9. Integrate organization authorization.
10. Wire dependencies in `main.go`.
11. Add router integration tests.
12. Implement filtering and pagination.
13. Implement status, priority, and assignment operations.

This phase is the immediate priority.

## Phase 2 — Complete organization functionality

1. Review existing organization implementation.
2. Complete organization CRUD where missing.
3. Complete membership listing and retrieval.
4. Implement role updates.
5. Implement member removal and leaving.
6. Add transaction and last-administrator safeguards.
7. Add tests for every operation.

## Phase 3 — Invitations

1. Create invitation migration.
2. Implement invitation repository.
3. Implement invitation service.
4. Implement invitation handlers.
5. Register invitation routes.
6. Implement invitation acceptance.
7. Add transaction and security safeguards.
8. Add tests.

## Phase 4 — Comments

1. Create comments migration.
2. Implement comment repository.
3. Implement comment service.
4. Implement comment handlers.
5. Register routes.
6. Implement author/admin authorization.
7. Add tests.

## Phase 5 — Activity history

1. Create activity migration.
2. Implement activity repository.
3. Integrate activity recording into relevant business operations.
4. Implement activity listing endpoints.
5. Add tests.
6. Verify transaction consistency.

## Phase 6 — Authentication enhancements

1. Review existing authentication.
2. Implement profile updates if missing.
3. Implement password changes.
4. Implement refresh tokens if missing.
5. Implement logout and revocation.
6. Add security-focused tests.

## Phase 7 — Final integration

1. Review all routes.
2. Verify dependency injection.
3. Verify authorization coverage.
4. Verify tenant isolation.
5. Verify migrations can be applied from a clean database.
6. Verify migration rollback behavior.
7. Run all tests.
8. Run race tests.
9. Review API documentation.
10. Update README with setup and usage instructions.

---

# 20. Important architectural rules

These rules are mandatory.

### Rule 1: No business logic in handlers

Handlers should remain thin.

### Rule 2: No SQL in services or handlers

All database access belongs in repositories.

### Rule 3: No HTTP concerns in repositories

Repositories should not know about status codes or HTTP requests.

### Rule 4: Every tenant-owned query must be scoped

Never rely exclusively on middleware for tenant isolation.

### Rule 5: Preserve constructor-based dependency injection

Construct dependencies in `main.go` and inject them into the router.

### Rule 6: Preserve existing middleware layering

Authentication must establish identity before organization authorization is evaluated.

### Rule 7: Keep database constraints meaningful

Use PostgreSQL to enforce important relational and data-integrity rules.

### Rule 8: Use explicit error handling

Do not swallow errors or convert every failure into a generic success response.

### Rule 9: Write tests for every layer

A feature is incomplete until its repository, service, handler, and relevant router behavior have been tested.

### Rule 10: Avoid unnecessary abstractions

Do not introduce interfaces, factories, generic repositories, or elaborate frameworks unless they solve a real problem in this application.

### Rule 11: Preserve the existing codebase

Do not rename established packages, constructors, methods, or error types without a compelling reason.

### Rule 12: Keep the implementation understandable

Prefer clear, idiomatic Go over overly clever abstractions.

---

# 21. Expected final deliverables

At completion, the project should have:

- Complete authentication and user endpoints.
- Organization management.
- Organization membership management.
- Organization invitations.
- Project CRUD.
- Task CRUD.
- Task assignment.
- Task status and priority updates.
- Task filtering, searching, and pagination.
- Task comments.
- Activity history.
- Secure multi-tenant authorization.
- Database migrations for all new schema.
- Repository implementations.
- Service implementations.
- Handler implementations.
- Router integration.
- Dependency injection in `main.go`.
- Comprehensive automated tests.
- Updated OpenAPI documentation.
- Updated README.

The application must start successfully and operate against the existing PostgreSQL database.

All existing functionality must continue to work.

---

# 22. How to work with this specification

Do not implement everything in one unreviewable code dump.

Work phase by phase.

At the beginning, report:

1. Current project structure.
2. Existing features discovered.
3. Incomplete features discovered.
4. Files that need modification.
5. New files that need creation.
6. Existing migrations that must be preserved.
7. Any architectural inconsistencies or security concerns.

Then begin Phase 1.

For every implementation phase:

- Explain the design briefly.
- List the files to create or modify.
- Implement the migration if required.
- Implement the repository.
- Implement the service.
- Implement the handler.
- Register the routes.
- Wire the dependencies.
- Write the tests.
- Run the tests.
- Report the results.
- Summarize the important design decisions.

Do not move to the next phase while the current phase has unresolved failures.

If an implementation decision would substantially change the architecture, explain the trade-off before proceeding.

If a requirement is ambiguous, inspect the existing implementation first. Ask for clarification only when the ambiguity cannot be resolved safely from the codebase.

---

# 23. Definition of done

The implementation is complete when:

- All required endpoints are implemented.
- All new database migrations apply successfully.
- Existing migrations remain intact.
- Existing features continue working.
- Repository methods enforce tenant scoping.
- Service methods enforce business rules.
- Handlers return correct HTTP responses.
- Middleware protects the required routes.
- Dependencies are correctly injected.
- Tests pass.
- No unfinished placeholders remain.
- OpenAPI documentation matches the implementation.
- The codebase remains consistent with the established Go architecture.

**Final instruction:** Treat this as an extension of an existing backend engineering project, not an opportunity to redesign it. The goal is a maintainable, secure, production-oriented Go API whose architecture is understandable and whose behavior is thoroughly tested.