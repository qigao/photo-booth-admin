# Overview financial metrics

Tracks #38, #47 and the metric-definition portion of #67 A7. Overview remains the unified entry point with its read-only map and shared event windows. Order and device history stay on separate pages.

Today's CNY summary distinguishes device-reported gross payments from recorded confirmed payments, successful refunds and net receipts (confirmed payments minus successful refunds). Refunds for earlier orders belong to the day the refund succeeded. These are locally recorded success timestamps, not an assertion about a provider's settlement date or bank receipt. Net receipts are not profit. Data source remains controlled by the backend; simulation and channel rows are never combined.

The lightweight finance query reuses the same permission-scoped payment/refund rows as supporting detail pages. Shanghai midnight is inclusive and the displayed snapshot cutoff is inclusive. Payment/refund links carry that cutoff, currency, source and timezone. Empty accessible datasets yield zero; unavailable queries yield an em dash. Missing financial permission returns null amounts and hides the financial section. No financial writes or schema migration are involved.

Ready for customers counts fresh available devices separately from busy, blocked and unknown devices, using the existing operations status rules and selected backend source. The online ratio remains a connectivity measure. Missing or stale component evidence does not establish readiness.

WebSocket frames update values, links and observation time together. Permission revocation clears and hides monetary values; restoration can show them without reloading. Session termination clears displayed overview values. The runtime excludes volatile cutoff metadata from change detection, preserving the existing 15-second idle heartbeat while sending changed business data promptly.

Validation includes Shanghai start/as-of boundaries, a prior-day order refunded today, unsuccessful refund exclusion, currency/source/location separation, immediate permission changes and summary/detail equality. Chrome verifies live refund/net updates, navigation to refund evidence, permission removal/restoration, session termination and mobile overflow. Independent review found timestamp-driven redundant frames; the idle-WS regression failed before the fix and passed afterward. Build and 287 backend tests pass; all 17 Chrome browser tests pass.

Remaining #47/#67 acceptance includes the wider metric navigation/availability comparisons and provider event-time completeness. Actual merchant integration, bank settlement, hardware observations and production pilot gates remain open under #38.

