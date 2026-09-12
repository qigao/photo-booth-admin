# Independent deployment and cutover runbook

This is the operational boundary for the three products. The Node/EJS app is
kept as a rollback source and is not deployed as the new frontend backend.

## Build and deploy separately

1. Build `web-frontend/` with only public `VITE_API_BASE_URL` and
   `VITE_WS_BASE_URL`; publish its `dist/` to the web server/CDN with SPA
   fallback to `index.html`. Do not copy `.env`, Go binaries, or Node source.
2. Build `web-backend/` with `go build ./cmd/server` or its Dockerfile; inject
   database, storage, payment, JWT/OIDC, Flowie and MQTT secrets through the
   backend server secret mechanism. Do not mount frontend output.
3. Build `miniapp/` independently for each platform; embed only its public
   HTTPS API origin. Platform private keys, payment credentials and MQTT
   credentials remain on the Go server.

The three origins may be on different servers. Configure exact CORS and
WebSocket origins in the backend and verify `/health`, `/ready` and `/metrics`
from the deployment network.

## Staged switch

1. Take a native database backup and record the backup ID, schema version,
   current Node process version, Go commit, frontend artifact digest and
   miniapp package versions.
2. Export any retained Node core data to a reviewed snapshot using
   `docs/architecture/legacy-data-migration.md`; run the Go importer dry-run.
3. Deploy Go in shadow/read-only mode where practical. Compare operator scope,
   station inventory, dashboard totals, order/media counts and payment/refund
   evidence against legacy snapshots. Do not dual-write payment or settlement
   records.
4. Switch one API slice at a time by changing the SPA/miniapp public API
   origin. Watch `/metrics`, structured logs, MQTT traces, outbox depth,
   command ACK/result latency and readiness diagnostics.
5. Keep the Node service, original database backup and the Go `/api` rollback
   alias until browser/native acceptance and the real device fleet cutover are
   complete. Never point two writers at the same live SQLite database.

## MQTT fleet gate

Only canonical Go topics are enabled by default. Before moving a device, sync
its Go principal/ACL, provision a new device credential, verify camera and
trident event uplinks plus command ACK/result downlinks, and confirm payment
and refund evidence in the Go ledger path. Old Node topic traffic is not
silently accepted. The target migration does not provide a legacy-topic
bridge; devices still using the old topics must be upgraded and provisioned
with the Go principal before they are admitted.

## Rollback and restore

- If the SPA artifact is bad, restore the previous static artifact and point it
  back to the retained Node/rollback API origin.
- If the Go API is bad, stop Go writes before restoring the database backup;
  restore through the database-native backup tool, verify row counts and
  ownership scopes, then start the retained Node service. Do not copy WAL files
  or live SQLite files while a writer is running.
- If only MQTT is unhealthy, leave the durable Go outbox stopped/retrying and
  do not replay payment commands manually. Reconcile the outbox and traces
  after service recovery; broker PUBACK is not device execution success.
- Do not roll back a completed payment or settlement by deleting rows. Use the
  Go reconciliation workflow and immutable correction records.

Record the incident, artifact digests, backup restore result, MQTT trace IDs and
the decision to resume or retry. A rollback is not a production cutover pass;
repeat the relevant parity and device acceptance gates before switching again.
