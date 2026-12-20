FROM golang:1.26-alpine AS builder

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build -o /out/teamflow-api ./cmd/api && \
    CGO_ENABLED=0 GOOS=linux go build -o /out/teamflow-worker ./cmd/worker

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata

WORKDIR /app

COPY --from=builder /out/teamflow-api /usr/local/bin/teamflow-api
COPY --from=builder /out/teamflow-worker /usr/local/bin/teamflow-worker
COPY --from=builder /app/migrations /app/migrations

EXPOSE 8080

CMD ["/usr/local/bin/teamflow-api"]
