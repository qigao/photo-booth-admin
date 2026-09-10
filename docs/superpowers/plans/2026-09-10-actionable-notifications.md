# Actionable Notification Plan

Execute inline with writing-plans, test-driven-development and independent requesting-code-review. Scope #38/#43 and #67 A8.

- [x] Add scoped notification paging and total unread count tests covering more than 100 notifications, per-user reads and revocation; observe failing tests.
- [x] Implement authoritative counts/pages, scoped alert deep link and AJAX read action with CSRF. Keep Operations page notification form removed.
- [x] Extend shared message modal with safe DOM actions; protect against stale AJAX responses after close/open/revocation; WebSocket refresh only page one, preserve later-page selection.
- [x] Add Chrome mark-read/deep-link tests and backend access tests. Run build/full backend/browser checks, review, publish stacked draft PR and update #38/#43/#67.

Reading a notification does not acknowledge an alert or resolve a ticket. Reads are user-specific. No external notification delivery or real hardware readiness claim. All actions remain in shared modal windows.

Delivered with independent review, build/type checks, 282 backend tests and 15 Chrome tests. Live pagination and delayed read-response switching covered in Chrome. See docs/actionable-notifications.md. Full #38 objective remains active.
