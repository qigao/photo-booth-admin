# Reconciliation investigation cases

Tracks #67 A6 and #42, stacked on settlement receipt controls (#69).

Finance users can track a live reconciliation difference as a persistent case, claim responsibility, record investigation notes, and submit a correction reference and reason for another finance user to review. A case is deduplicated by workspace, historical location, order, evidence source, currency and difference type. Only finance users with current location-scoped `settlement.review` authority can mutate it; `settlement.read` controls visibility.

Case resolution requires **all current differences for the same order/source/currency** to disappear. Correcting a missing rule alone does not resolve its case if the same group still has a payment mismatch. Source payment/refund/rule records must be corrected through their own authorized workflow; a case never modifies financial evidence or grants a waiver. The real payment-provider adapter remains a separate integration task.

Submission stores an evidence fingerprint. Independent approval rechecks the live evidence inside the write transaction, requires an unchanged fingerprint and no differences, and prohibits the submitter from approving or returning their own work. Another reviewer can return changed evidence for investigation. Expected revisions reject stale claim, note and review forms rather than silently repeating a decision.

History retains the actor, time, action, reason, correction reference and evidence fingerprint. Reassignment is an explicit claim recorded in history. Resolved cases with recurring differences show “Difference returned” and can be claimed again. GET requests derive current warnings without mutating saved cases. Live reconciliation always remains a bill blocker, even when an older case is resolved.

Open/submitted cases also block related bills after evidence correction until independent approval. Relation means the bill contains the case's order, or a recorded case evidence timestamp falls in the bill period, with the same historical location, source and currency. Bill details show these case links and exact-period live differences. This is not an accounting period lock or proof of synchronized evidence completeness.

The settlement page has a paginated investigation list (50 per page), independent of date filtering so outstanding work remains visible. Location, currency and evidence source filters still apply. All claim, note, submission and review actions use native modal dialogs. Case details link to the original order and show investigation history; participant accounts are labelled when available in the same workspace.

## Migration and verification

Schema 25 adds the case table, a scope index, immutable identity and deletion protection. Existing monetary tables and snapshots are unchanged. A verified snapshot of the local v24 database was restored in isolation and upgraded: all 67 existing business table hashes were preserved, with integrity and foreign-key checks passing. Backup/restore tests include case ownership and history.

Build and type checks, 279 backend tests and 14 Chrome browser tests passed. The case tests cover stale forms, self-review, changed evidence, audit rollback, scoped visibility, CSRF, escaped notes, recurrence, bill blocking/unblocking, restoration and desktop/mobile modal operation. Independent review found no blocking defects; its policy clarification about resolving the entire evidence group is incorporated above.

Remaining: accounting period locks and controlled reopening, evidence completeness checks, partial bank receipt allocation, dedicated cashier permissions, externally sourced payment reconciliation, and approved evidence-bound exception waivers. Overview financial definitions, actionable notification read states and audit search/export remain separate findings A7–A9.
