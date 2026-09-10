# Business performance within Analytics

Implementation issue: #111; parent: #38; requirements: #47. This design follows the user's removal of the duplicate Dealer home and their requirement to keep device history and order/photo records on dedicated pages.

## Current evidence

- `/dealer` redirects to Overview. `views/dealer/home.ejs` has no active rendering entry after that redirect.
- `DealerHomeStore.report` already computes confirmed flows, distinct paid-order denominators, location comparisons and observed serviceability. Existing tests cover their definitions and scope.
- `/analytics` currently displays device-reported payments/refunds and reliability, with day/week/month grouping. It is not a substitute for confirmed-payment analysis.
- Overview now has daily financial/readiness/workload entries. Supporting records have historical filter modals. Neither should become a second analysis dashboard.

## Destination and navigation

Add `/analytics/business`, requiring `analytics.read`, as a second view within Analytics. A shared navigation row links **Device reports** (`/analytics`) and **Business performance** (`/analytics/business`) and marks the current view with `aria-current="page"`. Switching views opens that view's default query; do not imply that unsupported device/location filters transfer between views.

Keep the shared sidebar's existing Analytics item. Keep `/dealer` redirecting to `/`. Do not restore the old homepage, add another sidebar item, or duplicate the Overview map, live device counts, workload entries, order records or photos.

## Page content

Use a short Business performance heading, a Filter records button and visible Day / Week / Month grouping buttons. Reuse the new native filter dialog for dates, location, currency and timezone. Its form action must be supplied by this route; source remains hidden and grouping is retained. Grouping submissions preserve all current normalized filters. No frontend simulation control.

Show period receipts, refund flow, net receipts, distinct paid-order count, average paid order value, cohort refund rate and revenue per earning device. State that net receipts are before fees and are not profit. Keep numerator/denominator text adjacent to ratio values.

Use ECharts grouped receipts/refunds bars for both period trend and location comparison. Retain server-rendered aggregate tables inside initially collapsed details so exact values remain accessible if charts cannot load. These tables contain aggregate buckets and locations, never order IDs, photo references or device message history.

If `device.read` permits it, show historical serviceability and observation coverage, plus aggregate comparison by location. Busy time counts as serviceable. Unknown time is excluded from the serviceability denominator and included in the eligible-time coverage denominator. Empty or zero-denominator values display Unknown rather than zero percent. Do not infer serviceability from online status.

Expose supporting-record links for the current interval and optional selected location. Their destinations retain independent authorization. Do not embed supporting records directly on Analytics. Device history remains reachable from the existing supporting-record/device pages.

## Data and authorization

Reuse `DealerHomeStore.report` as the authoritative calculator; do not introduce browser-side financial aggregation or query the device-report analytics endpoint for confirmed money. The route passes normalized filters and a deliberately limited view model containing finance, historical device aggregates, update time and permitted filter locations. Do not serialize unused order/settlement sections into the chart payload.

Chart payloads contain only currency, trend and location financial aggregates. Use JSON escaping for `<`, ECharts rich-text tooltips, no HTML interpolation of names, and the existing chart lifecycle/resize behavior.

Resolve permissions on every request. Restrict filter location choices to the union of `analytics.read` and `device.read` scopes used on this page, rather than unrelated order/ticket/settlement permissions. Each report section still uses its own scope. A selected location outside these page scopes must return 404 even if an unrelated permission authorizes its name elsewhere. A permitted device-only location may show readiness with no financial section. Accounts with no analytics access receive 403 at this route.

Keep existing source semantics: `channel` for confirmed channel/physical observations, `simulation` for backend-generated evidence. Default follows server configuration. No device-reported payment may contribute to confirmed gross or cohort metrics. The UI should explain that confirmations are required and preserve the configured evidence boundary, without presenting simulation controls.

Use no-store responses. GETs do not synchronize a ledger, create a bill, persist observations or write business audit events. The page is a report snapshot with an explicit update time and reload/refresh link; do not imply live financial chart updates.

## Definitions and boundaries

Retain the existing definitions in `docs/dealer-home.md`: inclusive date inputs, exclusive UTC end, at most 366 days, selected UTC/Shanghai calendar, Monday-start weeks, CNY/USD/EUR kept separate, confirmed-flow dates, distinct paid-order cohort, partial refunds counting as refunded orders, earning-device denominator, and unknown observation coverage.

Do not silently replace period metrics with today's metrics. The default is the existing last 30 calendar days. This work does not solve all-period exception/settlement backlog or real payment-provider integration.

## Required evidence

HTTP: missing analytics permission 403; foreign and unrelated-permission-only location 404; section-specific omission; malformed query 422; no-store; source/denominator/location agreement with the existing report; no business writes; no raw order/photo evidence embedded.

Browser: enter through the actual Analytics view link; day/week/month submissions preserve dates/currency/timezone/location; filter modal updates a real contrasting fixture; receipt/refund bars render with actual expected series values; zero-denominator and no-device-permission states are readable; location supporting link opens scoped records; explicit finance revocation denies the next request; no horizontal overflow at 390px; focus/keyboard and exact aggregate tables work.

Run existing backend and browser suites, installed Chrome focused coverage and build/typecheck. Obtain independent review, inspect desktop/mobile renders and update GitHub tracking. Existing green tests alone do not prove the new entry or charts are usable. No merge or production deployment is authorized by this design.
