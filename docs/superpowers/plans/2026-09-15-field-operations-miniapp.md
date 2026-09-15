# Field Operations Miniapp Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a separate WeChat/Alipay field-operations miniapp for authenticated onsite staff to inspect devices, replace paper/ribbon, and create or progress repair tickets without exposing the customer album experience.

**Architecture:** The field miniapp is a separate Taro application and artifact tree, sharing the existing public API origin and current platform AppID/secret configuration. It authenticates staff with the existing operator username/password JWT endpoint, then consumes the existing scoped operations, supplies, station lifecycle, and user profile APIs. The EU Compose stack builds and serves the field artifacts beside the customer artifacts; PostgreSQL, Flowie, and customer sessions remain unchanged.

**Tech Stack:** Taro 4, React, TypeScript, Taroify, Go/Gin, GORM, PostgreSQL, Docker Compose, Nginx.

**Spec:** `docs/superpowers/specs/2026-09-15-field-operations-miniapp.md`

## Global Constraints

- The field app must never call customer `/api/v1/customer/*` endpoints or display albums, payments, or customer photos.
- Staff authentication uses the existing `/api/v1/auth/login` JSON contract and Bearer JWT; no password or JWT is embedded in the app bundle.
- Onsite staff are represented by the existing `printer_store` role; `admin` and `super_admin` remain supported for acceptance and troubleshooting.
- Every device mutation requires a non-empty reason and uses the backend's existing revision/transition validation.
- All list and event history responses remain paginated; the app must not fetch an unbounded history collection.
- Existing data volumes and Flowie state are preserved during Docker updates.

---

### Task 1: Write the field-operations API contract and role tests

**Files:**
- Create: `docs/superpowers/specs/2026-09-15-field-operations-miniapp.md`
- Modify: `web-backend/internal/api/operations.go`
- Modify: `web-backend/internal/api/supplies.go`
- Modify: `web-backend/internal/api/device_lifecycle.go`
- Modify: `web-backend/cmd/server/main.go`
- Test: `web-backend/internal/api/field_operations_test.go`

**Interfaces:**
- Consumes: existing `OperationTicket`, `OperationAlert`, `SupplyLoad`, `SupplyInventory`, `Station`, and lifecycle handlers.
- Produces: `printer_store` access to `GET /api/v1/operator/operations`, `POST/PATCH /api/v1/operator/operations/tickets*`, `GET /api/v1/operator/supplies`, `POST /api/v1/operator/supplies/devices/:id/{inspect,replace}`, and `GET/PATCH /api/v1/operator/stations/:id/lifecycle`; all responses retain current JSON fields and pagination metadata.

- [ ] **Step 1: Write the failing role-boundary tests**

```go
func TestFieldOperatorRoutesAllowPrinterStoreAndRejectAccountant(t *testing.T) {
	for _, role := range []string{"printer_store", "accountant"} {
		ctx := ginTestContext(role, "tenant-a", "user-a")
		assert.Equal(t, role == "printer_store", canManageOperations(role))
		assert.Equal(t, role == "printer_store", canManageSupplies(role))
		assert.Equal(t, role == "printer_store", canManageLifecycle(role))
		_ = ctx
	}
}
```

- [ ] **Step 2: Run the focused tests and verify they fail**

Run: `Set-Location web-backend; go test ./internal/api -run FieldOperatorRoutes -count=1`

Expected: FAIL because `printer_store` is currently rejected by the three role predicates.

- [ ] **Step 3: Implement the minimal role expansion**

Add `printer_store` to the operation, supply, and lifecycle predicates and to the matching explicit Gin route middleware. Do not add `accountant`, `user`, or `super_admin` to a field-only route; preserve super-admin handling in the existing handlers.

- [ ] **Step 4: Run the focused and complete backend tests**

Run: `Set-Location web-backend; go test ./internal/api ./cmd/server`

Expected: PASS, including existing admin/super-admin boundaries and the new printer-store acceptance cases.

- [ ] **Step 5: Commit**

```bash
git add docs/superpowers/specs/2026-09-15-field-operations-miniapp.md web-backend/internal/api/operations.go web-backend/internal/api/supplies.go web-backend/internal/api/device_lifecycle.go web-backend/cmd/server/main.go web-backend/internal/api/field_operations_test.go
git commit -m "feat: authorize field operators for device maintenance"
```

### Task 2: Scaffold an independent field miniapp

