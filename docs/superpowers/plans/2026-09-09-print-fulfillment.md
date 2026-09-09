# Payment and Print Fulfillment Implementation Plan

> **For agentic workers:** Execute inline with superpowers:executing-plans, using test-driven-development for each task.

**Goal:** Connect confirmed payments to durable print attempts, partial completion, refund holds and consumable evidence (#67 A1–A4).

**Architecture:** Add PrintJobStore with one job per paid order and stable attempt IDs. Reuse authenticated MQTT fulfillment receipts and existing supplies accounting. A capability-gated print.execute/print.query protocol uses durable device receipts; unknown attempts are queried, never replaced automatically.

**Tech Stack:** TypeScript, SQLite, Express/EJS, Alpine, MQTT over WebSocket, node:test, Playwright.

**Spec:** docs/operations-finance-audit-2026-09-09.md

## Global constraints

- Payment confirmation and initial job creation share a transaction; MQTT reports alone never confirm real money.
- All business operations use modals. No frontend simulation controls.
- Existing hardware must explicitly advertise printProtocol=1; no commands to incompatible devices.
- Refunding does not replenish paper. A dispatched print with no final receipt blocks refund execution and further printing until reconciled.
- Preserve workspace/location/source isolation and historical ownership; no physical credentials changed.
- Real payment adapter and physical printer acceptance remain open. A5–A9 are separate audit workstreams.

## Task 1: Persistent job, quantity and refund rules

Files: src/print-jobs.ts, src/database.ts, src/order-workflows.ts, src/store.ts; test/print-jobs.test.ts.

Interface: PrintJobStore.ensurePaidOrder(actor,orderId,now) inside caller transaction; summary(workspaceId,orderId); plan(actor,orderId,copies,reason); retry(actor,orderId,key,reason); holdForRefund(workspaceId,orderId); assertRefundSafe(workspaceId,orderId).

- [x] Write real SQLite cases: payment confirmation twice creates one job; unknown package quantity stays awaiting_plan; a 2-copy job receiving 1 successful copy has 1 outstanding; running/unknown attempts block refunds and retries; scoped actors cannot edit foreign orders.
- [x] Run `npx tsx --test test/print-jobs.test.ts`, observe missing behavior.
- [x] Implement migration and transitions, count terminal quantities per attempt, retain unknown quantities as unknown. Wire payment creation, refund hold and execution guard inside existing transactions.
- [x] Re-run tests and existing order-workflows/supplies/settlements tests.

## Task 2: Reliable delivery and device simulator

Files: src/devices/telemetry.ts, src/devices/runtime.ts, src/simulator-print.ts, src/simulator.ts, src/simulation-daemon.ts; test/print-mqtt.test.ts.

Interface: commands(device,source,now) returns capability/ownership/actor-checked envelopes; forwarded(device,source,envelope,now) persists before send; ingest(device,event,source,now) links stable operationId to attempt in telemetry transaction.

- [x] Write MQTT tests for same attempt redelivery, partial receipt + supplies debit, restart/query result, refund request stopping undispatched work, and incompatible device no dispatch.
- [x] Observe failures before adding printProtocol validation, runtime dispatch and durable simulator handling.
- [x] Implement simulator result cache before publication, partial/failure/timeout scenarios, and backend-only confirmation of explicitly configured demo orders.
- [x] Verify MQTT/permissions/source tests and build.

## Task 3: Order modal and acceptance

Files: src/workflow-routes.ts, views/orders/operations.ejs, docs/print-fulfillment.md; test/workflow-http.test.ts, test/browser/print-fulfillment.test.ts.

- [x] Write HTTP/browser acceptance: job quantity displayed, set plan and retry via modal; actual/unknown consumable observations; refund error shows why a running print blocks processing.
- [x] Implement modal actions with CSRF and backend permissions; remove legacy reprint bypass for managed jobs; add partial/unknown/missing-plan exceptions.
- [x] Run build, complete backend suite and focused browser acceptance. Review migration on isolated database only.
- [x] Commit/push and create a draft PR linked to #67/#41/#44. Record remaining real adapter/hardware gates explicitly.

Execution note: first phase uses result reconciliation instead of device cancellation or refund-before-result overrides. Native cancellation, compensation permissions and incremental copy progress remain explicit follow-up scope in docs/print-fulfillment.md.
