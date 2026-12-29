# syntax=docker/dockerfile:1

FROM golang:1.26.0-alpine AS builder

WORKDIR /src

# Download module dependencies separately so source edits reuse the cached dependency layer.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

# Copy only the packages required to compile the API and worker binaries.
COPY cmd ./cmd
COPY internal ./internal

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/teamflow-api ./cmd/api && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/teamflow-worker ./cmd/worker

FROM golang:1.26.0-alpine AS migrate-builder

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go install -trimpath -ldflags="-s -w" github.com/pressly/goose/v3/cmd/goose@v3.24.1

FROM alpine:3.21 AS migrate

RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -S -g 10001 appgroup && \
    adduser -S -u 10001 -G appgroup -H -D appuser

WORKDIR /app

COPY --from=migrate-builder --chmod=0755 /go/bin/goose /usr/local/bin/goose
COPY migrations ./migrations

USER 10001:10001

ENTRYPOINT ["/usr/local/bin/goose", "-dir", "/app/migrations", "postgres"]
CMD ["status"]

FROM alpine:3.21 AS runtime

RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -S -g 10001 appgroup && \
    adduser -S -u 10001 -G appgroup -H -D appuser

WORKDIR /app

COPY --from=builder --chmod=0755 /out/teamflow-api /usr/local/bin/teamflow-api
COPY --from=builder --chmod=0755 /out/teamflow-worker /usr/local/bin/teamflow-worker

COPY --from=migrate-builder --chmod=0755 /go/bin/goose /usr/local/bin/goose
COPY --chown=10001:10001 migrations ./migrations

USER 10001:10001

EXPOSE 8080

HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -qO- "http://127.0.0.1:${PORT:-8080}/health" >/dev/null || exit 1
    

CMD ["/usr/local/bin/teamflow-api"]
