# Dealer operating home implementation plan

> **For agentic workers:** Use superpowers:subagent-driven-development. Existing isolated admin-dealer worktree, feat/dealer-home based on PR58.

**Goal:** Implement #47 dealer operating metrics, location comparisons and exact-scope drilldowns without altering monitoring layout.
**Architecture:** DealerHomeStore reads confirmed financial facts and existing settlement/workflow stores, authorizing each metric independently. New readiness spans record observed serviceability prospectively; missing history remains unknown. /dealer is the operating home; original / monitoring Overview stays unchanged with its read-only map and right MQTT log.
**Tech Stack:** Existing TS/Express/EJS/ECharts/SQLite. No new dependencies.
**Spec:** #47 under #38, role/location metrics, day/week/month, currency/timezone/source/update context, order/AOV/refund/serviceability/per-machine comparison with denominators, exact filtered orders/bills/tickets drilldown, empty/mobile/permission states.

## Metric definitions and constraints

- Source selects channel (confirmed channel money + physical operational observations) or simulation. Never treat device_report money as channel receipts. Currency CNY/USD/EUR separately; timezone selectable Asia/Shanghai or UTC (explicit supported fixed offsets). Range inclusive dates max366days ending no later than today; defaultlast30days. Period day/week/month is chart bucketing, Monday week start. Echo exact UTC start/end and updatedAt. Today receipts use selected timezone today's start through now, independent of chart date range and clearly labeled.
- Financial fields exist only under fresh analytics.read scope. Settlement amounts require their own settlement.read scope. Device fields require device.read; exception counts require order.read; ticket links require ticket.read. Scope-role pairs cannot combine into a broader scope. Unauthorized sections are omitted entirely from JSON, not hidden in HTML. Optional locationId must be within each section's permission scope; out-of-scope section omitted, globally invisible location404.
- Period gross = confirmed channel_payments amount with matching source/currency and updated_at in [start,end). Refund flow = succeeded refund_requests with matching processor_source/currency and updated_at in range. Revenue is gross receipts, net=gross-refunds, not profit. Order volume = reported order cohort paidAt in range of selected physical/simulation source (permission order.read for standalone nonfinancial count; comparisons finance scope queries). Average paid order value = period confirmed receipts / distinct order IDs in those confirmed payments. Refund rate = count of that confirmed-payment order cohort with confirmed refund by now / distinct confirmed-payment orders, not same-period refund cashflow division. Empty denominators null. Revenue per earning device = gross / distinct devices with confirmed period receipts; this denominator is named explicitly and excludes zero-revenue inventory.
- Current serviceable devices = readiness available or busy; busy remains capable of trading, but UI distinguishes available/busy/blocked/unknown. Historical serviceability=(availableMs+busyMs)/(availableMs+busyMs+blockedMs), with unknown excluded and coverage disclosed. Do not substitute online ratio. Missing pre-feature history is unknown. Record readiness at runtime observation ticks; consecutive same-state/source/location/custody points <=5s apart extend only through observed now, never speculate future intervals or bridge downtime. Device/source observation mismatch records no physical evidence. Keep historical location/identity and ownership boundaries; total eligible device-time clipped to creation/ownership and range, gaps unknown.
- Exceptions count distinct reported orders with workflow exceptions in selected period/source/location/currency; do not count multiple exception types as multiple orders. Pending settlement sums existing SettlementStore.report pendingMinor for exact numeric UTC range and matching source/currency/scope; missing fee rules return null with explanation, not zero. No data mutation/sync on GET.
- Metrics link to exact scoped /dealer/details/:metric tables (payments, refunds, orders, exceptions, settlements, readiness). Rows include links to existing authorized order/bill/ticket views; metrics reconciliation uses same filters and timestamps as summary. Device history links always point to /devices/:id/data; do not place raw device history on operating home.

## Task1 Core (agent)

Own src/dealer-home.ts, test/dealer-home.test.ts, migration22 in src/database.ts and test/schema-fixtures.ts. Constructor DealerHomeStore(db,{scope,authorize,operations,workflows,settlements}); methods report(actor,input,now?), details(actor,input,metric,page?,now?), observe(now?) and exported filter/types. Send exact contracts early to root/UI. Readiness interval persistence only observe; report/details GET pure. Reuse existing settlement totals exactly (numeric from/to). Authority callbacks fresh; no actor spread/secrets. Details paginated50 with exact totals/filters.

- [ ] Write red tests: no-finance JSON omission; paired mixed scopes; true channel vs reported/sim money; distinct-order AOV/refund cohort denominator; time boundaries day/week/month UTC/Shanghai; location/historical transfer; missing fee rule/null; summary/detail reconciliation; readonly GET; readiness gaps/source/custody and unknown denominator.
- [ ] Implement core and migration22; focused tests/typecheck. No commit until root review.

## Task2 UI (agent)

Own src/dealer-home-routes.ts, views/dealer/home.ejs, views/dealer/details.ejs, src/client/dealer-home.ts, test/dealer-home-http.test.ts. Export installDealerHomeRoutes(app,store); property store.dealerHome. GET /dealer + /dealer/data + /dealer/details/:metric. Typed scalar filters dates, currency, timezone, source, period day/week/month buttons. ECharts revenue/refund trend and location comparisons with accessible HTML data fallback; client receives only authorized sanitized report. Native safe EJS encoding for script data (escape <), richText charttooltips. Compact KPI/cards/empty states, mobile wrap and source/update context. Exact filter links to details. No mutation UI required; all future operations remain modal. Existing / monitoring untouched.

- [ ] Red HTTP tests auth/scope/financialomission/escapedlabels/invalidrepeatedfilters/timezone/samefiltereddrilldown/readonlynoauditmutation.
- [ ] Implement templates/client/routes againstcorecontracts; tests/typecheck.

## Task3 Root integration and realistic verification

Modify src/store.ts, src/app.ts, src/devices/runtime.ts and shared sidebar/topbar as necessary to add dealerhome navigation; maintain / originalOverview monitoring and explicit /dealer accessible as operatinghome. Runtime calls observe after fresh operations evaluation, errors handled/retried without rejecting committed MQTT messages. Stop/restart gaps must not imply serviceability. Add test/dealer-home-runtime.test.ts for realMQTT component changes/runtime gaps, financeprivilege revocation, historical ownership and metric/drilldown equality. Review existing links filter math; do not reuse Shanghai-only detail filters for UTC windows without exact conversion.

- [ ] Wire and test runtime observation/rootnavigation.
- [ ] Independent spec/qualityreview, fix concrete findings; fulltest/build.
- [ ] Backupv21/rehearsev22 preserveoriginalbusinesscolumns/integrity/FK; upgrade local afterverifiedbuild; simulate labeledfinance/readiness ifuseful, no providerfunds or hardwareclaims.
- [ ] Document formulas/missingdata and recovery, secret scan, commit/push/draft PR basedonPR58, update#47/#38. No merge. Browser/physical/providerproductiongatesremainopen; fullgoalactive.
