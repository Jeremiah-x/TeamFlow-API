# Production Deployment Reference

## 1. Apply Database Migrations Before Rolling Services

Run Goose migrations before starting or updating `api` and `worker`:

```bash
# Managed external PostgreSQL
docker compose -f docker-compose.prod.yml --profile migrate run --rm migrate up

# Self-hosted PostgreSQL inside Compose
docker compose -f docker-compose.prod.yml -f docker-compose.prod.self-hosted.yml --profile migrate run --rm migrate up
```

Or run `goose` directly against `DATABASE_URL`:

```bash
make migrate-up
```

## 2. Reverse Proxy & Trusted Proxy IPs

Both [Caddyfile](./caddy/Caddyfile) and [nginx/teamflow.conf](./nginx/teamflow.conf):
- Terminate TLS and proxy traffic to `127.0.0.1:${API_BIND_PORT:-8080}`.
- Probe `GET /ready` (requires both PostgreSQL and Redis connectivity).
- Block public access to `/internal/*` (`/internal/jobs/*` and `/internal/metrics`).

Configure `RATE_LIMIT_TRUSTED_PROXIES` to the reverse proxy's source CIDR/IP (for example `127.0.0.1/32` when running on the host in front of `127.0.0.1:8080`, or the Docker bridge/LB CIDR) so `X-Forwarded-For` is trusted safely.
