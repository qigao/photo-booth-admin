# Admin independent deployment refactor plan

> **For agentic workers:** execute this plan task by task. Preserve unrelated working-tree changes and verify each boundary before moving to the next task.

**Goal:** Refactor `admin` into three independently deployable products—miniapp, static web frontend, and web backend—while upgrading the backend around the existing Go MQTT implementation in `C:\projects\photo-booth\PicImpact\backend`.

**Target architecture:**

```text
admin/
  miniapp/       # Taro/React package, built and released independently
  web-frontend/  # React + Vite + TypeScript static SPA, no server-side rendering
  web-backend/   # Go HTTP/API + MQTT service, based on PicImpact/backend
```

The three products must not share runtime files, a database directory, or server-side modules. The backend owns persistence, MQTT credentials, MQTT subscriptions, image processing, storage, payments, and realtime events. The frontend and miniapp receive only public configuration and call versioned HTTP/JSON and WebSocket APIs. The existing Node/EJS application remains a migration source until parity is proven; it is not deleted as part of the first cutover.

**Frontend assumption:** use React + Vite + TypeScript for the web SPA. This aligns the web frontend with the existing Taro/React miniapp and gives the migration a typed component and API boundary. If a different web framework is required, change this assumption before implementation begins.

**Backend baseline:** use the Go implementation at `C:\projects\photo-booth\PicImpact\backend` as the protocol and service reference, especially:

- canonical device topics under `{domain}/groups/{group}/devices/{device}/{camera|trident}/command`;
- device event topics under `{domain}/service/{client}/{camera|trident}/event`;
- `picimpact.station.command.v1` command envelopes and operation/correlation IDs;
- MQTT expiry validation, QoS, trace recording, outbox/reconnect handling, principal/ACL synchronization;
- authenticated REST and realtime WebSocket behavior already implemented by the Go API.

## Constraints and invariants

- Deploy `web-frontend` as static assets to its own server/CDN; it must not depend on EJS, Express, or a local `views/` directory.
- Deploy `web-backend` as an independently built Go service to its own server; it must not serve the SPA or contain frontend build output.
- Build/publish `miniapp` independently; no miniapp secret may be embedded in the package.
- Keep API URLs versioned (`/api/v1`) and define CORS, cookie/token transport, WebSocket origin, and public asset/media URL behavior explicitly.
- Use the Go reference MQTT topic/message contract for the upgrade. Do not silently accept or translate legacy Node topics; devices must be upgraded before cutover.
- Do not move or edit live data, secrets, databases, uploads, or binaries in the Go reference repository.
- Preserve the four existing user-modified files in the current admin worktree: `src/devices/store.ts`, `src/devices/telemetry.ts`, `src/devices/types.ts`, and `src/simulator.ts`. Treat the Node implementation as migration source and do not overwrite those files.
- Do not claim the migration is complete until backend, SPA, miniapp, canonical MQTT, and independent deployment checks pass.

---

## Task 1: Inventory and freeze the cross-product contracts

**Files:** add `docs/architecture/independent-deployment.md`, `docs/architecture/mqtt-upgrade-contract.md`; inspect current `src/`, `views/`, `miniapp/`, and the Go reference repository.

- [x] Record current Node routes, response shapes, auth/session behavior, realtime WebSocket messages, media URLs, and miniapp API calls in `docs/architecture/migration-inventory.md`.
- [x] Record the Go route groups, auth middleware, CORS/origin rules, WebSocket envelope (`ping`, `pong`, `ack`, `device.runtime`), MQTT topics, principals, command envelope, expiry, QoS, and outbox semantics in `docs/architecture/migration-inventory.md`.
- [x] Produce a compatibility matrix marking each current Node feature as `reuse Go`, `adapt`, `implement`, or `defer`; include orders, images, albums, analytics, printer/device operations, payments, security/audit, and MQTT administration.
- [x] Define the first versioned API surface needed by the SPA and miniapp: auth/me, operator context, dashboard/analytics, device/station state, command dispatch, images/media, orders, payments, and realtime events.
- [x] Add a contract test fixture containing representative camera/trident event and command payloads, expired messages, invalid topics, and WebSocket events. The fixture is loaded by Go and TypeScript tests during the migration.
- [x] Verify the current admin worktree diff and record hashes/content for the four preserved device-source Node files.

