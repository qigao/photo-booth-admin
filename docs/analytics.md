# Revenue and reliability analytics

Open **Analytics** in the shared sidebar. ECharts is pinned to 6.1.0 and served locally. Filters select dates (up to 366 days), one/all devices, day/week/month, simulation/device-reported data and CNY/USD/EUR. The calendar is Asia/Shanghai (UTC+8); weeks begin Monday and partial first/last periods are clipped. The 日 / 周 / 月 segmented buttons immediately regroup all charts and tables, preserve other filters and highlight the active period. Charts include grouped payment/refund bars with a net-income line, top-20 device payment/refund bars, online/offline/unknown device-hours, and top-20 fault hours. Use the device buttons below the charts to open device-specific history. Analytics contains aggregate comparisons; individual transaction and period tables live on Device Data.

## Simulated data

Run `npm run analytics:demo -- admin@example.com` with an existing administrator email. This creates an explicitly synthetic venue and three demo devices, then adds 45 days of varied CNY payments, partial refunds, online spans and fault spans. Repeating it does not duplicate payments or refunds. Synthetic history is generated directly and clearly marked; it is not presented as real MQTT traffic or hardware observations. Demo coverage is workspace-scoped. Demo devices never enter device-reported analysis, even if later provisioned.

The default source is Simulation, matching the requested demonstration. The existing backend MQTT simulator uses temporary simulation identities; the legacy CLI uses reserved `sim-*` firmware and is conservatively classified as simulated. A non-sim heartbeat clears the legacy marker, but cannot override a managed simulation identity or demo-device classification. Source labels do not replace payment-provider verification.

## Payment uplink contract

Authenticated devices publish a v1 application event to their existing events topic:

```json
{"v":1,"id":"11111111-1111-4111-a111-111111111111","type":"payment","transactionId":"22222222-2222-4222-a222-222222222222","amountMinor":2500,"currency":"CNY","occurredAt":1788832800000}
```

Only successful gross payments are reported through this event. `id` and `transactionId` must be UUIDv4. Amount is an integer number of minor units, from 1 through 100,000,000; CNY/USD/EUR all use two fractional digits. The event contains no card or customer data. Device/workspace/source come from the authenticated connection, not payload fields. Times must be nonnegative integer milliseconds and no more than five minutes ahead of receipt time. Historical payments are allowed for late onboarding/backfill, including dates before local registration.

Both message ID and workspace transaction ID deduplicate retries. An identical transaction with a new event ID is ignored; conflicting device/amount/currency/time/source is rejected atomically. Values persist in SQLite and survive restarts. Each query keeps currencies separate and checks safe integer totals.

Refund events use the same envelope with `type: "refund"`, a unique refund `transactionId`, and `paymentTransactionId` referencing an already reported payment. The device, currency and source must match that payment; the refund cannot predate it, and cumulative refunds cannot exceed its amount. An out-of-order refund must be retried after the original payment. Retries deduplicate atomically.

Payment and refund bars use each event's own occurrence date. Reported net equals payments minus refunds within the selected period and can be negative. Gross payments and reported net remain before fees and provider reconciliation. Booking amounts are excluded. This feature records refund reports; it does not execute refunds. Channel-signed callbacks, reconciliation, settlement and tax remain outside this increment.

## Availability methodology

Validated heartbeats append or extend compressed online spans with health/source. A heartbeat covers at most the next thirty seconds; explicit offline closes that span. Fault duration is the subset of observed online time reported as fault; fault periods count fault-span starts inside the selected range and do not infer diagnoses before observation.

The server records its own observation coverage. A fresh process starts a new window; tick gaps above five seconds leave gaps. For each device/source, time before its first heartbeat, before collection began, or while the server was not observing is **unknown**. Offline means observed time after first contact without valid online coverage, not proof of a physical fault. Online rate uses online/(online+offline), excluding unknown. Device lifetime is clipped to creation/deletion. Revenue retains archived device history.

Historical demo coverage is independent from runtime coverage and available only in its own workspace's simulation reports. Overlapping coverage/spans are merged to avoid double counting. Query limits require narrowing large fleets (500 devices), event sets (100,000 rows), or fragmented observation windows (10,000). No history is invented for older physical devices. These tables currently retain history without automatic purging; introduce an explicit retention/rollup policy before high-volume fleet deployment.

## Validation

Tests cover source/currency/workspace isolation, real MQTT payment uploads, transaction retries/conflicts, timezone day/week/month boundaries, totals conservation, exact online/fault clipping and unknown gaps, migration/persistence, viewer access, and embedded JSON escaping. Browser click/visual verification remains pending because no browser is connected.

Charts follow [ECharts import](https://echarts.apache.org/handbook/en/basics/import/) and [resize/disposal guidance](https://echarts.apache.org/handbook/en/concepts/chart-size/). Tooltips use rich-text rendering; data tables use escaped text.

## Device data

Open **View device data** from device management, or a device button on Analytics. `/devices/:id/data` defaults to device-reported data; navigation from Analytics preserves its source, date, currency and period filters. Simulation is explicitly labeled and never substituted for an empty real-data view.

The page shows persisted payment/refund reports, original payment references, and device-only period totals/availability. Transaction history is paginated in stable batches of 50. This is not raw MQTT payload retention; the Overview MQTT activity monitor remains separate. Archived devices retain history access through Analytics. Viewers have read access within their own workspace. Large histories remain pageable even if the period summary exceeds aggregation limits.
