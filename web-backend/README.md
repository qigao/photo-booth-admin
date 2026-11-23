# Web backend

This directory is the independently deployable Go backend for the admin web frontend and miniapp. It is based on the implementation in `C:\projects\photo-booth\PicImpact\backend`; the reference checkout remains unchanged.

## Run locally

Use disposable database/storage locations and provide secrets through the shell or a local secret manager. Do not copy the reference `.env`, database files, uploads, caches, or binaries into this package. First platform-admin bootstrap is disabled unless `FRAME_BOOTSTRAP_ADMIN_USERNAME` and `FRAME_BOOTSTRAP_ADMIN_PASSWORD` are explicitly set; optional development operator seeding separately requires `FRAME_DEV_SEED_USERNAME` and `FRAME_DEV_SEED_PASSWORD`. The repository contains no default account credentials.

```powershell
go test ./...
go vet ./...
go run ./cmd/server
```

The Go baseline routes remain available under `/api` for rollback compatibility. Independently deployed clients use the versioned `/api/v1` and `/api/v1/ws` aliases, which re-enter the same authenticated handlers and preserve the baseline behavior.

## Simulation removal

Demo seeding and manual payment-success endpoints (`POST /payments/:id/simulate-success`, `GET /payments/:id/simulate`, including API aliases) have been removed. Dummy automatic payment still runs inside the device order workflow. Its QR reference now points to the existing authenticated read-only payment status endpoint; opening a URL cannot confirm payment. Existing records are preserved.

## Runtime responsibilities

- HTTP JSON API, authentication, operator authorization, media, payment, and operations workflows;
- opaque customer miniapp sessions, album claims, photo delivery, and account-link flows under `/api/v1/customer`; platform secrets stay server-side and customer sessions are separate from operator JWTs;
- MQTT connection, topic validation, principal/ACL synchronization, expiry, tracing, outbox/reconnect and device commands;
- authenticated operator-scoped realtime WebSocket events.

The service must not serve the static SPA and must not expose MQTT passwords to browser clients. Configure CORS and WebSocket origins with the exact deployed frontend/miniapp origins.

Device troubleshooting history is available to station managers at
`GET /api/v1/operator/stations/:id/data`. The endpoint pages and filters
canonical `DeviceRecord` MQTT events by the current tenant and station; it
does not feed raw payloads into Overview or Analytics aggregates.

Platform analytics uses `GET /api/v1/auth/dealer-overview`. Omit
`operator_id` for a platform comparison, set it for one operator, and
add `device_id` for one registered terminal. A terminal must belong to
the selected operator. Dealer sessions keep their authenticated scope.
Platform station and history reads accept the same operator identifier
under the existing `tenant_id` parameter.

Operator member accounts use a username and password. The versioned `/api/v1` contract requires `username` for login, member creation, profile updates, and member-name changes; it rejects email-only account requests. The rollback `/api` routes temporarily accept legacy `email` request keys and store a normalized email-shaped compatibility identifier in the existing user record. The new frontend never asks for or sends an account email. Contact email fields in service records are business contacts, not login credentials.

The operator operations contract is available under `/api/v1/operator/operations`: a one-second evaluator persists per-location alert conditions, applies delay/recovery/escalation/reminder settings, and emits deduplicated in-app notifications. The API supports scoped work-order creation, assignment, state transitions, acknowledgement, silence deadlines, immutable history, notes, and bounded PNG/JPEG/PDF attachments. It is deliberately separate from the payment/MQTT message contract; payment uplink/downlink behavior remains owned by the existing Go payment implementation.

The service-center contract is available under `/api/v1/operator/service`: it separates physical and simulation records, exposes operator-scoped device warranties with append-only revisions, and supports replenishment requests with the legacy state flow `submitted -> confirmed -> shipped -> received` plus rejection/cancellation paths. Location-only requests are validated against visible station locations before persistence. Existing repair tickets can be linked to a device or replenishment request only when operator, location, source, device and service revision all match; the association does not duplicate ticket state.

