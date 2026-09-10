# Dealer simulated payments implementation plan

> Execute inline with test-driven development and verification before completion.

**Goal:** Independently attribute each dealer's simulated Alipay, WeChat Pay and PayPal receipts and refunds.

**Architecture:** Keep evidence source `simulation` distinct from provider identity. Derive a non-secret simulated merchant identifier from workspace and provider. One order uses one provider/merchant; split tender is outside this increment. Snapshot the payment IDs and route when requesting refunds, preserve approval and printer-safety checks, and reject mixed real/simulated processing. Existing rows remain unattributed rather than receiving invented provider evidence.

**Tech stack:** TypeScript, SQLite migrations, Express/EJS, existing backend simulation daemon.

**Spec:** User decision 2026-09-11: independent dealer collection; Alipay/WeChat Pay/PayPal; simulation only. This supersedes the real-payment input gate for this increment. No provider credentials, SDKs, exchange rates, real money movement, frontend simulator controls or platform collection account.

## Task 1: Route persistence and refunds

Files: `src/database.ts`, `src/order-workflows.ts`, `src/simulated-payment-channel.ts`, `test/order-workflows.test.ts`, `test/recovery.test.ts`.

- [x] Write tests covering all three providers, deterministic per-dealer merchant identities, request-key conflicts, same-order channel switching, refund retry route preservation, cross-workspace denial, and mixed evidence refusal.
- [x] Run `npx tsx --test test/order-workflows.test.ts` and confirm new assertions fail before implementation.
- [x] Add migration 28 with nullable provider, merchant and reference columns on both payment tables and refunds; refund payment ID snapshots default to `[]`. Do not relabel historical evidence.
- [x] Extend `simulatePayment(actor, orderId, {requestKey, amountMinor?, provider?})`. Validate the allowlist; select a stable provider from order ID if omitted. Derive merchant identity server-side. Include provider in replay checks and require a consistent route for subsequent payments on the order.
- [x] Snapshot confirmed payment IDs and common route in `requestRefund`. Validate original evidence and route before `processSimulatedRefund`; retain the same refund reference across retries. Legacy all-simulation refunds may process without a claimed channel.
- [x] Run workflow and recovery tests; update recovery schema assertion to 28.

## Task 2: Visible payment attribution and backend generation

Files: `views/orders/operations.ejs`, `src/simulation-daemon.ts` (only if needed), HTTP/browser workflow tests, `docs/order-workflows.md`, `docs/pilot-integration-gates.md`.

- [x] Verify default backend selection exercises all three providers without frontend input. Existing daemon calls the extended workflow directly.
- [x] Display escaped provider label, dealer merchant, payment reference and refund reference in the existing order-detail modal. Legacy route label is `Unspecified channel`. Keep evidence source visible and operations in their existing modals.
- [x] Add HTTP rendering assertions and browser coverage for payment/refund attribution.
- [x] Update documentation: simulated provider support is the authorized scope; real adapters are future work, not a missing input for this increment.
- [x] Run build, complete backend suite and relevant browser suite sequentially. Review diff for credentials, scope leakage and unintended edits.
- [x] Commit, push, create draft PR based on `fix/owner-grant-scope`, and link issue plus #38. Keep broader roadmap and PR unmerged.


## Verification evidence

- Initial workflow tests failed on missing provider attribution and provider validation; HTTP test failed on absent route details before implementation.
- Full backend suite: 330/330 passed. Build and type checks passed.
- Relevant Chromium browser tests: 3/3 (refund, partial printing, order responsibility). Refund test includes PayPal attribution and completed refund reference in the modal.
- Independent read-only review: no critical/important findings; focused channel, migration and workflow tests 17/17 passed.
- Actual database v27 -> v28 rehearsal: all original columns/rows across 71 business tables preserved; integrity and foreign-key checks passed. Snapshot stored outside Git under ignored recovery-check directory.
- Local service updated to schema 28 after backup. Backend daemon generated attributed receipts. Ready endpoint 200; actual Chrome order-review modal at 390px showed merchant/reference, no simulator button, no horizontal overflow or page errors. Temporary test session revoked.
- Real payment health remains unconfigured by design; this is simulation-only acceptance.

Tracked by [issue #121](https://github.com/qigao/photo-booth-admin/issues/121) and [draft PR #122](https://github.com/qigao/photo-booth-admin/pull/122), stacked on #120.
