# Admin migration inventory

This inventory preserves the Node-era comparison baseline. Legacy source paths refer to the repository history.

This document freezes the cross-product contract for the independent admin
packages. `legacy-node/` is the product and UI semantics reference. The Go
service is the runtime and MQTT protocol reference only; it does not redefine
the legacy admin screens.

## Ownership and identity vocabulary

The product term is **运营商** (operator). `tenant` and `workspace` remain
implementation names during the migration because they are present in stored
IDs, JWT claims, database columns, and legacy MQTT paths.

Web account entry is username-only. `operator_slug` selects the operator
context. A contact email, where a feature needs one, is business data and is
not an account-login field. The Go compatibility column is still named
`users.email`; managed usernames are stored as `<username>@<configured account
domain>` and are never requested from the web login form.

## Legacy Node contract

The legacy server is an EJS/HTMX/Alpine application. Its authenticated browser
session is an HttpOnly cookie backed by the `sessions` table and CSRF-protected
form/API requests. The legacy login form uses an email-shaped identifier; this
is retained only for rollback and source compatibility. The new SPA sends only
`{username, password, operator_slug?}` to the Go API.

The stable legacy route families are:

| Area | Routes / behavior | New owner |
| --- | --- | --- |
| Browser shell | `/`, `/login`, `/logout`, `/assets/*`, `/vendor/*` | `web-frontend` static shell; Node remains rollback |
| Operations | `/operations/*`, `/service/*`, `/supplies/*`, `/configuration/*` | Go `/api/v1/operations`, `/api/v1/service`, `/api/v1/supplies`, `/api/v1/configuration` |
| Devices | `/devices`, `/devices/:id/*`, `/locations`, lifecycle and print settings | Go `/api/v1/stations`, `/api/v1/devices`, `/api/v1/operator/*` |
| Analytics | `/analytics`, `/analytics/data`, `/devices/:id/data` | Go analytics endpoints and typed SPA adapters |
| MQTT | `/mqtt/activity`; device runtime on `/mqtt` | Go MQTT service, trace API, and `/api/v1/ws` |
| Orders and photos | `/orders/*`, customer claim/album/print routes, media download URLs | Go orders, images, media packages, customer and photo-delivery APIs |
| Payments | payment request, channel payment, refund, settlement, reconciliation workflows | Go payment and `/api/v1/operator/settlements` |
| Access and audit | members, invitations, platform administration, audit history | Go auth/user/security APIs |
| Miniapp | legacy miniapp authentication and API routes | `miniapp` through Go `/api/v1`; no direct MQTT credentials |

Legacy JSON responses are scoped by the authenticated workspace and preserve
the existing `error` string shape. The SPA normalizes compatible response
aliases at its API boundary and does not import Node modules or EJS fragments.

## Go contract used by independent clients

The Go server exposes liveness at `/health`, dependency diagnostics at
`/ready`, low-cardinality Prometheus text at `/metrics`, versioned HTTP routes
under `/api/v1`, and the realtime endpoint at `/api/v1/ws`. The unversioned
`/api` tree remains a rollback alias. Browser origins are exact allowlist
entries; empty Origin is accepted only for non-browser clients.

The first versioned client surface is:

| Capability | Versioned boundary |
| --- | --- |
| Login/session | `/api/v1/auth/login`, `/api/v1/auth/me`, `/api/v1/auth/logout` |
| Operator context | `/api/v1/operator/*` (legacy `/api/v1/tenant/*` alias) |
| Dashboard/analytics | `/api/v1/analytics/*`, dashboard and device runtime APIs |
| Stations/devices | `/api/v1/stations/*`, `/api/v1/devices/*`, print settings and lifecycle APIs |
| Orders/images/media | `/api/v1/orders/*`, `/api/v1/images/*`, `/api/v1/albums/*`, `/api/v1/media-packages/*` |
| Payments/settlement | `/api/v1/payments/*`, `/api/v1/operator/settlements/*` |
| Operations/service | `/api/v1/operations/*`, `/api/v1/service/*`, `/api/v1/supplies/*`, `/api/v1/configuration/*` |
| Audit/MQTT administration | `/api/v1/security/audit`, `/api/v1/mqtt/traces`, `/api/v1/mqtt/service-account/*` |
| Realtime | `/api/v1/ws`: `ping`, `pong`, `ack`, `device.runtime`, bounded message-bar events |