The settlement contract is available under `/api/v1/operator/settlements`. It owns the migrated legacy workflow: versioned fee/platform rules, synchronization of confirmed Go `Payment` and processed `PaymentRefundRequest` evidence into an immutable minor-unit ledger, draft bill creation/refresh, independent review, payable freeze, receipt recording, receipt verify/reject, signed adjustments, reconciliation cases, and CSV export. `dummy` payments are explicitly recorded as `simulation`; MQTT-only device reports never become settlement money without a confirmed Go payment record. New clients pass an explicit `operator_id` for super-admin scope; the compatibility layer maps it to the internal `tenant_id`, while operator users remain scoped to their current operator.

Print-linked refunds are deliberately gated by device evidence. A normal refund request remains pending until an independent operator approves it, and approval is rejected while a fulfillment is active or terminal copy counts are unknown. When customer policy requires an early refund, the requester must set `early_refund`; a different authorized operator must explicitly acknowledge the unresolved print risk before the gateway is called. A processed exceptional refund can create exactly one separately audited compensation attempt through `POST /api/v1/payments/refund-requests/:id/compensate`. The endpoint is idempotent by `request_key`, emits a normal device outbox command, and marks the compensation from the same MQTT fulfillment receipts as the original attempt. No payment secret, MQTT password, or storage credential is returned to the web frontend.

The supplies contract is available under `/api/v1/operator/supplies`: it keeps physical and simulation inventories, model capacity profiles, device load inspections/replacements, optimistic revisions, and append-only history separate. Automatic device observations are read from canonical Go `DeviceRecord` payloads; partial observations remain unknown and are never converted into guessed copy counts. Replacement deducts location stock and records both inventory snapshots in one transaction.

Versioned configuration publication is available under `/api/v1/operator/configuration`: drafts use revision CAS, previews calculate affected devices, publication creates immutable versions and default/location bindings, and each physical device receives a canonical MQTT `config_update`. Deployment status advances from `sent` only from device command events (`acknowledged`/`applied`).

## Configuration

`.env.example` is a deployment shape reference; `.env.dev.example` is for disposable local development. Production values belong in server-side environment/secret injection. `DATABASE_URL`, storage credentials, payment credentials, JWT/OIDC secrets, Flowie management credentials, and MQTT credentials must never be committed or bundled into frontend assets.

Set `DATABASE_URL` to the PostgreSQL URL before starting the server, including for local development. `system_configs` and business tables use the same PostgreSQL connection. SQLite is used by automated tests. `cmd/migrate-sqlite` can read old Go SQLite snapshots offline. See the [EU migration procedure](../deploy/eu/README.md#migrate-an-existing-go-sqlite-deployment).

Set `FLOWIE_DEVICE_ACL_TEMPLATE_FILE` to load a plain-text device ACL template at startup. The file takes precedence over any existing `FLOWIE_DEVICE_ACL_TEMPLATE` environment override. With neither set, built-in photo booth and printer rules apply. To publish changes to existing device principals after a restart, call `POST /api/v1/mqtt/service-account/acl-template/sync` using a platform administrator session. This endpoint also runs the configured device storage-account synchronization.

`/health` is a process liveness probe. `/ready` is a core readiness probe: it returns 200 only when the application database, local storage, Flowie management configuration, and MQTT connection are ready, otherwise it returns 503 with separate non-sensitive component statuses. `/metrics` exposes low-cardinality API, MQTT, outbox, and command-completion counters for deployment monitoring; it never includes IDs or credentials. HTTP and MQTT boundary events are emitted as JSON logs with credential-like fields redacted.

For platform administrators, `GET /api/v1/service-health` reads the saved results from PostgreSQL. `POST /api/v1/service-health?service=<id>` checks one of `database`, `mqtt`, `s3` or `rustfs`. A failed check leaves the last successful timestamp in place. HTTP 207 returns the probe result if it could not be saved.

The customer contract currently covers `/api/v1/customer/{config,login,me,logout}`, album claim/list/detail/photo, simulated payment, printer-code/print, and explicit two-account link routes. WeChat code exchange uses the official server-side `jscode2session` endpoint. Alipay exchange uses the Go Pay RSA response-verification adapter when `FRAME_ALIPAY_APP_ID`, `FRAME_ALIPAY_PRIVATE_KEY`, and `FRAME_ALIPAY_PUBLIC_KEY` are configured; otherwise the config endpoint reports that provider as unavailable rather than accepting unverified identity input. Customer payment remains simulation-only, while production provider, hardware, and final miniapp cutover remain rollout gates.
