# Overview financial metrics implementation plan

Execute inline in the existing isolated admin-dealer worktree, using TDD and independent review. Tracks #38, #47 and #67 A7; preserves the user's unified Overview, read-only map, backend-controlled data source and separate business detail pages.

Architecture: add a lightweight today-finance query to DealerHomeStore using the same scoped payment/refund rows as its detail pages. Snapshot carries explicit reported payment and confirmed gross/refund/net amounts, date/currency/update time and current readiness counts. Render compact summaries and update them through the existing WebSocket. No migrations or payment mutations.

- [x] Add failing domain tests: Shanghai midnight/as-of boundaries, prior-day orders refunded today, failed/pending exclusion, currency/source/location isolation and permission revocation; amount totals equal linked details.
- [x] Implement todayFinance and today-refunds details. Keep local confirmation timestamps explicit; recorded net receipts do not imply settlement or profit.
- [x] Replace ambiguous income UI with reported payments and recorded confirmed/net/refund metrics; add readiness summary separate from connectivity. Reuse layout skill and existing styles. Links navigate to detail pages; no inline orders or device data.
- [x] Verify HTTP/WebSocket permission changes and browser amount updates/navigation/mobile layout. Run build/backend/browser suites and independent review.
- [x] Document remaining production gates, commit and push a draft PR on feat/audit-search-export, update #38/#47/#67 and local service.

