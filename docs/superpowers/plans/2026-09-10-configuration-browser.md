# Configuration browser and rollback capability UI

Tracks #38/#45/#49. Execute inline in the existing isolated worktree with test-first changes and independent review.

- [x] Reproduce unsupported Rollback button/modal in HTTP test; gate it by current source-matched config-apply and config-rollback capabilities and show a clear reason.
- [x] Real Chrome: scoped draft creation/editing, field-difference and affected-device review, publish, unsupported deployment status and retry modal. Verify keyboard focus, narrow screen and revoked form rejection.
- [x] Verify supported rollback controls remain available using source-matched reported capability evidence. Keep backend authorization/version/capability checks intact.
- [x] Build/tests, review, bounded acceptance documentation, draft PR on #78 and local service update. Physical firmware rollback remains open.

