# Database and authentication milestone

Implements the HTTP/persistence portion of issue #3, stacked on PR #9.

Decisions: single-host SQLite using Node's built-in driver (Node >=22.13); users belong to exactly one workspace; admin may write and view audit history, viewer may read bookings/export. Store assignment belongs to the upcoming device schema. No live endpoint is introduced until #5, which must reuse the session principal and workspace boundary.

- [x] Add failing integration tests for SQL persistence/import atomicity, login/CSRF/session lifecycle, roles and workspace isolation.
- [x] Add versioned SQLite migration, typed store, password helpers, hashed server-side sessions and bounded login throttling.
- [x] Replace booking persistence; scope queries and writes to the authenticated workspace; audit mutations transactionally.
- [x] Add login/logout UI, role-aware actions, audit history, user provisioning and explicit legacy import CLI.
- [ ] Run strict build, tests and compiled smoke checks; open a stacked PR, track remaining live/device criteria explicitly.

Validation: `npm run build`, `npm test`, fresh database creation and reopen, real HTTP sign-in and mutations, compiled server startup, CI.

Local verification: strict build and five integration tests pass; compiled authenticated routes/assets pass from a different working directory. Independent review found and verified a legacy ordering fix; additional audit rollback, hashed token persistence and future-schema tests pass. Browser visual verification remains unavailable.