**Verification:** review the matrix against `internal/services/mqttprotocol`, `mqttsync`, `devicecommand`, `deviceoutbox`, `mqtttrace`, `api/realtime_ws.go`, and the current Node MQTT runtime; fail the task if a topic or envelope is undocumented.

## Task 2: Establish the three repository boundaries without breaking the legacy app

**Files:** `miniapp/`, new `web-frontend/`, new `web-backend/`, root `package.json`, root TypeScript configs, root docs.

- [x] Keep `miniapp/` as its own package with an explicit deployment/build README, environment contract, and API base URL configuration.
- [x] Create `web-frontend/` as an independent React/Vite/TypeScript package with its own `package.json`, lockfile, `src/`, `public/`, `.env.example`, build, preview, and typecheck scripts.
- [x] Create `web-backend/` as the Go service package from the bounded reference structure and record the source commit used for the migration. No reference databases, `.env`, uploads, or binaries are imported.
- [x] Keep the existing Node/EJS app in the clearly marked `legacy-node/` migration area for preview, source comparison and rollback.
- [x] Add root documentation that names ownership and deployment target for all three products and the backend-owned data/MQTT/API boundaries.

**Verification:** `miniapp` installs without root dependencies; `web-frontend` builds without Go/Node backend files; `web-backend` builds without frontend files; each package has an independent health/build command.

## Task 3: Upgrade and isolate the Go web backend

**Files:** `web-backend/cmd/server`, `web-backend/internal/**`, `web-backend/go.mod`, `web-backend/Dockerfile`, `web-backend/.env.example`, backend tests.

- [x] Port the Go reference service in bounded slices, beginning with configuration/database/bootstrap, auth, operator scope, MQTT protocol, messaging, trace, outbox, device command, and realtime WebSocket.
- [x] Product decision: do not add a Node-only topic/payload compatibility layer. The upgraded system supports only the Go canonical MQTT contract; legacy topics are explicitly rejected and deployed devices must be upgraded before cutover. The rejection is covered by the shared fixture regression, while the actual fleet upgrade remains an external gate.
- [x] Expose `/health`, `/ready`, `/api/v1/...`, and `/api/v1/ws` with production-safe CORS and exact origin allowlists. Keep MQTT broker credentials and management credentials server-side.
- [x] Implement the SPA/miniapp API adapters for the route matrix in Task 1; keep response/error envelopes stable and include request/trace IDs for command and MQTT failures.
- [x] Preserve message expiry, topic validation, ACL scope, principal synchronization, QoS, reconnect, outbox retry, and audit behavior from the Go baseline. Avoid reintroducing the weaker fire-and-forget behavior from the old Node runtime.
- [x] Add migration checks for the existing database schema and an explicit snapshot export/import path if Node data must be retained. The importer is dry-run by default, requires `-apply`, is idempotent, and never copies credentials or payment evidence.
- [x] Add structured logs and metrics for API requests, MQTT connection state, inbound/outbound topic counts, rejected messages, outbox depth, and command completion. JSON logs redact credential-like fields and metrics remain low-cardinality.

**Verification:** run all Go unit/integration tests, protocol compatibility tests, race-sensitive MQTT/outbox tests, `go vet ./...`, and a local broker/API smoke test using disposable data only.

## Task 4: Build the static web SPA

**Files:** `web-frontend/src/**`, `web-frontend/index.html`, `web-frontend/vite.config.ts`, `web-frontend/Dockerfile`, `web-frontend/.env.example`.

