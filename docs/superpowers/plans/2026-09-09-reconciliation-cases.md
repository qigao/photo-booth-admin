# Reconciliation Cases Implementation Plan

> **For agentic workers:** Use executing-plans inline in the existing linked worktree.

**Goal:** Persist financial discrepancy ownership and independently reviewed resolution without waiving unresolved evidence.

**Architecture:** Schema 25 adds a scoped case aggregate with immutable identity and append-only history. A separate case store consumes current reconciliation/evidence projections from SettlementStore. Reads never modify cases; current evidence is inspected on every decision and bill progression.

**Tech Stack:** TypeScript, SQLite, Express/EJS, Alpine and native dialogs.

**Spec:** `docs/operations-finance-audit-2026-09-09.md` A6 and `docs/settlement-controls.md` remaining discrepancy cases.

## Policy

- Identity is workspace/location/order/source/currency/difference type, deduplicated across views.
- A finance user can open and claim a case, add a note, and submit a resolution with an evidence reference and reason only after all live differences for that order/source/currency disappear.
- A different finance user approves or returns the submission. Approval binds to the exact submitted evidence fingerprint; changed evidence requires a new submission. Claim/submit/decide use expected revisions to reject stale forms.
- New or recurring differences remain live blockers even for previously resolved cases. Case state never overwrites source money or suppresses the live detector. Related open cases also block bills until independently resolved.
- Finance writes require fresh location-scoped settlement.review; reads require settlement.read. All history and audits commit together. No GET mutations.
- Modal case controls, visible owner/state, and specific bill blockers. No partial bank settlement, period locks, or exception waivers in this slice.

## Task 1 — Case domain and migration

Files: src/reconciliation-cases.ts, src/settlements.ts, src/database.ts, test/reconciliation-cases.test.ts, test/schema-fixtures.ts, test/recovery.test.ts.

- [x] Add failing tests for `cases.open(actor,input)`, `cases.change(actor,id,action,{revision,...})`: duplicate open, claim, reject stale forms, reject self-review, changed evidence invalidates approval, recurrence blocks bills, permission/audit rollback.
- [x] Run `npx tsx --test test/reconciliation-cases.test.ts` to observe failure.
- [x] Implement scoped case store and schema 25; expose current fingerprint and differences from SettlementStore; add bill blocker projection.
- [x] Run domain/migration tests. Restore a schema-24 fixture and verify existing business data survives.

## Task 2 — Case dialogs and bill blockers

Files: src/settlement-routes.ts, views/settlements/page.ejs, views/settlements/case.ejs, test/reconciliation-case-http.test.ts, browser test.

- [x] Add HTTP tests for scoped 404, CSRF, persisted cases, review and historical evidence display.
- [x] Provide difference links to GET case dialog, explicit POST opening, claim/note/submit/approve/return actions with revisions, case list and bill-specific blockers.
- [x] Exercise claim and resolution in Chrome, keyboard return and mobile layout.

## Task 3 — Verified delivery

- [x] Independent code review; build, full backend and Chrome tests; safe backup before local schema upgrade.
- [x] Commit and draft PR stacked on #69; update #67 and #42 with completed behavior and remaining gaps.

Execution: completed inline on feat/reconciliation-cases. Independent review completed; build, 279 backend and 14 Chrome tests passed. Verified v24 backup/restore to v25 preserved all 67 existing business table hashes. Local service upgraded after backup. See docs/reconciliation-cases.md for delivered policy and remaining audit work.
