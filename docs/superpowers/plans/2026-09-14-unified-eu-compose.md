# Unified EU Compose Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the EU Compose project own Flowie, PostgreSQL, the Go backend, the web frontend, and a private miniapp artifact service.

**Architecture:** Reuse the live Flowie image, TLS configuration and plugins while moving Compose ownership from `flowie-booth-dev` to `frame-admin-eu`. Flowie, backend and edge use host networking with private loopback listeners; frontend and mini publish loopback-only ports. A multi-stage miniapp image builds both native targets and privately serves the verified artifacts.

**Tech Stack:** Docker Compose v5, PostgreSQL 17, Flowie combined server, Go/distroless backend, React/Vite/Nginx frontend, Taro 4.2.1 miniapp, Nginx artifact server.

**Spec:** `docs/superpowers/specs/2026-09-14-unified-eu-compose.md`

## Global Constraints

- Preserve Flowie configuration, certificates and plugins. The user selected a clean cutover, so delete only `/root/data/picimpact-dev/postgres` and `/root/data/picimpact-dev/flowie/state` at the live cutover boundary.
- Do not expose PostgreSQL, Flowie private keys, mini artifacts or server secrets through the public HTTP edge.
- Build both `weapp` and `alipay`; a container is a build/artifact boundary, not a native platform runtime.
- Keep the existing admin/API HTTPS origins and persistent backend volume unchanged.

---

### Task 1: Executable Compose contract

**Files:**
- Create: `test/deployment-compose.test.ts`
- Modify: `test/deployment-config.test.ts`
- Modify: `deploy/eu/validate-config.mjs`
- Modify: `deploy/eu/.env.example`

**Interfaces:**
- Consumes: Docker Compose CLI and the EU environment schema.
- Produces: a parsed Compose model containing the five required services and validated Flowie/PostgreSQL ownership variables.

- [ ] **Step 1: Write the failing Compose and config tests**

Run `docker compose --env-file deploy/eu/.env.example -f deploy/eu/docker-compose.yml config --format json`, parse JSON, and assert literal service names `postgres`, `flowie`, `backend`, `frontend`, and `mini`; assert backend dependency and loopback Flowie hostname wiring. Extend `validEnv` with `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `FLOWIE_SERVER_IMAGE`, `FLOWIE_DATA_DIR`, `FLOWIE_CONTROL_HOSTNAME`, and port values, then assert missing/`latest` image inputs fail validation without leaking values.

- [ ] **Step 2: Run tests and confirm the missing services/keys fail**

Run: `npx tsx --test test/deployment-compose.test.ts test/deployment-config.test.ts`

Expected: FAIL because `postgres`, `flowie`, and `mini` do not exist and the new settings are not validated.

- [ ] **Step 3: Implement the environment schema**

Add the required variables with safe example values. Validate an absolute Flowie data directory, bare TLS hostname, valid positive port numbers, a strong PostgreSQL password, and an immutable Flowie image reference.

- [ ] **Step 4: Run the config tests**

Run: `npx tsx --test test/deployment-config.test.ts`

Expected: PASS with secrets redacted.

### Task 2: Miniapp image and artifact service

**Files:**
- Create: `miniapp/Dockerfile`
- Create: `miniapp/.dockerignore`
- Create: `miniapp/nginx.conf`
- Modify: `deploy/eu/docker-compose.yml`

**Interfaces:**
- Consumes: build arg `FRAME_MINIAPP_API_ORIGIN=https://${API_DOMAIN}`.
- Produces: `frame-admin-mini:${FRAME_ADMIN_IMAGE_TAG}` with `/weapp`, `/alipay`, and `/health` on private port 80.

- [ ] **Step 1: Let the Compose contract fail on the absent mini service**

Run: `npx tsx --test test/deployment-compose.test.ts`

Expected: FAIL with missing `mini`.

- [ ] **Step 2: Add the multi-stage mini image**

Use Node 22 Debian/glibc to run `npm ci`, typecheck, tests, both production builds and `artifact-check` (Taro 4.2.1 does not publish the musl binding it attempts to load on Alpine); copy `dist` into Nginx 1.29 Alpine with autoindex enabled only inside the private container and a `/health` endpoint.

- [ ] **Step 3: Add `mini` to Compose and build it**

Run: `docker compose --env-file deploy/eu/.env.example -f deploy/eu/docker-compose.yml build mini`

Expected: image builds; both native artifact directories pass the checker.

### Task 3: PostgreSQL, Flowie and backend wiring

**Files:**
- Modify: `deploy/eu/docker-compose.yml`
- Test: `test/deployment-compose.test.ts`