- [x] Migrate the current EJS/HTMX/Alpine screens into typed SPA routes and components, starting with login/session bootstrap, dashboard, message/device status, stations/printers, images, orders, and analytics.
- [x] Replace direct server-rendered fragments with a typed API client targeting `VITE_API_BASE_URL`; centralize auth renewal/logout, request errors, pagination, upload/media URLs, and WebSocket reconnect behavior.
- [x] Recreate the message bar using the documented realtime envelope and tenant-scoped event reducer. Ensure duplicate events, reconnect replay, unsupported events, and command acknowledgements are handled deterministically.
- [x] Keep visual behavior consistent with the current admin UI and existing Taroify/UnoCSS direction where practical; use accessible focus, keyboard, loading, error, and empty states.
- [x] Produce only static output (`dist/`) and configure SPA fallback, immutable asset caching, API origin, WebSocket origin, and media origin independently of the backend server.

**Verification:** run frontend typecheck, unit/component tests, production build, preview smoke tests for login, dashboard, message bar, device command acknowledgement, image/media loading, and WebSocket reconnect.

## Task 5: Point the miniapp at the versioned Go API

**Files:** `miniapp/src/**`, `miniapp/config/**`, `miniapp/project.*`, `miniapp/.env.example`, miniapp tests.

- [x] Replace any dependency on the Node/EJS server or old MQTT/browser assumptions with the Go `/api/v1` contract.
- [x] Keep MQTT device credentials and broker management out of the miniapp; use backend-issued, scoped operations and realtime data.
- [x] Add environment-specific API/media origins for development, staging, and production without hardcoding secrets.
- [x] Cover login, operator selection, gallery/order flows, upload/media URLs, command/status views, and offline/retry behavior.

**Verification:** run miniapp typecheck/tests and each configured platform build; smoke-test against the local Go backend with disposable data.

## Task 6: Add independent deployment and migration operations

**Files:** `web-frontend/Dockerfile`, `web-backend/Dockerfile`, `miniapp/README.md`, deployment manifests/workflows, root docs.

- [x] Add separate build/deploy instructions and environment examples for each product. A frontend deployment receives no backend secrets; backend secrets stay in its server secret mechanism. See `docs/architecture/cutover-runbook.md`.
- [x] Add backend readiness checks for database, storage configuration, Flowie/MQTT management configuration, and MQTT connection state as separate diagnostics.
- [x] Add staged rollout instructions: shadow/read-only where safe, migrate one API slice at a time, switch SPA/miniapp base URLs, monitor MQTT compatibility, and retain Node rollback until parity gates pass.
- [x] Define rollback and data backup/restore procedures before any production schema or MQTT principal migration.
- [x] Update CI to run the three package pipelines independently and publish separate artifacts.

**Verification:** build each artifact in isolation from a clean checkout, run container/startup checks with disposable credentials, verify frontend-to-backend CORS and WebSocket origin behavior, and document rollback evidence.

## Task 7: Final validation and integration

- [x] Run `git diff --check` and inspect all staged paths; do not stage the four unrelated user modifications or any live data.
- [x] Run the full Node legacy test suite until the old preview is retired, the full Go suite, SPA tests/build, and miniapp tests/build.
- [x] Run an end-to-end local flow: login → API bootstrap → dashboard → MQTT event → message bar update → command dispatch → command acknowledgement/result → logout. `web-backend/internal/api/migration_e2e_test.go` covers the isolated application flow.
- [x] Verify no package reaches across another product’s source tree at runtime and no secrets are bundled into static assets.
- [x] Provide the deployment artifact locations, contract/version changes, test evidence, migration risks, and exact remaining cutover gates in `docs/architecture/migration-validation.md`.

Do not delete the legacy Node implementation, move live data, or merge the Go migration into production until the canonical MQTT fleet-upgrade and rollback gates above are green.
