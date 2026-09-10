# Order responsibility and next-step guidance

Parent: #38; acceptance requirement: #41.1; implementation tracking: #99. This specification fills an audited implementation gap, not a new definition of roadmap completion.

## Current evidence

At f2699ff, order detail renders fulfillment stages, print progress, refund requester IDs and actions. Print attempts and command records retain actor IDs but their human-readable actors are not consistently shown. No current order assignee is stored. Button availability and descriptive paragraphs do not identify the person responsible for follow-up. Browser filtering, refunds and print-plan checks therefore do not prove the full responsibility/next-step requirement.

## Behavior

1. Show one compact Handling section inside Order review: current responsible member (or Unassigned / Assigned member unavailable), next required step and its blocking reason. Existing order/print/refund state remains authoritative; assignment introduces no second fulfillment state machine.
2. An actor with `order.manage` at the order's snapshotted location can assign, replace or clear responsibility through a native modal. A reason of 1–500 trimmed characters is required. Clearing does not delete history. Other authorized order readers can see responsibility, but cannot change it merely because they are assigned.
3. Candidates are active members of the order's workspace with `order.read` at that snapshotted location. Assignment grants no additional permission. A finance or clerk member may own follow-up while existing print/refund permissions still govern actions. Do not expose the global member list or foreign-workspace email addresses.
4. Revalidate the actor and a newly selected candidate inside the write transaction. If the assigned member loses access or becomes inactive, retain the historic assignment and show it as unavailable, prompting a manager to reassign. Do not silently choose someone else.
5. Bind responsibility to `(workspace_id, order_id)` and the immutable order location. A device transfer does not move old responsibility or history to the receiving dealer. An assignee is not a lock: other authorized operators can still act, and independent refund approval remains independent.
6. Every accepted assignment records previous/new member IDs, actor, reason, revision and time. Use an idempotency key plus expected revision. Exact replay matches actor identity, assignee, expected revision and reason, and returns the current view without another history event; conflicting reuse and stale revisions return409. Revalidate operator access before replay recognition. Candidate eligibility is required for a new assignment, not for replaying an already accepted historic request.
7. Display recorded action actors separately from responsibility: command requester, print-attempt requester, refund requester/approver and timeline actors when present. Resolve labels only from membership in the order workspace; unavailable/historic actors remain identifiable without exposing another workspace's profile.

## Next-step policy

Guidance explains recorded state and selects existing actions; it must not manufacture confirmation, permission or device capability.

| Priority | Evidence | Guidance |
|---|---|---|
| 1 | Payment missing, mismatched or wrong source | Reconcile payment evidence; device-reported money is not channel confirmation. |
| 2 | A refund is pending and the existing print safety gate blocks its progression | Reconcile the original sent/unknown print attempt before refund processing; do not offer an ineligible refund or duplicate-print action. |
| 3 | Refund requested | Independent refund review; offer existing Review refund only to an authorized different member when all safety gates permit it. |
| 4 | Refund approved/processing with no safety block | Await processor result; state when the payment channel is not connected if that configuration is known. |
| 5 | Refund failed | Investigate/reconcile the failed refund; offer a retry only if an existing eligible processor action exists. Never imply the refund succeeded. |
| 6 | Refund succeeded | Explain refund outcome and print hold; do not suggest more printing. |
| 7 | Print result unknown or an attempt in flight | Await/query the original attempt; do not suggest a duplicate print. |
| 8 | No fixed print quantity | Set the purchased quantity only when the existing action's permission and device-ownership rules permit it. |
| 9 | Confirmed partial/remaining copies | Offer the existing remaining-copy action only when its complete eligibility is met; otherwise explain the specific unsupported/ownership/permission block. |
| 10 | Upload failed or paid order still lacks photos | Retry upload only with declared capability and current ownership; otherwise ask the responsible member to investigate. |
| 11 | Other unresolved failure, including capture or legacy printing without a managed print job | Investigate/reconcile the failed stage. Offer only an existing eligible recovery action; lack of a managed print job is not evidence of completion. |
| 12 | No actionable exception or unresolved failure | No pending recovery step from recorded evidence. This does not assert physical service quality beyond the received evidence. |

Refund processing safety is distinct from review/rejection eligibility: an unresolved print must not hide safe independent review or rejection. The next-step prompt prioritizes reconciling the original print, while the existing manual review modal remains available to an authorized independent reviewer.

At the same priority, use deterministic ordering by recorded creation time then ID. Summarize additional exceptions rather than hiding their stage evidence. Guidance is recomputed on every authorized request. It never queues a command or approves/refunds money itself. If existing frontend/backend eligibility differs, reproduce and fix the discrepancy rather than mirroring the weaker branch.

## Persistence and interfaces

Append migration27 after verifying the current migration26 baseline. Add `order_responsibility` with composite workspace/order primary key, nullable assignee ID, integer revision, updated_at and updated_by; add immutable `order_responsibility_events` with unique `(workspace_id,order_id,request_key)`, expected/result revision, previous/new assignee IDs, actor ID, reason and created_at. Foreign keys bind the order composite key and existing users. Keep assignment history append-only. Existing business rows are unchanged by migration.

`OrderResponsibilityStore.view(actor, orderId)` returns current assignment, eligibility status and the latest100 history entries under order.read. `candidates(actor, orderId)` requires order.manage and returns only `{id,label}`. `assign(actor, orderId, {assigneeId: string|null, expectedRevision: number, requestKey: string, reason: string})` writes atomically under BEGIN IMMEDIATE and returns the current view. Revision0 represents never assigned.

A pure `orderNextStep(input)` consumes the authorized workflow summary, existing action-eligibility results and actor identity. It returns `{code, message, actionId: string|null, blockedReason: string|null}`; `actionId` must correspond to an existing rendered operation, never a caller-provided URL. Actor labels are prepared on the server, not queried through a browser-wide member endpoint.

## Acceptance and rollout

- Store tests cover initial/unassign/reassign, exact replay/conflicting reuse (including another authorized actor reusing the key), stale revisions, two database connections, restart, foreign order/member, location scope, inactive/revoked candidate and actor, and historic order after device transfer.
- HTTP tests cover view/candidate isolation, CSRF, 403/404/409/422, errors staying in the assignment modal without losing reason/selection, and old forms after revocation.
- Guidance tests cover every policy branch, overlapping exceptions, unknown/zero/missing counts, source separation and roles. Assert actual action availability rather than only matching guidance text.
- Browser tests click assignment/unassignment modals, check Tab/Shift+Tab boundaries, Escape/focus,390px, concurrent stale form, persistence and inaccessible candidates. Verify state changes update guidance and recorded actors remain distinct from the current assignee.
- Perform a26→27 backup/restore rehearsal and verify all previous business rows before upgrading the local service. Run appropriate backend/browser checks, typecheck/build and independent review; publish a stacked draft PR linked to #38/#41/#49.
- Real payment, hardware, production deployment and the full roadmap's other gates remain open. This feature sends no external notifications and does not authorize merge or production switching.
