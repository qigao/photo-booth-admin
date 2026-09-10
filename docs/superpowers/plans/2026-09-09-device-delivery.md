# Device delivery and ownership transfer (#40)

Use superpowers:subagent-driven-development for independent tasks and review. Branch feat/dealer-device-delivery, isolated admin-dealer worktree, base PR54. Full #38 remains open.

## Contract

- Device lifecycle supports delivered, active and disabled, with explicit delivery/activation/disable/resume records. Existing device compatibility is preserved as legacy; newly registered devices start delivered. Activation requires a fresh physical authenticated heartbeat and current credential; simulation cannot activate physical readiness.
- Ownership history records workspace/location/name/serial and effective start/end. Initial history starts at registration (legacy backfill at creation time is only known ownership, not reconstructed historical moves).
- Cross-dealer transfer requested -> accepted -> completed/cancelled. One pending transfer per device; request authorizes source device.transfer; accept authorizes destination device.transfer; completion rechecks both confirming users' fresh paired grants, or explicit current platform-admin override with reason. Destination IDs are explicit, not a public dealer directory. All writes atomic with audit and immutable handover history. Same-dealer relocation uses device.transfer at both locations.
- Completion sets destination and delivered state, revokes/increments credentials, clears live components/capabilities and cancels pending commands. Runtime immediately invalidates old MQTT/simulation/live sessions. New owner never sees old order/photo facts; old owner keeps its own immutable history and S3 keys.
- Financial event ownership is server-known credential epoch. Old credentials stop at completion. Events before current ownership start or colliding with previous-owner order/payment IDs are quarantined, not automatically attributed using device timestamps. New current-epoch event claims may not rewrite old facts. Fulfillment/refund references without current-epoch original facts quarantine. Quarantine stores bounded evidence, reason and source scoped to the receiving epoch; no cross-dealer payload read through ordinary device UI. No automatic replay. Explain cutoff and resolution requirements.
- All operations use modal windows on device lifecycle subpages or transfer inbox/detail; no business mutations spread across dashboard.

## Tasks

1. Core lifecycle: new src/device-lifecycle.ts and test/device-lifecycle.test.ts, migration18 in src/database.ts. Expose DeviceLifecycleStore(db,authorize,audit,isPlatformAdmin,onChange). APIs settle with UI/root. Strict transactional auth, pending uniqueness, history and credential cutover. Agent-owned.
2. UI/routes: new src/device-lifecycle-routes.ts, views/devices/lifecycle.ejs, test/device-lifecycle-http.test.ts. Scoped inbox and device lifecycle details, standalone native dialogs. Agent-owned after core API contract.
3. Root integration: DeviceRegistry register/relocate/credentials/disabled checks; store/app/runtime/readiness wiring; telemetry ownership quarantine; historical order and analytics queries/snapshots; migration fixtures; meaningful tests for real MQTT credential rejection and prior facts after cross-dealer move.
4. Independent review, full tests/build, consistent backup and isolated migration rehearsal, local smoke, draft PR based on PR54 and updates to #40/#38. Browser/hardware acceptance stays open until evidenced.
