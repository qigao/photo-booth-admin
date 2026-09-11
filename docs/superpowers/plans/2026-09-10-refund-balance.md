# Refund remaining balance

Tracks #38/#41/#49. Inline test-first change on existing isolated worktree.

- [x] HTTP regression: confirmed2500, requested1000 -> input maximum1500, after another1500 request no request action; rejection releases capacity. Preserve backend authorization and request idempotency.
- [x] Expose remainingRefundableMinor in workflow summary using same reserving statuses as requestRefund; render balance and use it for request action visibility and max.
- [x] Browser independent approval flow and validation, relevant backend/type/build checks, review, draft PR on #85 and bounded docs. No real payment execution claims.

Evidence: HTTP regression failed before fix; build/typecheck,289 backend and26 Chrome tests passed. Review refinement checks rendered15.00/0.00 and focused Chrome passed. Local service refreshed; authenticated order GET200 includes remaining balance. No schema migration.
