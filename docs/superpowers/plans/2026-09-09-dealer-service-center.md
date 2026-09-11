# Dealer service center implementation plan

> Execute with superpowers:subagent-driven-development in the existing isolated admin-dealer worktree, branch feat/dealer-service-center based on PR59. Root owns integration, independent review and delivery; bounded core/UI tasks run independently.

**Goal:** Implement issue #48 under #38: device warranty/contact/history, replenishment request lifecycle with modal operations, existing ticket associations, instructions and scoped/idempotent behavior.

**Architecture:** ServiceCenterStore persists warranty revisions, procurement snapshots and ticket links. Existing OperationsStore remains the only repair state machine. Receiving uses SuppliesStore within the same SQLite transaction as the request transition, making stock and receipt history atomic. No supplier API, automatic payment or external notification.

**Stack:** Existing TypeScript/Express/EJS/SQLite/Alpine/daisyUI. No dependencies added. All users independently created; no invitation workflow.

## Decisions and invariants

- `/service` lists scoped device service cards and procurement requests. `/devices/:id/service` selects device detail, with warranty, contacts, existing repair tickets and associated procurements. All mutations use native modal dialogs. `/service/help` provides operation instructions including units, cancellation and physical/simulation boundaries.
- Warranty records have UTC calendar start/end (inclusive, strict YYYY-MM-DD, start<=end), contact name/email/phone, notes, revision and change history. Empty record means unknown, not expired/uncovered. Updates require reason and optimistic expectedRevision. Preserve earlier snapshots. Device custody/location identity is snapshotted. Former owners can read their historical records only under historical scope; new owners do not inherit prior dealer contacts. Current-device editing requires fresh service.manage at its current location and current custody. Warranty is recorded information, not automated manufacturer verification.
- Requests have immutable workspace/location/source/model, paper/ribbon quantities (integer0..1000000, at least one positive), optional device/custody snapshot, reason, requestKey and bounded status history. Units are the existing Supplies inventory units, never ambiguous packs. Sources device/simulation stay isolated. A selected device must match current workspace/location/model and custody when creating. Requests are delivered to the snapshotted location; device relocation never silently retargets stock.
- Status graph: submitted→confirmed/rejected/cancelled; confirmed→shipped/cancelled; shipped→received/cancelled; terminal received/rejected/cancelled. Rejection/cancellation require reason; shipped requires manual carrier/reference evidence, received requires receipt reference and confirmed exact full quantities. No partial receipt in this first version: discrepancy means do not confirm receipt; resolve via the linked operations ticket. A cancellation after shipment requires a return/failed-delivery explanation and never adjusts inventory.
- Each create/transition requestKey is unique within workspace, canonical input fingerprint checked. Identical retry returns the original result without duplicate stock/history/audit; conflicting key reuse409. Fresh permissions rechecked even on retries. Transitions also require expectedRevision, stale409. No reverse transition or received cancellation.
- service.read controls read sections, service.manage controls warranty/request/status/link writes. Receipt also independently requires supplies.manage at the receiving location. Scope-role pairs never broaden each other. Platform admin is not an automatic dealer data bypass. Optional ticket linking additionally requires ticket.read and ticket.update at the historical ticket location; ticket must match workspace/location/device/source when procurement has a device. Do not return ticket payload/status to a user lacking ticket.read. Warranty histories and procurement source/location snapshots are never retargeted on transfer.
- Existing tickets can be linked through a dialog to warranty/current device and procurement IDs; store associations separately with the warranty revision snapshot. The UI links existing `/operations/tickets/:id` and its own ticket history instead of duplicating repair status. On a device transfer new-custody users cannot link old-custody tickets merely because the device ID matches.
- Receipt is one SQLite transaction: request still shipped/current revision; permissions fresh; inventory checked for integer overflow; stock increment, supplies history, service transition and audit all commit or all roll back. SuppliesStore exposes an explicit transaction-only receipt helper that fails outside a transaction. Existing adjustStock transaction behavior remains unchanged.
- GETs are read-only/no audit mutations, paginated50. Strict scalar parsing, generic out-of-scope404/403, escaped EJS values, no raw input errors as HTML. Page forms carry CSRF, UUID request keys and expected revisions. Avoid actor spreads in persisted JSON; use actorId only.

## Task1 core and atomic stock integration