**Files:**
- Create: `field-miniapp/package.json`
- Create: `field-miniapp/project.config.json`
- Create: `field-miniapp/config/index.ts`
- Create: `field-miniapp/src/app.config.ts`
- Create: `field-miniapp/src/app.tsx`
- Create: `field-miniapp/src/app.scss`
- Create: `field-miniapp/src/http.ts`
- Create: `field-miniapp/src/api.ts`
- Create: `field-miniapp/src/ui.tsx`
- Create: `field-miniapp/src/pages/login/index.tsx`
- Create: `field-miniapp/src/pages/home/index.tsx`
- Create: `field-miniapp/src/pages/device/index.tsx`
- Create: `field-miniapp/src/pages/ticket/index.tsx`
- Create: `field-miniapp/test/api.test.ts`
- Create: `field-miniapp/test/routes.test.ts`

**Interfaces:**
- Consumes: `POST /api/v1/auth/login` with `{username,password,operator_slug?}`, `GET /api/v1/auth/me`, and `POST /api/v1/auth/logout`.
- Produces: a Bearer-token client and pages `/pages/login/index`, `/pages/home/index`, `/pages/device/index?id=...`, and `/pages/ticket/index?id=...`; the app hard-fails closed for roles other than `admin`, `super_admin`, and `printer_store`.

- [ ] **Step 1: Add failing client tests**

```ts
test('field login sends operator credentials and stores only the returned token', async () => {
  const request = await loginRequest({ username: 'tech', password: 'secret', operatorSlug: 'south' })
  assert.deepEqual(request, { username: 'tech', password: 'secret', operator_slug: 'south' })
})

test('customer routes are never accepted by field navigation', () => {
  assert.equal(isFieldPath('/pages/home/index'), true)
  assert.equal(isFieldPath('/pages/album/index?id=order-1'), false)
})
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `Set-Location field-miniapp; npm test`

Expected: FAIL because the independent app and its auth/navigation helpers do not exist.

- [ ] **Step 3: Implement the minimal app shell**

Use the customer miniapp's Taro build conventions but keep a separate storage key (`frame.field.session.v1`), API client, app config, and styles. Login posts JSON to `/auth/login`, stores the returned token with `Taro.setStorageSync`, calls `/auth/me`, and redirects non-field roles to a clear forbidden state. The home page shows only device/maintenance entry points and a logout action.

- [ ] **Step 4: Run tests and typecheck**

Run: `Set-Location field-miniapp; npm test; npm run typecheck`

Expected: PASS with no imports from `miniapp/src/pages/customer` and no `/customer/` endpoint strings.

- [ ] **Step 5: Commit**

```bash
git add field-miniapp
git commit -m "feat: scaffold field operations miniapp"
```

### Task 3: Implement device maintenance and repair interactions

**Files:**
- Modify: `field-miniapp/src/pages/home/index.tsx`
- Modify: `field-miniapp/src/pages/device/index.tsx`
- Modify: `field-miniapp/src/pages/ticket/index.tsx`
- Modify: `field-miniapp/src/api.ts`
- Modify: `field-miniapp/src/app.scss`
- Test: `field-miniapp/test/maintenance.test.ts`

**Interfaces:**
- Consumes: `GET /api/v1/operator/operations?stations_page=...&alerts_page=...&tickets_page=...`, `GET /api/v1/operator/supplies?source=device&devices_page=...`, `POST /api/v1/operator/supplies/devices/:id/inspect`, `POST /api/v1/operator/supplies/devices/:id/replace`, `POST /api/v1/operator/operations/tickets`, `GET /api/v1/operator/operations/tickets/:id`, `PATCH /api/v1/operator/operations/tickets/:id/status`, and `PATCH /api/v1/operator/stations/:id/lifecycle/:action`.
- Produces: paginated device list, device detail with paper/ribbon remaining and MQTT-derived status, modal forms for inspect/replace, and repair ticket create/status flows.

- [ ] **Step 1: Write failing interaction tests**

```ts
test('replacement payload includes counted supplies, revision, and reason', () => {
  assert.deepEqual(createReplacementPayload({ paper: 200, ribbon: 1, revision: 3, reason: '更换纸卷' }), {
    source: 'device', paper: 200, ribbon: 1, expected_revision: 3, reason: '更换纸卷',
  })
})

test('device list keeps server pagination instead of slicing an unbounded response', () => {
  assert.equal(createDeviceQuery({ page: 2, pageSize: 20 }), 'source=device&devices_page=2&devices_page_size=20')
})
```

- [ ] **Step 2: Run the focused tests to verify failure**

Run: `Set-Location field-miniapp; npm test -- --test-name-pattern=maintenance`

Expected: FAIL because payload/query builders and maintenance pages are missing.

- [ ] **Step 3: Implement the maintenance UI**

Render device cards as a responsive list; open replace/inspect and ticket forms in modal overlays; require a reason before enabling submit; show conflict errors without clearing the draft; display ticket status transitions only when the backend reports them as valid. Use the existing backend fields `paper_remaining`, `ribbon_remaining`, `provenance`, `confidence`, `low`, `alerts`, and `tickets` without inventing copy counts when provenance is unknown.

- [ ] **Step 4: Run field app tests and backend tests**

Run: `Set-Location field-miniapp; npm test; npm run typecheck` and `Set-Location ..\web-backend; go test ./...`

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add field-miniapp
git commit -m "feat: add field device maintenance workflows"
```