Auth middleware derives the operator scope from the session/JWT and rechecks
resource ownership in handlers. The browser and miniapp never receive broker
management credentials, device ACL templates, or storage secrets.

## Compatibility matrix

`reuse Go` means the Go behavior is already the authoritative implementation;
`adapt` means a client adapter or response normalization is required;
`implement` means a parity slice remains before cutover; `defer` is explicitly
outside the first cutover.

| Legacy feature | Decision | Evidence / cutover condition |
| --- | --- | --- |
| Login, logout, session bootstrap | adapt | Username-only SPA payload; cookie/JWT compatibility covered by auth tests |
| Operator/tenant scope | adapt | Visible term is 运营商; persisted `tenant_id` and aliases stay stable |
| Dashboard and analytics | adapt | Typed SPA routes and Go analytics handlers; compare legacy fixture totals |
| Device/location lifecycle | reuse Go | Go station lifecycle, ownership and scoped command APIs |
| Printer/device operations | reuse Go | Go printer, print job, command outbox and ACK/result paths |
| Message bar/realtime | reuse Go | `/api/v1/ws`, duplicate/reconnect reducer, exact Origin tests |
| MQTT camera/trident events | reuse Go | Canonical topics, expiry, QoS, trace, ACL and outbox tests |
| Legacy Node MQTT topics | defer | Go currently rejects them; enable only after the explicit device-ID/principal and payload adapter gate |
| Orders and print fulfillment | reuse Go | Go order/fulfillment routes and tests |
| Images, albums, media URLs | adapt | Go storage/media ownership and SPA URL adapter; verify object-store deployment |
| Payments and refunds | reuse Go | Go provider implementations plus MQTT-reported evidence |
| Settlement and reconciliation | reuse Go | Immutable minor-unit ledger and independent receipt verification |
| Operations, service and supplies | reuse Go | Go APIs and operator-scoped handlers |
| Security, audit, access management | reuse Go | Auth middleware, role checks, audit routes and redaction tests |
| Legacy EJS/HTMX/Alpine rendering | defer | Retained only as rollback/source; not loaded by the SPA |
| Node-only browser vendor assets | defer | Removed from new deployment artifact; legacy package owns them |

## MQTT and payment boundary

The Go service owns the MQTT connection, subscriptions, ACL/principal sync,
trace recording, retryable outbox, expiry checks and realtime projection. The
payment boundary is deliberately narrow:

- device/simulator uplink reports payment, order and refund evidence on the
  canonical service event topic;
- the backend validates ownership, transaction linkage, currency, amount and
  event time before writing payment evidence;
- backend payment actions publish versioned command/update envelopes on the
  canonical device command topic with operation and correlation IDs;
- MQTT is evidence and device control, not the source of money truth; gateway
  callbacks and the immutable settlement ledger remain authoritative.

The exact topic grammar, QoS, expiry, principals and representative payloads
are in [`mqtt-upgrade-contract.md`](./mqtt-upgrade-contract.md) and the shared
fixture [`mqtt-fixtures.json`](./mqtt-fixtures.json). The Go reference checkout
used for protocol comparison is `C:\projects\photo-booth\PicImpact\backend`
at commit `28a305857a592a437734d175a6f3d72800bb60f0`.

## Preserved device-source snapshot

These files existed in the legacy migration area before the package split and
are preserved as source/rollback inputs. Hashes are recorded to make accidental
overwrites visible in review:

| File | SHA-256 |
| --- | --- |
| `legacy-node/src/devices/store.ts` | `7978e64d60c6cfa1dfdc01714d8c493a6dea4a35afdfc5c44738157fbd70b2f6` |
| `legacy-node/src/devices/telemetry.ts` | `c7c58fcc26975d494aa78d7ed8d22377e2ca1be8cd287e3f2dc298cf96d33df2` |
| `legacy-node/src/devices/types.ts` | `1629ff03ad88bcc4d91bc6b6a881b0106c5cee1cd721249d09b47ed3e62eb9da` |
| `legacy-node/src/simulator.ts` | `de0b428524ad265fe1bac5a578931fbba5428f162ceeb954a3359f1d341079e4` |

The snapshot is informational and is not a live-data migration. Before a
production cutover, re-run the hash check and compare it with this record.
