GO ?= go
GOOSE ?= goose
MIGRATIONS_DIR ?= migrations
COMPOSE_DEV := docker compose -f docker-compose.yml
COMPOSE_PROD_MANAGED := docker compose -f docker-compose.prod.yml
COMPOSE_PROD_SELF_HOSTED := docker compose -f docker-compose.prod.yml -f docker-compose.prod.self-hosted.yml

.PHONY: help vet test test-race build tidy fmt-check migrate-up migrate-status migrate-down docker-build docker-build-migrate compose-up compose-down

help:
	@echo "Available targets:"
	@echo "  vet                  Run go vet across all packages"
	@echo "  test                 Run uncached Go tests"
	@echo "  test-race            Run uncached Go tests with the race detector"
	@echo "  build                Build API and worker binaries into bin/"
	@echo "  tidy                 Run go mod tidy"
	@echo "  migrate-up           Apply Goose migrations using DATABASE_URL"
	@echo "  migrate-status       Print Goose migration status"
	@echo "  migrate-down         Roll back the latest Goose migration"
	@echo "  docker-build         Build the hardened API/worker Docker image"
	@echo "  docker-build-migrate Build the Goose database migration Docker image"
	@echo "  compose-up           Start local postgres and redis services"
	@echo "  compose-down         Stop local Docker Compose services"

vet:
	$(GO) vet ./...

test:
	$(GO) test -count=1 ./...

test-race:
	$(GO) test -race -count=1 ./...

build:
	mkdir -p bin
	$(GO) build -o bin/api ./cmd/api
	$(GO) build -o bin/worker ./cmd/worker

tidy:
	$(GO) mod tidy

fmt-check:
	@test -z "$$(gofmt -l .)" || (echo "Files need gofmt:" && gofmt -l . && exit 1)

migrate-up:
	$(GOOSE) -dir $(MIGRATIONS_DIR) postgres "$${DATABASE_URL:?DATABASE_URL is required}" up

migrate-status:
	$(GOOSE) -dir $(MIGRATIONS_DIR) postgres "$${DATABASE_URL:?DATABASE_URL is required}" status

migrate-down:
	$(GOOSE) -dir $(MIGRATIONS_DIR) postgres "$${DATABASE_URL:?DATABASE_URL is required}" down

docker-build:
	docker build -t teamflow-api:local .

docker-build-migrate:
	docker build --target migrate -t teamflow-migrate:local .

compose-up:
	$(COMPOSE_DEV) up -d postgres redis

compose-down:
	$(COMPOSE_DEV) down
