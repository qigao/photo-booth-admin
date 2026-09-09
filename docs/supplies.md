# Consumables management

Tracks #44 under #38, stacked on device delivery PR #55.

`/supplies` provides scoped stock, per-model configuration, device remaining quantities, low reminders and history. `/devices/:id/supplies` provides device detail. Profile changes, stock adjustments, replacement and inspection use modal dialogs. Physical and simulation profiles, loads, stock and observations are separate; no physical capacities are invented.

Profiles define paper sheets, ribbon print cycles, units per copy and low threshold. Replacement atomically debits location stock and creates a load UUID with a profile snapshot. Inspection records a new baseline. Quantities, actor, reason and original observations remain in scoped history; stock cannot become negative. Transfers and relocation invalidate current applicability while retaining historical scope.

## MQTT and counting

A v1 `supplies` event contains `id`, `loadId`, `sequence`, `paperRemaining`, `ribbonRemaining`, `printCounter` and `occurredAt`. The load must match device, source and custody. Sequence/time/counter checks reject stale evidence. Counter resets make remaining quantities uncertain until inspection or replacement.

Terminal print fulfillment may include `supplyLoadId`, `printedCopies` and `wastedCopies`. Accepted terminal results consume printed plus wasted units once per operation. A reprint uses a new operation ID. Successful legacy results without quantity estimate one copy; unknown failed waste makes quantities uncertain. Orders, payment amounts and photo counts never consume stock.

Explicit current load evidence takes precedence over inferred operation start. A mismatched load or observation before the current baseline cannot debit it. Without explicit load evidence, pre-install operation starts cannot debit the new load. If retained late states reveal a pre-install start after an inferred debit, quantities become uncertain; inspection supersedes that evidence. Original bounded observations remain available in escaped history details.

Available copies are the minimum of remaining paper/ribbon divided by their units per copy. UI displays provenance, confidence and time. Unknown or uncertain quantities cannot claim precise availability. Low reminders deduplicate per load and resolve on recovery/replacement; renewed low quantities reopen the same reminder. No external notification is sent.

## Verification and local demonstration

- 166 automated tests pass, including 14 consumables tests, actual local MQTT transport, duplicate and late events, counter reset, source/custody isolation, authorization, CSRF and transaction rollback. Strict TypeScript checks and production build pass.
- Independent review verified late-start reconciliation and bounded original observation retention.
- Isolated v18-to-v19 migration preserved original columns in 45 business tables, with integrity and foreign-key checks passing. Local service upgraded only after backup and rehearsal; nine authenticated pages return 200.
- Local simulated device `SUPPLIES-DEMO` has explicit 100-sheet/120-cycle capacity and 85 simulated prints, leaving 15 available copies with a low reminder. Duplicate delivery does not double-debit. Its temporary credential is revoked. This is not physical printing or payment evidence.

Backup: `C:/projects/photo-booth/admin/data/backups/pre-supplies-1788947177740.sqlite`. Rehearsal: `C:/projects/photo-booth/admin-dealer/data/recovery-check/supplies-1788947177740.sqlite`. For rollback, stop writers, preserve the current database and its SQLite sidecars, restore the consistent backup as a separate database, and start the v18 application against that restored path. Do not run v18 code against v19 data or downgrade schema in place. Reconcile writes after the backup before production rollback.

Actual browser visual/keyboard acceptance and physical consumables telemetry remain open. Draft PR does not mean merged or production accepted.
