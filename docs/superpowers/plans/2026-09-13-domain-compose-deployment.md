# EU Domain Compose Deployment Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deploy the Git-managed Frame admin SPA and Go API on `admin.dev.my-photo.xyz` and `api.dev.my-photo.xyz` with Docker Compose, HTTPS, and a separately configurable backend runtime.

**Architecture:** The Compose project builds the independently deployable frontend and backend images from their existing module directories. An edge Nginx service owns ports 80/443, terminates TLS, serves the SPA through the frontend container, and proxies only the API hostname to the backend. A short-lived HTTP-only Compose profile bootstraps the shared Let's Encrypt certificate before the TLS edge profile starts.

**Tech Stack:** Docker Compose v5, Nginx 1.29 Alpine, Certbot, Go backend, Vite/React static frontend, Let's Encrypt HTTP-01.

**Spec:** `docs/architecture/independent-deployment.md`

## Global Constraints

- Use `admin.dev.my-photo.xyz` only for the static web frontend and `api.dev.my-photo.xyz` only for the Go API/WebSocket origin.
- Keep `miniapp/` out of this Compose project; it remains a separately built native artifact.
- Build the SPA with `VITE_API_BASE_URL=https://api.dev.my-photo.xyz` and `VITE_WS_BASE_URL=wss://api.dev.my-photo.xyz`.
- Keep every JWT, database, storage, payment, MQTT, Flowie, and ACME value in an ignored server-side `.env`, never in frontend build arguments or committed files.
- Bind only the edge service to host ports 80 and 443. Backend and frontend remain private on the Compose network.
- Exact CORS/WebSocket origin allowlist: `https://admin.dev.my-photo.xyz`.
- Retain the currently running Go Doodle project and its loopback ports unchanged.

---

### Task 1: Add the tracked Compose and edge configuration

**Files:**
- Create: `deploy/eu/docker-compose.yml`
- Create: `deploy/eu/nginx/bootstrap.conf`
- Create: `deploy/eu/nginx/default.conf.template`
- Create: `deploy/eu/.env.example`
- Create: `deploy/eu/README.md`

**Interfaces:**
- Consumes: `web-backend/Dockerfile`, `web-frontend/Dockerfile`, variables in `deploy/eu/.env`.
- Produces: Compose profiles `bootstrap`, `edge`, and `renew`; public HTTP-01 routing and HTTPS virtual hosts.

- [ ] **Step 1: Write the failing configuration checks**

Run from the repository root:

```powershell
docker compose --env-file deploy/eu/.env.example -f deploy/eu/docker-compose.yml --profile edge config --quiet
docker run --rm -v "${PWD}/deploy/eu/nginx/bootstrap.conf:/etc/nginx/conf.d/default.conf:ro" nginx:1.29-alpine nginx -t
```

Expected before implementation: both commands fail because the Compose and Nginx files do not exist.

- [ ] **Step 2: Add the smallest Compose topology**

Define `backend`, `frontend`, `edge-bootstrap`, `edge`, and `certbot` services. Use module-relative build contexts, named `backend-data`, `letsencrypt`, and `acme-webroot` volumes, and the internal default network. `edge` alone maps `80:80` and `443:443`; `edge-bootstrap` maps `80:80` only under profile `bootstrap`.

- [ ] **Step 3: Add host-specific edge routing**

In the bootstrap server, serve only `/.well-known/acme-challenge/` from `/var/www/certbot` for both domains. In the TLS template, redirect HTTP traffic except the challenge path; route the admin hostname to `frontend:80`, the API hostname to `backend:8081`, and proxy WebSocket upgrade headers for `/api/v1/ws`.

- [ ] **Step 4: Add the server environment contract and operator guide**

Document exact required `.env` values, including ACME contact email, database/storage/MQTT/Flowie secrets, bootstrap-admin rules, runtime volume ownership, certificate bootstrap, renewal, update, rollback, and smoke commands. The example contains placeholders only.

- [ ] **Step 5: Run configuration checks**

Run:

```powershell
docker compose --env-file deploy/eu/.env.example -f deploy/eu/docker-compose.yml --profile edge config --quiet
docker run --rm -v "${PWD}/deploy/eu/nginx/bootstrap.conf:/etc/nginx/conf.d/default.conf:ro" nginx:1.29-alpine nginx -t
```

Expected: both commands exit 0.

- [ ] **Step 6: Commit the deployment contract**

```powershell
git add deploy/eu
git commit -m "feat(deploy): add EU domain compose stack"
```

### Task 2: Verify module tests and publish the Compose contract

**Files:**
- Modify: `README.md`
- Modify: `docs/architecture/independent-deployment.md`
- Test: existing `web-backend` Go tests and `web-frontend` Vitest suite

