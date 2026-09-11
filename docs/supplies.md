# Consumables management

Original consumables implementation: #44 under #38. Operational workspace refactor: #127 in PR #124.

`/supplies` provides scoped stock, per-model configuration, device remaining quantities, low reminders and history. `/devices/:id/supplies` provides device detail. Profile changes, stock adjustments, replacement and inspection use modal dialogs. Physical and simulation profiles, loads, stock and observations are separate; no physical capacities are invented.

Profiles define paper sheets, ribbon print cycles, units per copy and low threshold. Replacement atomically debits location stock and creates a load UUID with a profile snapshot. Inspection records a new baseline. Quantities, actor, reason and original observations remain in scoped history; stock cannot become negative. Transfers and relocation invalidate current applicability while retaining historical scope.

## MQTT and counting

A v1 `supplies` event contains `id`, `loadId`, `sequence`, `paperRemaining`, `ribbonRemaining`, `printCounter` and `occurredAt`. The load must match device, source and custody. Sequence/time/counter checks reject stale evidence. Counter resets make remaining quantities uncertain until inspection or replacement.

Terminal print fulfillment may include `supplyLoadId`, `printedCopies` and `wastedCopies`. Accepted terminal results consume printed plus wasted units once per operation. A reprint uses a new operation ID. Successful legacy results without quantity estimate one copy; unknown failed waste makes quantities uncertain. Orders, payment amounts and photo counts never consume stock.

Explicit current load evidence takes precedence over inferred operation start. A mismatched load or observation before the current baseline cannot debit it. Without explicit load evidence, pre-install operation starts cannot debit the new load. If retained late states reveal a pre-install start after an inferred debit, quantities become uncertain; inspection supersedes that evidence. Original bounded observations remain available in escaped history details.

Available copies are the minimum of remaining paper/ribbon divided by their units per copy. UI displays provenance, confidence and time. Unknown or uncertain quantities cannot claim precise availability. Low reminders deduplicate per load and resolve on recovery/replacement; renewed low quantities reopen the same reminder. No external notification is sent.

## Verification and local demonstration

- At the original consumables milestone, 166 automated tests passed, including 14 consumables tests, actual local MQTT transport, duplicate and late events, counter reset, source/custody isolation, authorization, CSRF and transaction rollback. Strict TypeScript checks and production build pass.
- Independent review verified late-start reconciliation and bounded original observation retention.
- Isolated v18-to-v19 migration preserved original columns in 45 business tables, with integrity and foreign-key checks passing. Local service upgraded only after backup and rehearsal; nine authenticated pages return 200.
- Local simulated device `SUPPLIES-DEMO` has explicit 100-sheet/120-cycle capacity and 85 simulated prints, leaving 15 available copies with a low reminder. Duplicate delivery does not double-debit. Its temporary credential is revoked. This is not physical printing or payment evidence.

Backup: `C:/projects/photo-booth/admin/data/backups/pre-supplies-1788947177740.sqlite`. Rehearsal: `C:/projects/photo-booth/admin-dealer/data/recovery-check/supplies-1788947177740.sqlite`. For rollback, stop writers, preserve the current database and its SQLite sidecars, restore the consistent backup as a separate database, and start the v18 application against that restored path. Do not run v18 code against v19 data or downgrade schema in place. Reconcile writes after the backup before production rollback.

Browser visual/keyboard validation was added in later increments. Physical consumables telemetry still requires acceptance; a draft PR does not mean merged or production accepted.

## Operational workspace (#127)

The landing view lists device consumables. Search and location/model filters narrow the fleet, while Low, Needs inspection, Unknown and Within threshold identify the next operational task. Summary counts use the complete accessible device selection before status filtering and pagination; unknown quantities never imply a safe remaining count.

Separate Stock, History and Models views keep inventory administration, historical evidence and capacity configuration out of the device list. Lists support10/25/50 rows, default25, with deterministic ordering and total/page navigation. History is no longer limited to the first200 records and supports action and Shanghai-calendar date filters. Device detail provides current-load information and separate history navigation while preserving the originating list.

All changes still use modal forms. A stock row prepares one authorized location/model pair; adding stock for a new pair first selects the pair in a modal. Only that pair's current state is prepared, avoiding a location-by-model state matrix in every page. The state token and request key continue to protect stale submissions and exact retries. History before/after observations open in a read-only modal.

Source isolation, custody checks, MQTT deduplication and late-evidence handling, atomic stock deductions and inspection baselines are unchanged. This refactor does not invent capacities, install loads, adjust stock or migrate the schema.
