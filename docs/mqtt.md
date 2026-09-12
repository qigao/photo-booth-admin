# MQTT device loop (provisional v1)

> **Legacy rollback runtime only.** The new web frontend, miniapp and Go
> backend use the canonical contract in
> [`architecture/mqtt-upgrade-contract.md`](architecture/mqtt-upgrade-contract.md).
> The `v1/{workspace}/...` topics documented below belong to the retained
> `legacy-node` runtime and are explicitly rejected by the Go service.

This milestone provides an embedded Aedes broker and a simulator. No physical camera, printer or payment hardware has been integrated. Confirm hardware capabilities before adding operations. Supported operations are capability- and permission-gated; current payment-request and managed-print integration is described in [Customer printing](customer-printing.md).

## Start simulation from the UI

Open an unprovisioned device, choose **Start simulation** (or **More options → Test with simulator**), select Healthy device or Hardware fault, and confirm. The backend starts a real MQTT.js client against the embedded broker. Device and map state comes from accepted MQTT heartbeats, including simulated fault health. Stop from the same modal; it expires after fifteen minutes or a server restart. At most twenty managed simulators run concurrently.

Simulation credentials are generated per run, never returned to the browser, never persisted, and scoped to one device's existing topic ACL. The backend holds the simulator password in memory; the authorization lease stores its hash. A physical-device credential blocks simulation. Issuing a physical credential or deleting the device invalidates any running or connecting simulation, independent of its connection state. Start/stop actions require admin, workspace ownership and CSRF protection, and are audited. Initial connections are cancellable and bounded to five seconds. No automatic simulation resume occurs after restart.

The browser must not retrieve MQTT passwords for status. It reads the backend's HTTP and authenticated live WebSocket views. Existing physical credentials are hashed and cannot be recovered; only explicit provisioning/rotation shows a one-time secret. Never put it in localStorage or URLs. Production browser access requires HTTPS and physical devices use WSS. This follows [OWASP secrets management](https://cheatsheetseries.owasp.org/cheatsheets/Secrets_Management_Cheat_Sheet.html) and [browser storage guidance](https://cheatsheetseries.owasp.org/cheatsheets/HTML5_Security_Cheat_Sheet.html).

## Start a CLI simulator

1. Start the app with `npm start` and sign in as an administrator.
2. Create a location and register a device. Issue its credential and copy the device ID, workspace ID and one-time secret.
3. In another terminal set environment variables `FRAME_DEVICE_ID`, `FRAME_WORKSPACE_ID`, and `FRAME_DEVICE_CREDENTIAL` to those values. Set `FRAME_MQTT_URL` to `ws://127.0.0.1:3000/mqtt`, then run `npm run device:simulate`.

The simulator receives credentials through environment variables. Its diagnostic receipt cache is `data/simulator.sqlite` (override `FRAME_SIM_STATE`); it stores command IDs/results, never credentials. Do not put credentials in source or URLs.

Set `FRAME_SIM_MODE` to `success` (default), `failure`, `timeout` (acknowledges but never completes), `duplicate` (repeats heartbeat/result IDs), `offline` (disconnects after two seconds), or `reconnect` (drops transport after two seconds and automatically reconnects). Ctrl+C stops the simulator. After reconnect or process restart, handled command IDs return the same persisted receipts until expiry. Open the device detail page and choose Run check. The failure scenario also reports fault health in its heartbeats.

## Transport and authorization

The app binds loopback, exposing MQTT 3.1.1 over WebSocket at `/mqtt`. Connect with device UUID as username/client ID, the issued credential as password, clean session enabled, and keepalive between 1 and 30 seconds. Credentials are checked against SQLite hashes. Rotation/revocation denies further operations and closes the active connection. One client ID per device; replacement connections must authenticate.

Devices publish only `v1/{workspaceId}/devices/{deviceId}/events`, and subscribe only to their exact `/commands` topic. Wildcards, foreign topics, retained messages and QoS 2 are denied. MQTT packets are capped at 8 KiB across fragmented WS messages; event payloads at 4 KiB. Limits: 120 event attempts/minute/device, 30 connection attempts/minute/device, 120 upgrades/minute/direct IP, 1,000 MQTT sockets and 1,000 live sockets. Reverse proxies share the IP bucket; tune deliberately before a large fleet rollout.

In production, terminate TLS at an HTTPS reverse proxy, set `NODE_ENV=production` and `FRAME_PUBLIC_ORIGIN=https://admin.example.com`, and forward WebSocket upgrades for `/mqtt` and `/live` to loopback. Devices use `wss://admin.example.com/mqtt`; the simulator rejects non-loopback plaintext WS. TLS termination is documented, not provisioned or certificate-tested by this change.

Browser `/live?device={UUID}` requires the existing HttpOnly session cookie, an exact same-origin Origin header and workspace ownership. It sends a current device and latest 30 commands on connect/reconnect and after changes. Sessions are revalidated before snapshots and once per second. Viewers may read; only admins create commands through CSRF-protected HTTP POST. Each session may open ten live sockets. Slow clients are disconnected rather than queued indefinitely.