**Interfaces:**
- Consumes: the Compose contract from Task 1.
- Produces: repository documentation that points operators to the version-controlled EU deployment entry point.

- [ ] **Step 1: Add documentation links**

Link the root README and independent deployment guide to `deploy/eu/README.md`, explicitly stating that this Compose stack is a two-domain convenience deployment for the EU host and does not merge the miniapp artifact into the web runtime.

- [ ] **Step 2: Run module regression suites**

Run:

```powershell
Push-Location web-backend; go test ./...; go vet ./...; Pop-Location
Push-Location web-frontend; npm ci; npm test; npm run typecheck; npm run build; Pop-Location
```

Expected: all commands exit 0.

- [ ] **Step 3: Commit the documentation and test evidence**

```powershell
git add README.md docs/architecture/independent-deployment.md
git commit -m "docs(deploy): document EU compose deployment"
```

### Task 3: Publish through Git and provision EU HTTPS

**Files:**
- Create on host, ignored: `/root/dev/deployments/frame-admin-eu/.env`
- Create on host, Docker-managed: `frame-admin-eu_backend-data`, `frame-admin-eu_letsencrypt`, `frame-admin-eu_acme-webroot`

**Interfaces:**
- Consumes: pushed `codex/domain-compose` changes merged into `main`; DNS A records for both domains; ACME contact email and backend secrets.
- Produces: `frame-admin-eu` Compose project at `/root/dev/deployments/frame-admin-eu/src`.

- [ ] **Step 1: Push and pull the reviewed Git commit**

```powershell
git push origin codex/domain-compose
```

After merge, on `root@eu`:

```sh
GIT_SSH_COMMAND='ssh -i /root/.ssh/photo_booth_admin_deploy -o IdentitiesOnly=yes -o BatchMode=yes' git clone --branch main git@github.com:qigao/photo-booth-admin.git /root/dev/deployments/frame-admin-eu/src
```

- [ ] **Step 2: Validate DNS and free edge ports**

Run on `root@eu`:

```sh
getent ahostsv4 admin.dev.my-photo.xyz
getent ahostsv4 api.dev.my-photo.xyz
ss -ltnp '( sport = :80 or sport = :443 )'
```

Expected: both names resolve to the host and no unrelated service owns port 80 or 443.

- [ ] **Step 3: Bootstrap the certificate with Compose**

Start only the bootstrap profile, request one certificate containing both names, stop bootstrap, then start the edge profile:

```sh
docker compose --env-file .env -f deploy/eu/docker-compose.yml --profile bootstrap up -d backend frontend edge-bootstrap
docker compose --env-file .env -f deploy/eu/docker-compose.yml run --rm certbot certonly --webroot -w /var/www/certbot --email "$ACME_EMAIL" --agree-tos --no-eff-email -d admin.dev.my-photo.xyz -d api.dev.my-photo.xyz
docker compose --env-file .env -f deploy/eu/docker-compose.yml --profile bootstrap down
docker compose --env-file .env -f deploy/eu/docker-compose.yml --profile edge --profile renew up -d --build
```

- [ ] **Step 4: Run HTTPS smoke checks**

Run on `root@eu`:

```sh
curl --fail --resolve admin.dev.my-photo.xyz:443:127.0.0.1 https://admin.dev.my-photo.xyz/
curl --fail --resolve api.dev.my-photo.xyz:443:127.0.0.1 https://api.dev.my-photo.xyz/health
curl -sS --resolve api.dev.my-photo.xyz:443:127.0.0.1 https://api.dev.my-photo.xyz/ready
```

Expected: frontend and `/health` return 200. `/ready` returns 200 only after the supplied database, storage, Flowie, and MQTT dependencies are configured; otherwise it returns documented non-sensitive unavailable statuses.

- [ ] **Step 5: Retire the loopback preview after domain verification**

Remove only `frame-admin-preview-backend` and `frame-admin-preview-frontend` after the domain smoke tests pass. Preserve their SQLite files only if a deliberate data migration has been approved; otherwise the EU Compose backend starts with the configured persistent store.

## Self-Review

- Spec coverage: frontend/API remain separate module images; miniapp remains excluded; secrets stay server-side; CORS is exact; API and WebSocket have dedicated HTTPS host routing; certificate lifecycle and rollback are explicit.
- Placeholder scan: all configuration placeholders are limited to `.env.example`, which is intentionally a non-secret template. No implementation step uses TBD/TODO language.
- Interface consistency: Compose build contexts consume the existing module Dockerfiles; Nginx upstream names match Compose services; frontend build arguments match the existing Vite environment names.

## Execution Handoff

Plan complete and saved to `docs/superpowers/plans/2026-09-13-domain-compose-deployment.md`. The user authorized inline execution in this session; execute the plan with review checkpoints and fresh verification before each deployment claim.
