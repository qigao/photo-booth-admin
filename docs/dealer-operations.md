# Device operations and direct accounts

Implementation for #43 and the direct-account requirement in #39, stacked on settlement PR #53. Draft status does not mean deployment or hardware acceptance.

Current preferred-stack checkpoint (2026-09-14): the independently deployed
`web-backend` + `web-frontend` + `miniapp` path is tracked in
[`migration-validation.md`](architecture/migration-validation.md). Current
evidence is Go full test/vet, React 109 tests/typecheck/build, root 401 tests,
serial Chromium 43/43, Mini App WeChat/Alipay builds and pilot 11/11. The
operations behavior below remains the product contract; external notification
delivery is deliberately unconfigured and real hardware/broker recovery remain
deployment gates.

## Operations

`/operations` lists scoped device alerts and repair tickets. A compact global alert bar in the admin topbar owns durable in-app notifications; it opens a dismissible modal with unread state, scoped alert links and read actions. Report, assignment, notes, attachments, transitions, acknowledgement, silence and threshold configuration use native dialogs. Tickets retain their original location and source when a device moves. Active assignees must hold a matching ticket-update grant. Closing a ticket does not change device telemetry.

Readiness combines explicit fresh printer, camera, paper and upload heartbeat components. Missing components, broker interruption and observations from an earlier runtime window remain unknown. Explicit disconnection prevents reuse of cached component evidence. Default alert delay is 30 seconds, recovery 10 seconds, escalation 15 minutes and reminders 5 minutes. Silence suppresses delivery, preserving underlying evidence. Alerts and notifications deduplicate; failed evaluation rolls back and retries without rejecting committed MQTT events or terminating the runtime. External notification delivery is not configured and sends nothing.

Attachments are private SQLite blobs: PNG/JPEG/PDF signatures, 2 MiB per file, 10 files and 20 MiB per ticket, content digest deduplication. Downloads authorize the historical ticket location, audit the read and force download with no-store/nosniff. Larger upload parsing follows session, permission and rate checks; CSRF is checked before attachment mutation.

## Independent accounts

Members are directly created with email, initial password and confirmation, fixed role and workspace/location scope. Platform dealer creation provisions a new owner identity. Duplicate email does not link an existing identity. Public invitation acceptance and invitation management endpoints are removed; migration 17 revokes unused invitations. Existing identities and grants are preserved.

New accounts must change the initial password before business HTTP/HTMX or browser WebSocket access. Password changes use CSRF, stored hash comparison and transactional revocation of other sessions. Initial and new plaintext passwords are not echoed or stored in audit records.

## Verification and recovery

Migrations 16–17 add operational state and the first-login password flag. The isolated v15-to-v17 rehearsal preserved all original columns in 33 business tables, retained existing users with the flag unset, and passed integrity/foreign-key checks. Backup: `admin/data/backups/pre-operations-accounts-1788944373055.sqlite`. Restore the complete backup to a clean path with the prior build after stopping writers; reconcile writes after the backup separately.

Automated tests cover strict MQTT components, readiness, interruption/recovery, flapping, alert deduplication, durable retry, ticket lifecycle, historical scope, private attachment limits and HTTP CSRF, direct account creation and first-login password change. Actual modal keyboard/visual browser acceptance, physical component telemetry and external notification configuration remain separate gates; simulated evidence is explicitly labeled.

Historical Node/EJS checkpoint (superseded): 135 tests, strict typecheck and
build pass. Independent account and operations reviews found no remaining
blockers after fixes. That rehearsal used schema v17; current schema and
preferred-stack evidence are recorded in the migration validation report above.

Implementation review: [draft PR #54](https://github.com/qigao/photo-booth-admin/pull/54), based on PR #53. Issues #38, #39 and #43 retain their outstanding acceptance gates.
