# Order responsibility implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Execute inline in the existing isolated dealer worktree; user authorization to continue implementation persists. No additional approval choice is required.

**Goal:** Give each exception order an explicitly assigned responsible member and an evidence-based next step without changing payment/print/refund authority.

**Architecture:** Add a scoped responsibility store and immutable assignment history beside the existing order workflows. Derive guidance from existing evidence and action eligibility, and render it inside the existing review modal with one assignment modal.

**Tech Stack:** TypeScript, node:sqlite, Express/EJS, Alpine.js, native dialogs and Playwright.

**Spec:** `docs/order-responsibility.md`

## Global constraints

- Assignment grants no additional permission and introduces no second fulfillment state machine.
- Use the order's immutable workspace/location, including after device transfer.
- Preserve independent refund approval and source separation.
- All assignment edits use a native modal; no external notification, merge or production switch.
- Existing migration26 business rows must survive migration27 and restore unchanged.

### Task1: Transactional scoped responsibility storage

Files: create `src/order-responsibility.ts` and `test/order-responsibility.test.ts`; modify `src/database.ts` and `src/store.ts`.

Interfaces: export `OrderResponsibilityStore` with `view(actor: User, orderId: string)`, `candidates(actor: User, orderId: string)` and `assign(actor: User, orderId: string, input: {assigneeId: string|null; expectedRevision: number; requestKey: string; reason: string})`. View contains `revision`, `assigneeId`, `assigneeLabel`, `assigneeAvailable`, `updatedAt`, `updatedBy` and `history`; history entries include previous/new IDs, actor, reason, request key and revisions. Candidate result is `{id: string; label: string}[]`. Expose it as `store.orderResponsibility` with existing authorize/user/membership callbacks; do not duplicate role templates.

- [x] Write failing tests using two workspaces, three locations and two file-backed database connections. First read is unassigned/revision0; assignment to an eligible reader yields revision1 and one event. Same request adds no event; changed request payload or another authorized actor reusing the same key conflicts409; expectedRevision0 after revision1 conflicts409.
- [x] Run `npx tsx --test test/order-responsibility.test.ts` and verify the missing behavior fails.
- [x] Append migration27 and implement the store in one transaction. Use an order composite foreign key and unique event request key; begin immediate before checking revision and eligibility. Resolve candidates through active membership plus current permission scope, never `users.role` alone.
- [x] Cover clearing, reassignment, actor/candidate revocation, foreign orders and candidates, archived/historic ownership, two concurrent writers and close/reopen. History is immutable; changing eligibility changes the derived available flag, not assignment history.
- [x] Run the focused tests and migration/recovery regressions. Commit the store/migration together with its tests after independent review.

### Task2: Recorded actors and deterministic next steps

Files: create `src/order-next-step.ts` and `test/order-next-step.test.ts`; modify `src/order-workflows.ts`, `src/print-jobs.ts` or `src/devices/telemetry.ts` only where an existing action eligibility rule needs a shared authoritative read helper.

Interfaces: `orderNextStep(input)` takes `WorkflowSummary`, actor ID and an eligibility map keyed by existing action IDs. It returns `{code: string; message: string; actionId: string|null; blockedReason: string|null}`. Every offered action must have an eligible entry. The workflow detail prepares a scoped `actorLabels: Record<string,string>` for recorded actor IDs, using only membership in the order workspace.

- [x] Write table-driven tests for all12 spec priorities, including failed refunds, failed capture/legacy printing, an approved refund blocked by an unknown print attempt, simultaneous refund/print exceptions, absent source confirmation, unknown counters and unsupported capabilities. Use hand-written expected next action or waiting reason; do not derive expected results with the helper under test.
- [x] Run `npx tsx --test test/order-next-step.test.ts` and verify failures for the missing policy.
- [x] Implement priority selection and eligibility-gated guidance without mutations. Retain all existing stage evidence. If action eligibility currently differs between UI and command execution, add a failing HTTP/store regression and centralize the correct rule before using it.
- [x] Verify role limitations and distinct action actor labels; no current assignee may be fabricated from the last command requester. Commit with focused checks and independent review.

### Task3: Assignment modal and HTTP/browser integration

Files: modify `src/workflow-routes.ts`, `views/orders/operations.ejs`, `views/orders/print-review.ejs`; create `views/orders/responsibility.ejs`, `test/order-responsibility-http.test.ts`, `test/browser/order-responsibility.test.ts`.

Interfaces: GET order detail includes responsibility view, candidates only when order.manage is allowed, scoped actor labels and nextStep. POST `/orders/operations/:orderId/assign` consumes `_csrf`, `assigneeId` (empty means clear), `expectedRevision`, `requestKey`, `reason`. Existing queue filters remain intact through success/errors. The assignment action must not enter a generic catch that loses the assignment draft or original status.

- [x] Add HTTP failures for unauthorized candidate/view access, CSRF, stale versions, revoked operator/target and conflicting key. Assert no writes or audit on denial; 409/422 reopens only the assignment modal and retains bounded reason/selection.
- [x] Add browser failures for absent assignment UI, assignment persistence, unavailable assignee display, selection isolation, concurrent stale form and unchanged current owner after rejection. Include a viewer who can see responsibility but cannot reassign, and verify independent refund actions are not granted by assignment.
- [x] Implement compact Handling content and native modal. Restore its opener after Escape/cancel; expose clear/unassigned explicitly in the select. Show recorded actors beside their own attempts/events, separately from the current owner.
- [x] Run `npx tsx --test test/order-responsibility-http.test.ts test/browser/order-responsibility.test.ts`, then the existing order filter/refund/print browser scenarios. Verify both focus boundaries,390px and guidance transitions with real user actions.
- [x] Review code independently and commit the usable route/template/browser feature together. Route and template locals must be deployed together; avoid breaking the running local service while preparing changes.

### Task4: Migration rehearsal and tracked rollout

Files: update `docs/dealer-acceptance-ledger.md` and `docs/browser-acceptance.md`; keep generated test/backup artifacts under ignored `data/recovery-check` or the established backup directory.

- [x] Copy the live schema26 database using the existing backup API; never copy an open SQLite main file without its backup mechanism. Rehearse migration and restore on isolated copies, compare every existing business table and integrity checks, then verify new responsibility history persists across reopen.
- [x] Run `npm test`, `npm run build`, `npm run test:browser` and the new scenario with explicit Chrome. Capture exact results; investigate failures before claiming success.
- [x] Obtain independent review of the complete change; address critical/important findings and rerun affected checks.
- [x] Verify the live process and database path, create a pre-update backup and update the authorized local service. Verify an authenticated order detail and assignment modal without mutating existing live orders. Preserve simulator/S3 configuration and never print secrets.
- [ ] Push stacked draft PR(s), link #38/#41/#49 and the responsibility tracking issue, and update the ledger with precise remaining gates. No merge or production-readiness claim.


Execution evidence (2026-09-10): backend316/316, Chromium30/30, focused Chrome3/3 and build pass. Storage, route/modal, shared admission and complete integration received independent review; two integration findings were reproduced and fixed. Migration rehearsal retained69 business tables and both restored schemas; the local service is on27 with authenticated modal verification. Store and integration are committed together as a usable feature rather than split intermediate commits. GitHub publication remains the final tracking step below; full #38 acceptance remains open.
