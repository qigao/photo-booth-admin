# Component health and local alert history

`GET /health/live` returns only process liveness. `GET /health/ready` returns 200 only when the database read probe and in-memory broker observation are healthy; otherwise it returns 503. Both responses contain only a status string. Core readiness is not payment readiness or production acceptance.

`GET /platform/health` requires a current platform administrator session. Authorization is checked both before and after asynchronous sampling. It returns application, database, broker, S3 and payment states, check timestamps/latencies and up to 64 local state transitions. Ordinary dealer roles cannot read system-wide diagnostics. The transition buffer is process-local and resets on restart; it is an operator polling interface, not an external notification or durable incident queue.

States are healthy, unavailable, unknown and unconfigured. The payment component is explicitly unconfigured until a real provider adapter exists. A missing S3 sentinel configuration is unknown. Probe exceptions produce a generic failed state; raw messages, credentials, endpoint names, object keys and signed URLs are not returned.

The production entry point samples every five seconds and caches results for five seconds. Asynchronous probes have a one-second deadline and receive an abort signal. Concurrent refreshes share the current sampling work. A probe that ignores cancellation remains the sole outstanding attempt for its component; it is not repeatedly launched. Late results from aborted attempts cannot restore health. A fresh successful attempt is required. Synchronous database calls cannot be preempted by a JavaScript timer; the lightweight query verifies read access, not writable capacity or full database integrity. Use the recovery inspection tool for integrity verification.

Broker health uses its process-local healthy flag and recent timer tick, separately from database observations. Shutdown immediately makes readiness unavailable before asynchronous broker shutdown begins; liveness remains available while the HTTP process drains.

## S3 probe

Set `FRAME_HEALTH_S3_KEY` to an existing stable sentinel object in the configured photo bucket. The probe sends only HeadObject through the same validated S3 endpoint and read credentials as photo access. It does not require bucket administration permissions, write/delete an object, or check versioning/lifecycle/backup configuration. Use a dedicated stable object in deployment; a deleted demonstration image is not a reliable permanent sentinel. A successful check proves that object metadata is accessible with those credentials, not that every photo or storage policy is correct.

The operator must separately verify HTTPS/WSS routing, S3 credential rotation, payment-provider integration, alert consumption, backup recovery and the full pilot acceptance under #49. No external messaging is configured by this change.

Validation on 2026-09-09: 236 tests and the full build passed. Tests include permission revocation during an asynchronous probe, bounded outstanding checks, late-result rejection, immediate shutdown readiness and real local MQTT broker status. Local liveness/core-readiness returned 200; the ordinary dealer administrator was correctly denied platform diagnostics. A separate HeadObject check of an existing demonstration photo succeeded without storage mutation. The running server has no permanent sentinel key configured, so its S3 state remains unknown rather than inheriting that one-time result.