## Messages

Event IDs are UUIDv4, generated once and reused on retransmission. Unknown versions, types/fields and invalid enums are rejected. Receipt time is server-owned. JSON examples (replace placeholders with UUIDv4 values):

```json
{"v":1,"id":"<event UUID>","type":"heartbeat","availability":"available","health":"healthy","firmware":"sim-1","config":"1"}
{"v":1,"id":"<event UUID>","type":"offline"}
{"v":1,"id":"<event UUID>","type":"ack","commandId":"<command UUID>"}
{"v":1,"id":"<event UUID>","type":"result","commandId":"<command UUID>","outcome":"succeeded","message":"Diagnostic passed"}
```

Availability: `available`, `busy`, `maintenance`. Health: `healthy`, `warning`, `fault`. Firmware/config strings are 1–64 characters; result message at most 500. Outcome: `succeeded` or `failed`. Media uses HTTPS, not MQTT.

Clients may set an unretained offline event as last will on their own events topic. The server records offline from the authenticated disconnect lifecycle, so late wills from older connections cannot overwrite replacement state. Missing heartbeats become stale after 30 seconds; stale/offline resets availability and health to unknown. Backend restarts mark formerly online devices stale until a fresh heartbeat arrives. Transport connect alone does not imply hardware readiness.

Commands are unretained QoS 1 messages:

```json
{"v":1,"type":"diagnostic","id":"<command UUID>","expiresAt":1789000000000}
```

The POST request key deduplicates browser retries. Commands persist with actor, creation/expiry times, ack/result timestamps and status. One in-flight diagnostic per device; expiry is 30 seconds. Pending/acknowledged commands retry with the same ID every five seconds and on resubscribe. Broker PUBACK is not execution success. State moves from pending to acknowledged, then succeeded/failed; absent results become timed-out. Late results and terminal-state replays cannot change that outcome. Devices must reject expired commands and cache results by command ID before returning them.

## Persistence and boundaries

SQLite transactions commit event dedupe, command state and audit together. Dedupe survives reconnects and restarts. Commands recover from SQLite; the embedded broker uses clean, in-memory sessions and never retains executable messages. Run one process per database. Authorized reconnect snapshots recover browser state without replaying a lossy event feed.

Dedupe IDs and command/audit history currently have no automatic deletion. Plan disk monitoring and an explicit archival/replay-horizon policy before high-volume use. Clustering, firmware rollout, hardware semantics, per-location grants and production TLS validation remain follow-up work.

Tests use real MQTT.js/ws clients against Aedes for auth/ACL/retained-message rejection, payload validation, scoped browser upgrades, credential rotation/revocation, role/CSRF boundaries, heartbeat/results, simulator modes and persisted replay/audit rollback. Docker is not required.

References: [Aedes](https://github.com/moscajs/aedes), [MQTT.js](https://github.com/mqttjs/MQTT.js), [ws upgrade authentication](https://github.com/websockets/ws#client-authentication).

## Overview activity monitor

Overview places a read-only map beside MQTT activity. The feed polls authenticated `/mqtt/activity` every three seconds; users can pause/resume it for reading. On small screens the panel stacks below the map.

RX entries represent validated application events accepted from an authenticated device, including duplicate attempts (labelled ignored). TX entries represent diagnostic command forwarding attempts after topic/expiry checks, not confirmed delivery or execution. Device acknowledgement/results appear as separate RX entries. Server-generated disconnect state is not labelled as a received MQTT message.

The process retains at most 1,000 recent records across workspaces in memory. Each response contains the latest 100 available entries for the signed-in workspace; no client-supplied workspace selector is accepted. The buffer is empty after restart and is a live monitor, not durable audit history. Entries contain receive/forward time, device identity, direction, type and allowlisted status/command identifiers. CONNECT packets, raw payloads, firmware/config strings and arbitrary result messages are excluded. Provisioning passwords never enter this buffer. Existing persisted command and audit history remain available separately.

## Payment analytics extension

The v1 uplink also accepts validated `payment` events. See [analytics.md](analytics.md) for its UUID transaction ID, integer minor-unit amount, currency, timestamp, dedupe and trust contract. Device/command events retain their existing behavior. The activity monitor displays a payment summary without customer or payment secrets. Analytics history is persisted separately from the short-lived activity buffer.

Payment and refund report schemas, retry requirements and analytics behavior are documented in [Analytics](analytics.md#payment-uplink-contract).

Order uplinks and private S3 photo references: [MQTT orders](orders.md).


## Customer payment and deferred print integration

See [Customer printing](customer-printing.md#payment-uplinkdownlink) for the canonical `payment_update` downlink, backend-only payment confirmation, deferred target printers and authenticated S3 manifests. Device-reported payment telemetry does not grant printing entitlement.
