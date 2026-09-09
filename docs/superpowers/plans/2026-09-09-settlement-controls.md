# Settlement Controls Implementation Plan

> **For agentic workers:** Use executing-plans to implement the tasks inline.

**Goal:** Prevent self-approved bills and unverified receipt records from becoming settled balances.

**Architecture:** Extend the existing transactional settlement aggregate with pending receipt evidence and an independent verify/reject transition. Keep the existing schema and terminal historical bills unchanged. Recheck live reconciliation before payable, receipt submission and verification.

**Tech Stack:** TypeScript, SQLite, Express, EJS, Alpine, native modal dialogs.

**Spec:** `docs/operations-finance-audit-2026-09-09.md`, findings A5 and A6 (partial delivery).

## Constraints and policy

- The existing location-scoped `settlement.review` capability remains required for financial mutations. Identity separation is enforced even for owners: creator cannot review, receipt recorder cannot verify/reject. Reviewer may record; creator may independently verify another person's receipt.
- A receipt must contain an integer amount equal to the absolute bill balance, currency, direction, actual receipt timestamp no later than submission, reference and explanation. Zero balances use the same independently reviewed zero-close record.
- Submitted evidence leaves the bill payable and pending totals unchanged. Only independent verification produces a terminal status. Rejection retains evidence and permits replacement. Request keys and references cannot be reused across rejected records or other bills in the same workspace/source.
- Legacy terminal bills retain their original values and are labelled as historical records without independent verification. No invented verification history or automatic bank transfer.
- Live reconciliation differences block progression. This phase does not add exception waivers, case assignment, period locks, partial bank receipts or separate cashier role templates; these remain tracked by #67.
- All actions use modal windows; backend chooses simulation source.

## Task 1: Domain controls

Files: `src/settlements.ts`, `test/settlements.test.ts`, `test/dealer-home.test.ts`.

- [x] Add tests: `assert.throws(() => store.reviewBill(actor, bill.id), /creator/i)`; receipt submission stays `payable`; recorder verification fails; independent verification settles; rejected evidence survives replacement; wrong amount/currency/future date and duplicate reference fail; live discrepancy prevents progression.
- [x] Run `npx tsx --test test/settlements.test.ts` and observe intended failures.
- [x] Add `verifyPayment(actor, id, input, now)` and `rejectPayment(actor, id, input, now)` with audit, fresh authorization and transactional idempotency. Extend payment evidence with optional compatibility fields; new submissions require them.
- [x] Adapt prior arithmetic tests to separate actors and full receipt evidence, then run settlement and dealer-home tests.

## Task 2: Modal workflow and HTTP checks

Files: `src/settlement-routes.ts`, `views/settlements/page.ejs`, `test/settlement-http.test.ts`, browser regression.

- [x] Add HTTP coverage of recorder self-verification 409, independent verification 303, scoped 404, pending balance and evidence CSV.
- [x] Parse numeric receipt fields, dispatch verify/reject, export recorded/verified/rejected history.
- [x] Add amount/currency/date inputs, independent verification and rejection dialogs; hide self-review and self-verification actions with clear explanation. Label historical receipt evidence honestly.
- [x] Run type checks, build, backend and Chrome browser checks.

## Task 3: Review and delivery

- [x] Review concurrency/idempotency, stale authority, historical compatibility and reconciliation behavior.
- [x] Commit on `feat/settlement-controls`, push and create a draft PR targeting `feat/print-fulfillment`; update #67 and settlement issue with completed controls and remaining gaps.

Execution: completed inline in the existing linked worktree. Pending/rejected evidence is stored within the existing payment JSON field to preserve schema 24 and frozen snapshot constraints. Independent review and date regression passed; full build, 276 backend tests and 13 Chrome tests passed. See `docs/settlement-controls.md` for scope and remaining audit work.
