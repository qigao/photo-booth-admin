# Dealer operating home

Issue #47 adds `/dealer` to the shared navigation. The existing `/` Overview remains the read-only monitoring map with MQTT traffic at the right. Management actions and device history retain their existing pages and modal flows. Account provisioning remains independent direct creation, never invitations.

## Dates and financial definitions

The default window is the last 30 calendar days. Users select inclusive dates, CNY/USD/EUR, confirmed channel or simulation, Asia/Shanghai or UTC, and day/week/month chart grouping. Weeks start Monday. The page exposes the exact UTC interval, with an inclusive start and exclusive end, and the report update time. Calendar windows are limited to 366 days and cannot end after today.

Confirmed channel receipts come only from confirmed `channel_payments` with `source=channel`; device-reported amounts do not become channel money. Simulation uses its own payment and refund source. Receipts and refunds are grouped by confirmation timestamp, not the device's reported payment time. Today's receipt card uses midnight in the selected timezone through the report update time independently of the selected historical window.

* Gross receipts: confirmed payments in the selected interval, currency and source.
* Refund flow: succeeded refunds confirmed in that interval, currency and source.
* Net receipts: gross less refund flow, before fees; this is not profit.
* Paid orders: distinct order IDs represented by those confirmed payments. Multiple payment records for one order count once.
* Average paid order value: gross divided by paid orders.
* Cohort refund rate: those paid orders with a confirmed refund by the update time divided by paid orders. This differs from refund flow divided by receipts; even a partial refund counts as a refunded order.
* Revenue per earning device: gross divided by distinct devices represented by confirmed payments. Devices without receipts are excluded from this explicitly named denominator.
* Reported order volume and exceptions: device-reported orders with payment time in the selected interval. Exceptions count distinct orders, even if an order has several exception types.
* Pending settlement: the existing settlement report for the same exact UTC interval, currency, source and authorized locations. Missing fee rules produce an unknown amount with an explanation.

Zero denominators produce unknown values instead of misleading percentages. Payment and refund records remain distinct, and location comparison uses each section's own authorization scope.

## Operational evidence

Currently serviceable means available or busy. Printer, camera, paper, upload, connectivity, lifecycle and maintenance evidence determine readiness through the existing operations service. A busy device remains serviceable. Missing or stale observations are unknown.

Migration 22 introduces prospective readiness intervals. Consecutive observations with the same state, source, location and ownership extend an interval only through the observed timestamp, with a maximum five-second observation gap. Runtime restart boundaries prevent bridging downtime. MQTT ingestion remains committed if readiness persistence fails; the runtime retries observation on the next tick.

Historical serviceability is `(available time + busy time) / (available + busy + blocked time)`. Coverage is known observed time divided by eligible inventory time, clipped to creation, ownership and the selected interval. Both source selections use eligible inventory time; periods supported only by the other source remain unknown. No historical availability is inferred from online status or backfilled before this feature. Missing time and time after runtime shutdown remain unknown.

## Permissions and drilldowns

The server independently resolves fresh `analytics.read`, `settlement.read`, `order.read`, `device.read` and `ticket.read` scopes. Unauthorized sections are absent from the JSON, not merely hidden by the client. A selected location outside every permitted scope returns 404. Each detail endpoint repeats the required permission check. Existing target pages independently enforce their own permissions.

`/dealer/details/:metric` preserves the calendar, currency, source and location filters and paginates 50 records at a time. Payments reconcile to receipts; refunds reconcile to refund flow; readiness durations reconcile to observed state totals. The today-payment link also carries its report-time cutoff. Settlement detail reports pending amounts including settlement adjustments and links to the exact filtered bill list. Numeric UTC bounds display as ISO text and remain intact when applying settlement filters or creating a draft bill. Supporting order, bill, ticket and device links appear only when authorized. Raw device data stays on the existing device data page; its source and currency are preserved, while its existing Shanghai calendar remains independently selectable.

GET requests do not synchronize financial ledgers, create bills, persist readiness or write audit events. Chart labels use escaped JSON and ECharts rich-text tooltips. Server-rendered tables remain available without chart JavaScript.

## Validation and recovery

Automated checks cover permission omission, calendar boundaries, source isolation, denominator handling, detail reconciliation and read-only behavior. A real local MQTT broker test drives available, busy and fault observations, injects persistence failures, and verifies retry and unknown shutdown time. These are test fixtures, not payment-provider or physical-device acceptance evidence.

Before a local database upgrade, back up schema 21 with SQLite `VACUUM INTO`, migrate a copy, compare every original business column, and run integrity and foreign-key checks. Migration 22 adds readiness history without changing existing business records. Rollback requires stopping the server and restoring the pre-upgrade backup with the corresponding schema-21 application; preserve the upgraded database separately if observations must be retained.

Browser visual, keyboard and narrow-screen acceptance must be recorded separately when an in-app browser is available. Responsive markup and HTTP tests alone do not establish that acceptance. No production deployment or PR merge is implied by this implementation.

Validation on 2026-09-09: 216 tests and the full build passed. Schema-21 backup migration to 22 preserved original columns in 59 business tables, with integrity and foreign-key checks passing. Local authenticated smoke checks covered ten pages, both financial source modes, and reconciliation of the two existing financial records. Independent review findings for crash epochs, source-preserving links and exact UTC settlement controls were fixed and regression-tested.