### Task 4: Build and publish field artifacts through EU Compose

**Files:**
- Create: `field-miniapp/Dockerfile`
- Create: `field-miniapp/nginx.conf`
- Modify: `deploy/eu/docker-compose.yml`
- Modify: `deploy/eu/nginx/default.conf.template`
- Modify: `deploy/eu/README.md`
- Test: `test/field-miniapp-deployment.test.ts`

**Interfaces:**
- Consumes: `FRAME_MINIAPP_API_ORIGIN`/`API_DOMAIN`, the field app build scripts, and the existing loopback-only edge pattern.
- Produces: `frame-admin-field-mini:${FRAME_ADMIN_IMAGE_TAG}` on loopback port `4175`, health endpoint `/health`, and authenticated admin retrieval at `/field-artifacts/weapp/` and `/field-artifacts/alipay/`.

- [ ] **Step 1: Add the deployment contract test**

```ts
test('EU compose defines the field miniapp and protected artifact routes', () => {
  const compose = readText('deploy/eu/docker-compose.yml')
  const edge = readText('deploy/eu/nginx/default.conf.template')
  assert.match(compose, /field-mini:/)
  assert.match(compose, /FRAME_MINIAPP_API_ORIGIN|API_DOMAIN/)
  assert.match(edge, /field-artifacts/)
})
```

- [ ] **Step 2: Run the contract test to verify failure**

Run: `npm test -- --test-name-pattern=field-miniapp-deployment`

Expected: FAIL because Compose and Nginx have no field service or artifact route.

- [ ] **Step 3: Implement the image and edge route**

Build both native targets with page-WXSS generation and artifact checks, serve them from the field image, expose only `127.0.0.1:4175`, and protect the edge route with the same admin cookie auth subrequest used for customer artifacts. Do not expose the API token, AppID secret, or operator password in static artifacts.

- [ ] **Step 4: Build locally and validate Compose configuration**

Run: `npm test`; `docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml config` on a Docker-enabled host; `docker compose ... build field-mini`.

Expected: PASS; field image health returns `ok`, and both artifact trees contain no server-only secrets.

- [ ] **Step 5: Commit**

```bash
git add field-miniapp/Dockerfile field-miniapp/nginx.conf deploy/eu/docker-compose.yml deploy/eu/nginx/default.conf.template deploy/eu/README.md test/field-miniapp-deployment.test.ts
git commit -m "feat: publish field miniapp artifacts in EU compose"
```

### Task 5: Deploy and verify without touching persistent data

**Files:**
- Modify on server only: `/root/dev/incoming/photo-booth-admin/deploy/eu/.env`

**Interfaces:**
- Consumes: the pushed `main` commit, existing EU `.env`, PostgreSQL/Flowie volumes, and existing TLS certificates.
- Produces: running field-mini container, healthy customer/backend/frontend containers, and smoke evidence for field artifact access boundaries.

- [ ] **Step 1: Push the final commit**

Run: `git push origin main`

Expected: remote `main` contains the field app commits.

- [ ] **Step 2: Pull and validate configuration on EU**

Run: `ssh eu 'cd /root/dev/incoming/photo-booth-admin && git pull --ff-only && node deploy/eu/validate-config.mjs --config-file deploy/eu/.env && docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml config >/dev/null'`

Expected: fast-forward succeeds and configuration validation prints only redacted values.

- [ ] **Step 3: Build and recreate only application services**

Run: `ssh eu 'cd /root/dev/incoming/photo-booth-admin && docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml build backend frontend mini field-mini && docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml --profile edge --profile renew up -d'`

Expected: backend, frontend, customer mini, and field mini recreate; PostgreSQL and Flowie data volumes remain attached and running.

- [ ] **Step 4: Verify health and artifact boundaries**

Run: `curl --fail https://api.dev.my-photo.xyz/health`; `curl --fail https://api.dev.my-photo.xyz/ready`; `curl --fail http://127.0.0.1:4175/health`; unauthenticated `curl -I https://admin.dev.my-photo.xyz/field-artifacts/weapp/` must return 401/403.

Expected: service health is 200, field health is `ok`, and field artifacts are not anonymously downloadable.

- [ ] **Step 5: Commit deployment evidence**

```bash
git add deploy/eu/README.md docs/superpowers/plans/2026-09-15-field-operations-miniapp.md
git commit -m "docs: record field miniapp deployment checks"
```

