# Pricing and device configuration

Tracks #45 under #38; stacked on consumables PR56.

The configuration dashboard supports dealer defaults and explicit location overrides for physical and simulated sources independently. All creation, editing, publishing, retry and rollback operations use modal dialogs. Drafts use optimistic revisions; publication checks the reviewed binding version. Published configuration is immutable. Removing a location override explicitly inherits the dealer default without requiring the operator to change the global default. Default updates preserve explicit overrides. Empty locations retain their drafts and history.

The typed configuration contains 1–8 packages (stable ASCII slug ID, display name, integer minor-unit price, copies), currency, IANA timezone, seven opening intervals, capture countdown and printing enabled. Names may use any language. Closed days use null; split overnight periods across adjacent days. Unknown fields and credential fields are rejected; serialized configuration is bounded to 3500 bytes. There is no arbitrary device secret editor.

## Deployment semantics

Each affected device has independent queued, sent, acknowledged, applied, failed or expired state. Only actual MQTT forwarding records sent, and only a valid device application receipt records applied. Observed heartbeat version, desired binding and confirmed applied version are displayed separately. Capability absence is visible as unsupported. Changing intent supersedes earlier unfinished commands; expiry is checked during forwarding and firmware simulation, including reconnects. Commands last five minutes; the broker sends no retained configuration command.

Heartbeat optionally advertises `configCapabilities: ["config-apply", "config-rollback"]`, independent of order-operation capabilities. Server command type is `configuration.apply` with v1, id/deploymentId, versionId, expectedVersionId, expiresAt, config and rollback. Firmware must compare expectedVersionId to its actual version before applying. Receipt event type `configuration` includes v1, id, deploymentId, versionId, expectedVersionId, sequence, status (acknowledged/applied/failed), occurredAt and bounded message. Duplicate, out-of-order, wrong-source, wrong-custody, expired and revoked-authority receipts cannot activate a version.

Retry creates a new deployment against the current binding. A fresh same-source heartbeat after the last confirmed receipt can supply a new expected version for an explicit retry following a firmware reset; it does not rewrite confirmed history. Rollback requires advertised support and an eligible prior published version. It records its own target while preserving the current published binding; superseded intents cannot be retried. Actor identity and original authorization scope are retained separately from the target binding, and authorization is checked again at dispatch and receipt. Only identity fields are persisted, never credential-bearing actor extras.

The browser receives no MQTT credential or signing secret. UI simulation uses the existing server-owned short-lived lease; configuration authorization checks the currently authenticated lease at runtime and removes that callback on shutdown. Legacy CLI simulation with provisioned credentials remains distinctly simulated. Durable CLI simulator state retains versions and duplicate receipts across reconnects; a new UI simulation session starts a new simulated firmware instance.

## Order prices

Order telemetry may provide `pricing: {versionId, packageId}`. An applicable confirmed deployment at sale time verifies the immutable package snapshot (name, copies, configured price and currency). The order separately retains reported payment amount; mismatches are not rewritten. Legacy or unverified package pricing displays unknown. Duplicate orders cannot change their original pricing reference, even after a later price publication. History stays in its original dealer/location scope after device relocation.

## Verification and recovery

187 automated tests pass, including 21 configuration/simulator tests; strict TypeScript checks and production build pass. Real local MQTT covers sent versus applied, reordered receipts, stable order pricing, firmware CAS conflict, supported rollback, offline expiry/reconnect and UI ephemeral simulation restart/retry. Core/HTTP tests cover location/default authorization, optimistic conflict, credential/lease revocation, empty-location history, source/custody separation, bounded payloads, CSRF and audit rollback. Independent review findings were fixed and rechecked.

An isolated v19→v20 rehearsal preserved original columns in 52 business tables and passed SQLite integrity and foreign-key checks. Backup: `C:/projects/photo-booth/admin/data/backups/pre-configuration-1788948448890.sqlite`; rehearsal: `C:/projects/photo-booth/admin-dealer/data/recovery-check/configuration-1788948448890.sqlite`. Local service was upgraded after backup, and 12 authenticated pages returned 200.

Local `/configuration?source=simulation` contains a separate demo location with two devices: one applied the package configuration and the other explicitly failed. Both short-lived simulators were stopped. This is simulated transport and application evidence, not physical hardware or payment-provider evidence.

Rollback procedure: stop writers; preserve the current database and SQLite sidecars; restore the consistent backup to a separate path; run the v19 application against that restored database. Do not downgrade schema in place or run old code on v20. Reconcile any post-backup writes before production rollback.

Browser discovery currently returns no available browser, so actual visual/keyboard/reflow acceptance remains open. Physical firmware integration also remains open. This increment does not close #38 or imply merged/production acceptance. Workspace history queries currently scan payload collections; assess indexing and retention against production load as part of #49.
