# Migration validation report

Validation date: 2026-09-14

This report records the evidence for the three-package admin migration. It is
not a production cutover approval; the external fleet and provider gates below
remain mandatory.

## Deliverables

| Product | Source and deployable artifact | Runtime ownership |
| --- | --- | --- |
| Miniapp | `miniapp/` → `dist/weapp`, `dist/alipay` | Customer UI and public Go API calls |
| Web frontend | `web-frontend/` → `dist/` | Static admin SPA, API client and WebSocket reducer |
| Web backend | `web-backend/` → Go binary/container from `cmd/server` | HTTP API, database, storage, payment, MQTT, outbox and realtime |
| Historical Node data | `tools/` | Offline migration export and SQLite recovery. Legacy source is in Git history. |

The migration inventory, compatibility matrix and source hashes are frozen in
`docs/architecture/migration-inventory.md`. The canonical MQTT and payment
uplink/downlink contract is in `docs/architecture/mqtt-upgrade-contract.md`.
The deployment, cutover and rollback procedure is in
`docs/architecture/cutover-runbook.md`.

## Verified local evidence

- Root legacy suite: 401 tests passed.
- Root legacy browser smoke suite: the current installed-Chromium serial run
  passed 43/43 in about 228 seconds, including Overview read-only behavior,
  editable Locations gestures, the two-dealer business matrix and mobile
  layouts.
- Web frontend: 109 tests passed; TypeScript check and Vite production build
  passed. The React Locations page uses Leaflet for persisted station
  coordinates: managers can open add/edit/delete dialogs from the map, while
  Overview renders the same map read-only and links markers to device detail.
  A native Chrome smoke also passed the browser session bootstrap, marker edit
  dialog, and blank-map add dialog against a static Vite preview with mocked
  API responses.
- Device list and detail management actions (status check, restart, edit and
  delete) now require explicit modal confirmation; the delete dialog explains
  MQTT credential revocation before the irreversible action.
- Device detail exposes a separate paginated data-history route at
  `/devices/:id/data`. It reads tenant-scoped canonical `DeviceRecord` rows,
  supports event/source/category/status filters, and keeps raw MQTT payloads
  out of Overview and Analytics.
- MQTT credentials are available only to device managers, default to a masked
  token in a temporary dialog, and are cleared when that dialog closes.
- Miniapp: 15 tests, TypeScript check, WeChat production build and Alipay
  production build passed.
- Miniapp artifact scan passed with 30 WeChat files and 27 Alipay files; no
  server-only JWT, MQTT or payment-private-key material is present in either
  target.
- The two-dealer pilot acceptance suite passed 11/11, covering all seven
  assignable roles, direct-account first-login changes, MQTT replay
  idempotency, refund approval separation, simulated settlement and verified
  SQLite backup/restore. This is isolated simulation evidence.
- The dealer overview now reports a current `serviceable/known` device
  snapshot and `serviceable_rate` per location. Unknown or stale observations
  remain outside the known denominator; this snapshot does not infer
  historical availability.
- Web backend: `go test ./...` and `go vet ./...` passed. Authenticated HTTP
  requests now refresh the user role and tenant from the current database row,
  so a role or tenant change takes effect on the next request even when the
  caller presents an older JWT. Realtime WebSocket clients perform the same
  check before inbound handling and broadcast delivery; a downgraded or
  revoked session is closed before it receives the next event. Regression
  coverage is in `TestAuthMiddlewareRechecksCurrentRoleAfterJWTIssuance` and
  the migration realtime end-to-end test. When a managed account already has
  an MQTT principal, both role-management endpoints revoke the old remote
  identity before changing the role; a failed revocation leaves the role
  unchanged, and a successful revocation is followed by a fresh principal and
  policy sync. `TestUpdateUserRoleRevokesAndReissuesExistingMQTTPrincipal` and
  `TestUpdateUserRoleRefusesWhenExistingMQTTPrincipalCannotBeRevoked` cover
  that ordering.
- CI publishes the three deployment outputs independently as `miniapp-packages`,
  `web-frontend-dist`, and `web-backend-linux`; the frontend job also rejects
  server-only secret names in its static artifact.
- The web frontend Dockerfile accepts public `VITE_API_BASE_URL` and
  `VITE_WS_BASE_URL` build arguments for a static server on a different
  origin; the current explicit-origin build embedded both values and passed
  the server-secret scan.
