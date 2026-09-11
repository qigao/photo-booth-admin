# Web backend

This directory is the independently deployable Go backend for the admin web frontend and miniapp. It is based on the implementation in `C:\projects\photo-booth\PicImpact\backend`; the reference checkout remains unchanged.

## Run locally

Use disposable database/storage locations and provide secrets through the shell or a local secret manager. Do not copy the reference `.env`, database files, uploads, caches, or binaries into this package.

```powershell
go test ./...
go vet ./...
go run ./cmd/server
```

The Go baseline routes remain available under `/api` for rollback compatibility. Independently deployed clients use the versioned `/api/v1` and `/api/v1/ws` aliases, which re-enter the same authenticated handlers and preserve the baseline behavior.

## Runtime responsibilities

- HTTP JSON API, authentication, tenant authorization, media and payment workflows;
- opaque customer miniapp sessions and the first `/api/v1/customer` authentication slice; platform secrets stay server-side and customer sessions are separate from operator JWTs;
- MQTT connection, topic validation, principal/ACL synchronization, expiry, tracing, outbox/reconnect and device commands;
- authenticated tenant-scoped realtime WebSocket events.

The service must not serve the static SPA and must not expose MQTT passwords to browser clients. Configure CORS and WebSocket origins with the exact deployed frontend/miniapp origins.

## Configuration

`.env.example` is a deployment shape reference; `.env.dev.example` is for disposable local development. Production values belong in server-side environment/secret injection. `DATABASE_URL`, storage credentials, payment credentials, JWT/OIDC secrets, Flowie management credentials, and MQTT credentials must never be committed or bundled into frontend assets.

`/health` is a process liveness probe. `/ready` is a core readiness probe: it returns 200 only when the application database can be pinged and the MQTT service is connected, otherwise it returns 503 with only non-sensitive component statuses.

The customer authentication contract is available at `/api/v1/customer/config`, `/api/v1/customer/login`, `/api/v1/customer/me`, and `/api/v1/customer/logout`. WeChat code exchange is wired to the official server-side `jscode2session` endpoint. Alipay identity exchange remains disabled until its server-side signing adapter is migrated; the config endpoint reports that provider as unavailable rather than accepting unverified identity input.
