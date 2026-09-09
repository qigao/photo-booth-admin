# Device delivery and ownership (#40)

Device lifecycle pages provide delivery, activation, relocation, disable/resume and transfer actions in native dialogs. `/device-transfers` is a scoped inbox. A source-side transfer permission starts a request; a destination-side matching grant accepts it. Completion rechecks both confirming accounts under the write transaction, or requires an explicit, currently authorized platform override and handover reason. One pending transfer per device prevents concurrent handovers.

New registrations start delivered. Existing devices retain the legacy compatibility state. Physical activation requires an authenticated current-credential heartbeat within 30 seconds; simulated observations do not activate physical equipment. Credential rotation clears observations, and delivery/relocation/completion revokes credentials, increments the version, clears live component/capability state, closes online spans and cancels outstanding commands. Disable rejects physical and simulation connections; resume requires a new credential and activation.

Ownership snapshots retain workspace, location, name, serial and effective bounds. Completed handovers preserve old orders, S3 photo keys, payment/refund facts, settlement evidence and repair history under their original scope. Order and order-operations pages use stored device snapshots rather than the current device owner. Historical analytics clip coverage to the owner's periods; original simulated historical spans remain attributed to their first known owner without rewriting snapshots.

## Offline reports

The server determines the authenticated device's owner; payloads cannot supply a workspace. A handover establishes a cutoff, and old credentials immediately cease access. Events preceding that cutoff or referencing a previous dealer's originals enter a durable quarantine, bounded to 1000 events per device and 8 KiB per event. Full queues reject admission atomically. UI exposes scoped reason/count summaries, not raw old-owner financial or photo payloads. Duplicate and quarantined traffic summaries omit amounts, photo counts and identifiers.

Within a dealer, a previously recorded original payment can still fix the historical location for late order/refund reports after relocation. A cross-dealer transfer back to a former owner starts a new custody period: its former originals cannot be extended using the new credential. Original receipts at the exact handover millisecond are conservatively isolated. Initial registration has no prior owner, so its first-owner historical demo data remains supported; an explicit delivery or handover creates the cutoff. Legacy migration cannot reconstruct unknown earlier moves.

Quarantined data is never replayed automatically. Attribution needs separate review against original authenticated evidence; this increment preserves that evidence without claiming it belongs to either dealer's revenue.

## Validation and recovery

152 tests and the strict build pass. Tests cover two-party confirmation, revoked permissions, explicit platform override, transaction rollback, immutable snapshots, historical financial/photo reads, old-owner pending refunds, simulation distinction, credential rotation, real MQTT and browser WebSocket disconnects, quarantine/deduplication and A→B→A custody boundaries. Independent review findings were fixed and rechecked.

The v17→v18 isolated rehearsal preserved original columns in 41 tables and passed integrity/foreign-key checks. Consistent backup: `admin/data/backups/pre-device-delivery-1788945742222.sqlite`. Stop writers and restore a complete backup to a clean path with the prior build when rolling back; reconcile later writes separately.

Actual browser visual/keyboard acceptance and physical installation/handover evidence remain open. No external notifications were sent. Draft delivery does not represent merge or production acceptance; #38 and #40 retain those gates.