- CI also builds the web frontend and Go backend container definitions; the
  local host has no Docker daemon, so image builds are intentionally verified
  by the CI runner rather than claimed as local evidence.
- Clean Git-archive verification passed with independent `npm ci` in
  `miniapp/` and `web-frontend/`, plus an isolated Go build/test/vet in
  `web-backend/`; no root `node_modules`, local database, or binary was used.
- Web frontend full `npm audit` is clean after upgrading Vite to `7.3.6`.
  Miniapp production dependencies are clean; its 20 advisories are confined
  to the Taro 4.2.1 build toolchain, whose automatic fix would downgrade the
  framework to Taro 3 and was not applied. Native builds still pass. CI now
  enforces the frontend full audit and miniapp production audit independently.
- Backend source contains no JSON development seed or fixed-password account;
  platform-admin bootstrap and development operator seeding are both opt-in
  through server-only credential variables, with regression coverage proving
  an empty environment creates no account and explicit credentials are hashed.
- Versioned API auth rejection returns one stable JSON error body in
  `TestVersionedAPIAliasDoesNotContinueAfterLegacyMiddlewareAborts`; the
  running local proxy smoke at `/api/v1/auth/me` returns HTTP 401 with the
  same single body.
- Independent local artifact smoke passed on 2026-09-13: a Go server started
  with temporary SQLite/content paths, `/health` returned HTTP 200,
  `/api/v1/auth/me` returned HTTP 401 with the expected JSON body, and the
  Vite production preview served the SPA index with HTTP 200. The run used no
  production data or credentials; Flowie/MQTT remained intentionally
  unconfigured, so broker acceptance is still an external gate.
- The EU deployment preflight has four root regression tests covering complete
  server-only configuration, placeholder/unsafe-domain rejection, duplicate
  keys and weak secrets, plus Flowie control/RPC origin binding. It reports
  only key names and redacted status; it never echoes secret values.
- The EU deployment smoke has two root regression tests covering backend
  liveness/readiness/metrics, SPA mount/assets, staged `503 not_ready`, final
  `--require-ready`, and secret-like metric rejection. It never prints
  response bodies.
- Both built miniapp targets passed the artifact scan (`weapp`: 30 files,
  `alipay`: 27 files). The scan validates entry/page manifests and rejects
  server-only credential names, credential files and private-key headers
  without echoing matches; native platform login and release remain external.
- Versioned operator requests use `operator_id` for explicit scope and
  `username` for account identity. The Go alias maps query/body scope keys to
  internal compatibility fields, while `/api/v1` rejects email-only account
  login and creation; legacy `/api` fallback behavior remains covered.
- End-to-end API/WebSocket flow:
  `TestMigratedAdminEndToEndFlow` passes and covers username-only login,
  `/auth/me`, dashboard analytics, authenticated WebSocket bootstrap, a
  canonical MQTT runtime event reaching the realtime message stream, a
  station command acknowledgement, a canonical device result closing the
  durable outbox record, and logout.
- `git diff --check` passes and the worktree contains no uncommitted changes.

The e2e fixture uses an isolated in-memory database and a no-op publisher. It
proves application ordering and scope behavior, not broker connectivity or
device execution.

## Remaining cutover gates

1. **Legacy MQTT fleet upgrade — external, not yet approved.** Inventory every
   deployed device using `v1/{workspace}/devices/{device}/events|commands`, map
   each ID to a Go principal, provision the Go credential, and upgrade the
   device to publish/consume the canonical Go topics. This migration does not
   introduce a Node-topic or payload translation bridge. Until each device is
   upgraded, the Go service must continue rejecting legacy topics and only
   canonical topics may be enabled.
2. **Broker and ACL acceptance — external.** In staging, provision fresh Go
   principals, verify camera/trident uplinks, QoS 1 command downlinks,
   reconnect/outbox replay, expiry rejection, ACK/result correlation and
   operator isolation against the real Flowie/MQTT service.
3. **Provider acceptance — external.** Verify the practiced payment methods
   and refund callbacks in the target environment, then reconcile their
   immutable Go payment/settlement evidence. Do not use MQTT device reports as
   financial confirmation.
4. **Independent deployment acceptance — external.** Build from a clean
   checkout, publish only the static frontend artifact, run only the Go backend
   artifact on its server, configure exact CORS/WebSocket origins, and perform
   backup/restore plus SPA and native smoke checks before switching traffic.

The legacy Node service, database backup and rollback alias must remain until
all four gates are green. No production data, credentials or reference Go
checkout were changed by this migration.
