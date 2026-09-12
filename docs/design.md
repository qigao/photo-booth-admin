# Photo booth administration roadmap

## Dealer operating model (planned)

This document records the historical Node/EJS foundation and the original dealer roadmap. The current target is the three-package architecture in [independent deployment](architecture/independent-deployment.md): React/Vite web frontend, Go web backend and Taro miniapp. Legacy pages remain as the UI/design reference and rollback runtime; statements below about the foundation are not claims about the migrated Go product.

The protocol examples in this historical document describe the retained
Node/EJS runtime. New devices and clients must follow
[`architecture/mqtt-upgrade-contract.md`](architecture/mqtt-upgrade-contract.md);
the Go service does not accept the legacy Node topics.

## Current implementation

The foundation has a strict TypeScript Express server, EJS templates, daisyUI/Tailwind components, Alpine interactions, HTMX booking filters and forms, and CSV export. The database/authentication increment adds SQLite migrations, explicit legacy JSON import, password-based admin/viewer accounts, hashed server-side sessions, CSRF checks and workspace-scoped bookings/audit history. Device availability/session counts are sample data. Booked revenue is not payment settlement data. Actual hardware connectivity and payments are not implemented.

The initial deployment target is one host with local SQLite. Each user belongs to one workspace; the workspace is the current authorization boundary. Physical locations and devices now have a workspace-scoped registry, unique serials, name/location updates and hashed credential issuance/rotation/revocation. The MQTT increment now provides an embedded Aedes broker over WebSocket, device credential ACLs, validated heartbeat/status/version reports, audited diagnostic commands and authenticated workspace-scoped live device snapshots. The simulator verifies the loop without claiming physical hardware connectivity. See [the implemented v1 protocol](mqtt.md) for exact topics, payloads, limits and deployment setup. All authenticated pages share sidebar, topbar and SVG icon templates.

## Target architecture

```mermaid
flowchart LR
    Device[Photo booth device] <-->|MQTT over TLS or WSS| Broker[MQTT broker]
    Broker <-->|Telemetry, events, commands| Backend[TypeScript backend]
    Backend --> Database[(Business database)]
    Backend -->|Authenticated WebSocket updates| Admin[Admin UI]
    Admin -->|HTMX HTTP actions| Backend
    Device -->|HTTPS uploads| Storage[Object storage]
```

Browser commands go through backend authorization and auditing. MQTT over WebSocket is an optional device transport to the broker; the admin WebSocket is a separate application channel. Photos and video use HTTPS/object storage, with only metadata carried over MQTT.

## Delivery sequence

1. Capture the existing dashboard baseline, automated checks and this design in a PR.
2. Replace the demo store with a database and migrations; add login, permissions and audit records.
3. Introduce device instances independently of booth models, with registration and location assignments.
4. Implement the MQTT/device simulator loop, authenticated live UI updates and command results.
5. Connect orders, payments, refunds, capture sessions and print jobs.
6. Build revenue analysis from persisted payment/refund records.
7. Add operational alerts, configuration rollout and later firmware maintenance.

Each implementation PR references its issue and closes only acceptance criteria actually delivered. The roadmap issue remains open until its children are complete.

## Devices and communication

Device records need a stable device ID, serial number, model, location, firmware/config versions, enrollment state and credential lifecycle. A model name such as Classic is not a device ID.

Track connection state separately from business availability and hardware health. The implemented heartbeat uses server receive time for presence; a future hardware protocol may also report device time. Stale data is explicitly displayed. Heartbeat expiry and MQTT last-will messages inform presence. A broker outage must not be presented as confirmed device health information.

The implemented topic scope uses `events` and `commands`. The broader proposed versioned topic scope is: `v1/{workspaceId}/devices/{deviceId}/...` with suffixes `status`, `telemetry`, `events`, `commands`, and `command-results`. Broker ACLs restrict each credential to its assigned scope. Credentials and broker configuration stay outside source control.

The implemented v1 message has a version and event ID; the authenticated topic supplies device identity and the server records receipt time. Future hardware envelopes may add a device timestamp. Business events are deduplicated and support replay after reconnection. Commands have a command ID, actor, type, expiry and result history: queued, sent, acknowledged, succeeded, failed or timed out. Transport delivery acknowledgement is not execution success. Commands must be idempotent where retried; expired commands must not execute after reconnect. Never retain executable command messages.

The simulator should exercise enrollment, heartbeat, disconnect, reconnect, duplicate events and command success/failure/timeout without physical hardware. Start with a harmless diagnostic command. Persist authoritative state and command history before broadcasting UI changes. Browser reconnects load a fresh authorized snapshot.

## Orders, capture and money

Model orders, payment attempts, successful payments, refunds, capture sessions and print jobs independently, with stable relationships and explicit state transitions. Validate payment provider callbacks and deduplicate them. A device event cannot establish that a payment settled.

Persist money in integer minor units plus currency. Separate quoted/booked value, order value, actual collected payments, completed refunds and net collections. Net collections equal successful collections minus successful refunds; currencies are not implicitly added together. Define reporting timezone and date basis, including refunds occurring after the original payment period.

Capture sessions and print jobs record lifecycle events and failures and can be traced back to device and order. Media needs authorized access and a defined retention policy.

## Operations

Alerts cover stale/offline devices, printer/camera failures, low consumables and storage pressure. Deduplicate ongoing faults, track acknowledgement and recovery, and show history. Configuration deployments require versioning, per-device results and rollback. Firmware deployment is a later milestone requiring device-specific support, staged rollout and failure recovery.

## Validation

Baseline checks: `npm ci`, `npm run build`, `npm test`; smoke-test compiled routes and static assets. Browser visual/interaction verification has not been run because no connected browser was available.

The suite now includes authorization/workspace isolation, migration/persistence, protocol validation, idempotency, reconnect/timeout and real Aedes MQTT-over-WebSocket tests. Payment milestones still require hand-calculated payment/refund reporting fixtures.

## Decisions for implementation issues

SQLite and one-workspace-per-user are the foundation defaults. Confirm the eventual deployment scale, store hierarchy, existing device protocol, payment provider and media storage before implementing the affected integrations.

References: [MQTT over WebSocket](https://docs.emqx.com/en/emqx/latest/connect-emqx/mqtt-over-websocket.html), [Mosquitto configuration and ACLs](https://www.mosquitto.org/man/mosquitto-conf-5.html).