**Interfaces:**
- Consumes: `${FLOWIE_DATA_DIR}`, `${FLOWIE_SERVER_IMAGE}`, PostgreSQL credentials, Flowie service credentials and TLS hostname.
- Produces: healthy `postgres` and `flowie` services; backend MQTT at `tcp://${FLOWIE_CONTROL_HOSTNAME}:${FLOWIE_MQTT_PORT}` and control RPC at the same TLS origin.

- [ ] **Step 1: Confirm the Compose service contract fails**

Run: `npx tsx --test test/deployment-compose.test.ts`

Expected: FAIL for missing Flowie/PostgreSQL services or backend wiring.

- [ ] **Step 2: Add PostgreSQL with the preserved bind mounts**

Use PostgreSQL 17 with TLS files under `${FLOWIE_DATA_DIR}/postgres-tls`, data at `${FLOWIE_DATA_DIR}/postgres`, loopback-only port binding and `pg_isready` health checking.

- [ ] **Step 3: Add Flowie with existing hardening and state**

Use the immutable image, combined entrypoint, host network, read-only filesystem, dropped capabilities, tmpfs, existing config/cert/plugin/state mounts and PostgreSQL dependency.

- [ ] **Step 4: Wire backend readiness to Flowie**

Use host networking for the backend, map the TLS hostname to loopback, override MQTT/control/RPC URLs to the Compose-owned service endpoints, mount only `control-server/ca.crt`, and depend on Flowie health.

- [ ] **Step 5: Validate the resolved Compose model**

Run: `npx tsx --test test/deployment-compose.test.ts`

Expected: PASS for all five required services and dependency boundaries.

### Task 4: Operator documentation and complete verification

**Files:**
- Modify: `deploy/eu/README.md`
- Modify: `README.md`

**Interfaces:**
- Consumes: unified Compose commands and mini artifact paths.
- Produces: exact bootstrap/update, artifact retrieval, migration and rollback instructions.

- [ ] **Step 1: Document service ownership and mini semantics**

State that one Compose file owns all five services, while mini output remains native packages. Document `docker cp frame-admin-eu-mini-1:/usr/share/nginx/html/weapp` and the equivalent Alipay command.

- [ ] **Step 2: Run full local verification**

Run: `npm test`, `npm --prefix web-frontend test`, `npm --prefix web-frontend run build`, `npm --prefix miniapp run typecheck`, `npm --prefix miniapp test`, `npm --prefix miniapp run build:weapp`, `npm --prefix miniapp run build:alipay`, `npm run miniapp:artifact-check`, and `go test ./... -count=1` in `web-backend`.

- [ ] **Step 3: Commit and push**

Commit the Compose, image, validation, tests and documentation together as `feat: unify EU application stack` and push `main`.

### Task 5: Adopt live Flowie into the EU Compose project

**Files:**
- Modify on server only: `/root/dev/incoming/photo-booth-admin/deploy/eu/.env`
- Preserve: `/root/data/picimpact-dev/flowie/config`, `/root/data/picimpact-dev/flowie/certs`, `/root/data/picimpact-dev/flowie/plugins`, backend data, and unrelated project data

**Interfaces:**
- Consumes: values from the live `flowie-booth-dev` containers without printing secrets.
- Produces: `frame-admin-eu` ownership of all required services with a freshly initialized Flowie/PostgreSQL runtime.

- [ ] **Step 1: Populate and validate new server variables**

Copy only the required values from the running containers and existing root-only environment into the EU `.env`; set `FLOWIE_DATA_DIR=/root/data/picimpact-dev` and the exact running Flowie image tag. Run the redacting config validator and resolved Compose config.

- [ ] **Step 2: Stop old Flowie ownership and reset only selected runtime data**

Stop only `flowie-booth-dev-flowie-server-1` and `flowie-booth-dev-postgres-1`. Resolve and verify the two exact paths, then remove only `/root/data/picimpact-dev/postgres` and `/root/data/picimpact-dev/flowie/state`. Preserve Flowie config, certificates and plugins.

- [ ] **Step 3: Start the unified stack**

Run the unified Compose build/start. The old containers cannot provide a data rollback after the selected reset; keep them stopped until the new stack has been diagnosed or accepted.

- [ ] **Step 4: Verify runtime acceptance**

Require healthy PostgreSQL, Flowie and edge; running backend/frontend/mini/certbot; successful deployment smoke; mini `/health`; both artifact directories; backend `/ready` HTTP 200; and deployed Git SHA equal to `origin/main`.

- [ ] **Step 5: Retire the old project containers after acceptance**

Remove only the two stopped old containers after all acceptance checks pass. Keep preserved Flowie assets, backend data and unrelated project data unchanged.

