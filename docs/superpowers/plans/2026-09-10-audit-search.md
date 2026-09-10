# Audit Search and Export Plan

Execute inline using writing-plans, test-driven-development, better-accessibility and independent code review.

Goal: make historical dealer audit evidence discoverable without weakening workspace-level audit authorization. Tracks #38, #39/#42 traceability and #67 A9.

- [x] Add failing HTTP/domain tests for more than 200 events, exact actor/action/target filters, valid Shanghai dates, stable pagination during concurrent appends, foreign workspace isolation and immediate revocation.
- [x] Implement transactional `queryAudit(actor,input,limit)` with a stable through-ID bound; 100 rows/page, CSV max 5000 records and explicit rejection beyond the export bound. Existing internal `audit(ws)` remains compatible.
- [x] Add GET filter controls and pagination, plus an export confirmation modal; export uses CSRF-protected POST, formula-safe CSV and export audit evidence. No edits/deletion of audit records.
- [x] Browser test filter/page/export modal and download. Build, full tests, independent review, draft PR stacked on #72 and issue updates. No schema migration.

The export is a bounded snapshot of locally stored audit records, not proof of complete external payment/hardware activity. The broader #38 objective remains open.

