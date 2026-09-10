# Component health and local alert history

`GET /health/live` returns only process liveness. `GET /health/ready` returns 200 only when the database read probe and in-memory broker observation are healthy; otherwise it returns 503. Both responses contain only a status string. Core readiness is not payment readiness or production acceptance.

`GET /platform/health` requires a current platform administrator session. Authorization is checked both before and after asynchronous sampling. It returns application, database, broker, S3 and payment states, check timestamps/latencies and up to 64 local state transitions. Ordinary dealer roles cannot read system-wide diagnostics. The original transition buffer is process-local. The server also includes a `history` report backed by a bounded local file beside the selected database (`<database-file>.health.json`). It preserves the latest 64 first observations/status changes across normal process restarts. This remains an operator polling interface; no external notification is sent.

States are healthy, unavailable, unknown and unconfigured. The payment component is explicitly unconfigured until a real provider adapter exists. A missing S3 sentinel configuration is unknown. Probe exceptions produce a generic failed state; raw messages, credentials, endpoint names, object keys and signed URLs are not returned.

The production entry point samples every five seconds and caches results for five seconds. Asynchronous probes have a one-second deadline and receive an abort signal. Concurrent refreshes share the current sampling work. A probe that ignores cancellation remains the sole outstanding attempt for its component; it is not repeatedly launched. Late results from aborted attempts cannot restore health. A fresh successful attempt is required. Synchronous database calls cannot be preempted by a JavaScript timer; the lightweight query verifies read access, not writable capacity or full database integrity. Use the recovery inspection tool for integrity verification.

Broker health uses its process-local healthy flag and recent timer tick, separately from database observations. Shutdown immediately makes readiness unavailable before asynchronous broker shutdown begins; liveness remains available while the HTTP process drains.

## S3 probe

Set `FRAME_HEALTH_S3_KEY` to an existing stable sentinel object in the configured photo bucket. The probe sends only HeadObject through the same validated S3 endpoint and read credentials as photo access. It does not require bucket administration permissions, write/delete an object, or check versioning/lifecycle/backup configuration. Use a dedicated stable object in deployment; a deleted demonstration image is not a reliable permanent sentinel. A successful check proves that object metadata is accessible with those credentials, not that every photo or storage policy is correct.

The operator must separately verify HTTPS/WSS routing, payment-provider integration, alert consumption, production backup coverage and the full pilot acceptance under #49. Actual application credential rotation and a manual demonstration photo restore are recorded in [storage acceptance](storage-acceptance.md). No external messaging is configured by this change.

Initial validation on 2026-09-09: 236 tests and the full build passed. Tests include permission revocation during an asynchronous probe, bounded outstanding checks, late-result rejection, immediate shutdown readiness and real local MQTT broker status. Local liveness/core-readiness returned 200; the ordinary dealer administrator was correctly denied platform diagnostics. A separate HeadObject check of an existing demonstration photo succeeded without storage mutation. At that stage no permanent sentinel key was configured, so the S3 state remained unknown. The later deployment below configures and verifies a dedicated sentinel.

## Actual local S3 monitoring

On 2026-09-09 a dedicated stable sentinel was provisioned under the already-approved demo dealer prefix, independently of order photos and their collection deletion. It contains only a non-sensitive ownership marker. The local protected environment now sets `FRAME_HEALTH_S3_KEY`; neither read nor delete credential policy was broadened. Remote root authentication provisioned the object, while all ongoing application probes use the limited read credential and HeadObject only.

Before configuration/restart, the original environment was preserved with its restricted ACL and SQLite backup verification passed at schema23 with66 tables. The running journal then recorded S3 changing from unknown to healthy. Application, database and broker stayed healthy; payment remains explicitly unconfigured.

A controlled missing-sentinel rehearsal subsequently verified the actual running monitor:

1. Verify the sentinel's ownership marker, then remove only that object.
2. Observe the running server persist S3 `healthy → unavailable` while the other core components remain healthy.
3. Verify `/health/ready` still returns200 and the existing demonstration thumbnail/preview both work. This is the documented separation between core readiness and S3 diagnostics.
4. Restore the same owned sentinel in a `finally` recovery path and observe persisted S3 `unavailable → healthy`.

Both transitions were observed in the live health journal. The sentinel is restored and retained for continued monitoring. Existing photos, order mappings, bucket settings and credential policies were unchanged; no external notification was sent. This proves controlled object-unavailability detection and recovery through the deployed S3 probe. It does not prove a whole-storage outage, host-failure detection, payment-channel health or external alert delivery.

## Persistent local history

The history file contains only a format version, five fixed component statuses, timestamps and up to64 transitions. Each first observation is recorded (including unknown/unconfigured), followed by status changes only. A fresh sample is compared with the restored statuses, so restarting during the same fault does not duplicate it. `from: null` means the first retained observation for a newly initialized journal. Current component checks are still the source of live state; historical timestamps are not a freshness guarantee.

Updates use a restricted new temporary file, file fsync and rename over the prior journal. The file is separate from SQLite so a failed database probe can still be recorded if the filesystem works. It is a single-process file, not a multi-writer log. The parent must exist and be writable; Unix file creation mode is0600 and Windows ACLs must protect the deployment directory. File fsync/rename does not establish host/power-loss durability or off-host backup; parent-directory metadata and storage guarantees remain operator concerns.

`history.persistence` reports unknown before any write, healthy after successful load/write, or unavailable after a failed write. `persistedAt` records the last successful saved revision. On write failure, recent changes stay in the bounded in-memory buffer and the next uncached sample retries, even if component statuses have not changed. More than64 retained transitions discard the oldest; a crash before successful retry loses the unsaved changes. A subsequent process cannot reconstruct them. Do not mistake in-memory events for confirmed persistence while unavailable.

An existing oversized, malformed or unreadable journal stops server startup with a generic error and is left untouched for inspection. It is not silently reset. Preserve the file, investigate and select a deliberate new recovery location if required. The file contains no database path, S3 object keys, probe exception text or credentials, and diagnostics require current platform authorization. Raw journal paths and storage exceptions are never sent in health responses.

Synchronous filesystem writes cannot be preempted by the asynchronous probe deadline and may delay the event loop on slow storage. Use local monitored storage. Process or host failure cannot be detected by this process's own journal; an external liveness monitor and configured notification delivery are still required. Planned shutdown is represented by the live readiness endpoint, not a synthetic persisted component incident.

Local rollout evidence (2026-09-09, dcd393b): after a verified schema23/66-table backup, the local server was restarted with persistent history enabled. The journal contains five observations: application/database/broker healthy, S3 unknown and payment unconfigured. Public probes returned200 and ordinary dealer diagnostics returned403. No schema migration, external notification or production deployment was performed. All254 tests/build and both commit CI checks passed.