Own `src/service-center.ts`, migration23 in `src/database.ts`, `test/schema-fixtures.ts`, receipt helper in `src/supplies.ts`, `test/service-center.test.ts`.

Interfaces: `ServiceCenterStore(db,{scope,authorize,audit,supplies,operations})`. Export report/detail types early to UI. Methods `report(actor,input,now?)`, `device(actor,id,input?,now?)`, `saveWarranty(actor,input,now?)`, `createRequest(actor,input,now?)`, `transition(actor,id,input,now?)`, `linkTicket(actor,input,now?)`. Filters source/deviceId/locationId/page. Core defines exact typed data contract and communicates it before UI implementation.

- [ ] Write failing tests for role/scope/custody isolation, unknown warranty/calendar/revisions, status graph and conflicting keys, physical/simulation stock isolation, receipt atomicity and audit failure rollback, revoked retry permission, duplicate receipt, ticket association scope/custody/history.
- [ ] Implement append-only migration23 preserving existing data and default no warranty/no requests. Add cleanup to test/schema-fixtures.ts for downgrade fixtures.
- [ ] Implement transaction-only supplies receipt helper and ServiceCenterStore with safe integer bounds, scoped reads and immutable snapshots.
- [ ] Run `npx tsx --test test/service-center.test.ts`, then typecheck. No commit/push; send root test evidence and contracts.

Core acceptance example (use actual fixture IDs):
```ts
const shipped = service.transition(owner, request.id, { action:'ship', expectedRevision:confirmed.revision, requestKey:'ship-1', reference:'TEST-TRACKING', reason:'Simulated shipment' });
const receipt = { action:'receive', expectedRevision:shipped.revision, requestKey:'receive-1', reference:'TEST-RECEIPT', reason:'Counted full delivery' };
service.transition(owner, request.id, receipt);
service.transition(owner, request.id, receipt);
assert.equal(supplies.report(owner.workspaceId,{source:'simulation'},null).inventory[0].paper, 100);
```

## Task2 routes, modals and instructions

Own `src/service-center-routes.ts`, `views/service/page.ejs`, `views/service/help.ejs`, `test/service-center-http.test.ts`. Export `installServiceCenterRoutes(app,store)` using `store.serviceCenter`.

- [ ] Write red HTTP tests authentication, CSRF, duplicate/repeated scalar filters, permission revocation, cross-workspace IDs, escaped contact/reference text and source-preserving navigation.
- [ ] Build compact cards/list with filter controls and explicit source/status/quantity/date labels. Device detail shows recorded warranty dates/contact, linked existing repair history, procurement history; modal operations include warranty edit, new request, confirm/reject/ship/receive/cancel and ticket-link selection.
- [ ] Modal headings, close/cancel, native dialog keyboard behavior, explicit labels, visible submission errors and no operations spread inline. No nested dialogs. Successful POST303 to exact source/device context. Error response preserves safe readable error; no raw HTML interpolation.
- [ ] Instructions explain quantities, no partial receipts, retry safety, permissions, custody behavior, source isolation and no automatic supplier/payment action. Existing ticket action navigation remains available to appropriate roles.
- [ ] Run focused HTTP tests and typecheck; report no browser acceptance if browser unavailable. Do not modify root navigation/store/app.

## Task3 root integration, review, verification and tracking

Own `src/store.ts`, `src/app.ts`, shared sidebar, existing device navigation links, root integration tests and `docs/service-center.md`.

- [ ] Wire `store.serviceCenter` after supplies/operations and install routes after auth. Add shared Service center navigation gated service.read and a device-service link in existing device management.
- [ ] Verify receipt transaction across real PlatformStore + HTTP, actual linked OperationsStore ticket and warranty snapshots, transfer/return-to-old-owner custody isolation, duplicate/revoked requests. Avoid tests that merely mirror implementation.
- [ ] Request independent review, fix concrete findings, run full216+ test suite/build.
- [ ] Back up live schema22, rehearse23 preserving all original business columns/integrity/FK, then upgrade local compiled app and exercise labeled simulation request lifecycle without external supplier/payment calls.
- [ ] Record documentation, scan staged secrets/diff, commit/push draft PR based onPR59; update #48/#38 with tests/CI and open browser/physical/provider acceptance. No merge and no full-goal completion claim.
