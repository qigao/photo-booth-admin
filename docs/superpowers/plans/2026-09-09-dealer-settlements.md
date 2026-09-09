# Dealer settlements implementation plan

> **For agentic workers:** Use superpowers:subagent-driven-development to implement and review these tasks.

**Goal:** Implement #42 reconciliation and settlement records with traceable evidence, versioned rules, scoped access and modal management.

**Architecture:** Copy confirmed payment/refund facts into an immutable ledger using stable evidence identifiers. Generate a bill snapshot for one location, currency, source and Shanghai date range; freeze it at review and record subsequent corrections separately. Runtime payment integrations remain separate from bookkeeping and simulated evidence.

**Tech Stack:** TypeScript, SQLite, Express/EJS, Alpine, HTMX and daisyUI.

**Spec:** [Dealer roadmap](../../dealer-roadmap.md), [Issue #42](https://github.com/qigao/photo-booth-admin/issues/42).

## Global constraints

- Every grant must supply both the action and the historical location scope; filter before aggregation and export.
- Read pages summarize; creation, review, adjustments and receipt recording use modal windows.
- Never combine currencies or simulation with real evidence. Net receipts are not profit.
- No automatic transfer. Real payment-channel and physical-device acceptance remain separately tracked.
- Use integer minor units, bounded arithmetic, explicit rounding and idempotent operations.

## Task 1: Ledger, rules and bills

Files: `src/settlements.ts`, migration 15 in `src/database.ts`, `test/settlements.test.ts`.

- [x] Write failing examples for partial/cross-period refunds, version changes, fee rounding and repeated evidence.
- [x] Synchronize confirmed channel or simulation evidence, excluding MQTT-only monetary reports; retain historical order location.
- [x] Add append-only rule versions by location/currency/effective time. Initial historical rules are explicit; later changes cannot rewrite frozen bills.
- [x] Calculate each payment fee as half-up percentage plus fixed fee; original payment fees are retained on refunds. Apply cumulative refund-share differences using the original payment rule, in the refund's actual period; persist allocation order to preserve reviewed snapshots under late evidence.
- [x] Build draft snapshots; prevent double billing of ledger entries. Review freezes the snapshot, payable records authorization, paid requires a receipt reference and reason.
- [x] Mark simulated receipt separately (`simulated_paid`), never as real paid.
- [x] Append reasoned corrections to reviewed bills without changing their original snapshot.
- [x] Reconcile missing confirmation, amount differences, duplicate confirmation and missing/ambiguous rule evidence.
- [x] Run focused core tests and obtain an independent review.

## Task 2: Authorized routes, UI and export

Files: `src/settlement-routes.ts`, `views/settlements/page.ejs`, `src/store.ts`, `src/app.ts`, `views/partials/sidebar.ejs`, `test/settlement-http.test.ts`.

- [x] Wire `SettlementStore(db, authorize, audit)` into PlatformStore.
- [x] Expose scoped read pages, separate mutation endpoints and CSV export with audit and formula escaping.
- [x] Build filters for location, currency, source and dates; display gross, refunds, net, fees, due, pending and receipt status.
- [x] Show discrepancy rows and bill detail with evidence links; keep operational actions in separate native dialogs.
- [x] Test HTTP/CSRF, direct foreign IDs, mixed role scopes, export and simulation labels.
- [ ] Review keyboard/modal focus and small screens if a browser connection is available; record missing evidence otherwise.

## Task 3: Integration and delivery

Files: `test/schema-fixtures.ts`, `docs/settlements.md`, `docs/tracking.md`.

- [x] Extend old-schema test fixtures to remove migration 15 tables in dependency order.
- [x] Build and run the full suite; fix reviewer findings with regressions.
- [x] Back up the live v14 database, rehearse migration on an isolated copy and compare existing business facts before updating the local service.
- [x] Commit and push an isolated branch, open a draft PR based on #52 and update #42/#38. Do not merge or close incomplete acceptance gates.

## Open integration evidence

Payment provider, merchant ownership and contract fee/split terms have not been supplied. Rules entered here are explicit bookkeeping inputs, with no invented provider defaults. Confirmed real evidence must come from a verified adapter; simulation can exercise the complete bookkeeping path while that integration remains open.


Verification checkpoint: root build passed and 115/115 full tests passed; independent settlement re-review passed 15 focused tests with no blockers. v14→v15 isolated upgrade preserved 14 prior business tables. Local service upgraded; six authenticated pages and CSV passed. Browser discovery returned no available browser, so keyboard/visual acceptance remains open.

Delivery: draft [PR #53](https://github.com/qigao/photo-booth-admin/pull/53), based on #52; #42 and #38 updated. No merge or issue closure.
