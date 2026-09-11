# Dealer memberships and access (#39)

Implementation branch: `feat/dealer-permissions`, based on design PR #50. This increment implements the permission foundation of #38; it does not deliver settlement, repair workflows, cross-dealer transfers, or the remaining roadmap items.

## Accounts, roles and scope

An account can belong to multiple workspaces (dealers). Each active membership has one or more grants pairing a fixed role with either the whole workspace or selected locations. A permission must match within one grant: operations access at A cannot expand finance access at B. A full-workspace grant includes future locations; a selected-location grant does not.

The complete action catalog and fixed templates are versioned in `src/permissions.ts`, with a handwritten role/action matrix regression test. This first version uses code-defined templates and persisted assignments instead of editable database role templates. Custom role editing remains outside v1.

| Role | Intended default |
|---|---|
| owner | All dealer business actions, full dealer scope; cannot edit own membership |
| manager | Scoped operation, orders, analytics, configuration and refund requests; no member administration, photo deletion or settlement review |
| operations | Scoped device/maintenance/configuration access; no photos or finance |
| finance | Scoped orders, analytics, reconciliation and settlement; no photos or device control |
| clerk | Scoped order lookup, photo assistance and refund requests |
| viewer | Device/location reads only |
| refund_approver | Separately assigned refund approval capability; refund workflow itself follows in #41 |
| legacy_viewer | Migration-only preservation of prior order/photo/analytics/export/MQTT reads; cannot be assigned in member forms |

Legacy CLI `create-user --role admin|viewer` retains its compatibility provisioning contract. Use the direct-create member modal to create independent dealer staff accounts with the new fixed roles and explicit scopes. New accounts must change their initial password before business access. Legacy `users.role` is no longer a source of business authorization; sessions derive the compatibility display role from current grants. Store writes re-query membership permissions under their write transaction.

## Administration flows

- **Members** lists members and paired grants. Manage opens a native dialog to replace access, add another grant, reactivate with replacement grants, or deactivate. Adding a grant cannot reactivate a disabled member and restore old privileges. Self-modification and removal of the last owner are prevented.
- **Create user** opens a dialog for a new independent email/password identity and paired role/scope grants. Password confirmation is required, and the new user changes their initial password before business access. No invitation link or account-linking workflow is available.
- The sidebar workspace button opens a switcher. Only active memberships are selectable. New login selects an active membership if the original home membership was disabled.
- **Platform** is a separate role, never granted by migration or dealer-owner assignment. Platform administrators create dealers with new independent owner accounts and manage platform roles in dialogs. This role grants no implicit access to dealer photos, revenue, or member administration. A platform-only account may authenticate to its platform context with no business grants.

Initial platform bootstrap is an explicit local server-administrator operation:

```powershell
npx tsx src/manage.ts platform-role --email operator@example.com --role platform_admin
```

Use `--role none` to revoke; the last platform administrator is protected. The account must already exist. This command does not create or reveal a password.

## Enforcement and historical ownership

HTTP/HTMX actions, device and location queries, order counts/pagination, analytics aggregation, CSV export, photos, MQTT controls and live subscriptions use the same role/scope policy. Unsupported operations deny access rather than trusting hidden buttons. Audit is currently a workspace-wide permission because legacy audit records lack location attribution.

Photo preview, thumbnail and download routes recheck current grants after asynchronous storage work. Collection deletion checks permission under each database transaction; revocation leaves an unfinished tombstone for another authorized operator to resume. Device simulation leases retain their initiating account and stop when authorization is revoked. MQTT command dispatch and last-moment forwarding both check current author permission. Live subscriptions close on revoked location membership; switching workspaces invalidates the previous subscription context.

Maps independently scope location records and device summaries; a location read grant does not reveal device counts. Relocating a device requires `device.transfer` at both source and destination as well as edit access. Payment, refund, order and online-span records retain their historical location. A delayed order takes its existing payment's location, and refunds inherit their original payment's location. Cross-dealer transfer remains #40.

Existing records have no historical location log to recover from. Migration 13 backfills the location available at upgrade time; this cannot reconstruct transfers that happened before the upgrade. All subsequent facts preserve their own location snapshots.

## Migration and recovery

Migrations 11–13 add memberships/grants/platform roles, invitation storage, active session workspace and historical location snapshots. Existing admins become owners of their own workspace; old viewers become migration-only legacy viewers. No platform role is automatically granted. SQLite migrations are transactional.

Before upgrading an existing installation:

1. Stop its application and background writers; retain the previous build and configuration.
2. Make a consistent database backup using SQLite backup/VACUUM INTO, or copy the database after all connections close and WAL checkpoint completes. Verify it opens and record its schema version. Protect backups with the same access controls as the database.
3. Test the new build against a separate restored copy. Verify member roles, scoped access, original orders, amounts, photo metadata and audit history.
4. Start the new build against the intended database only after the copy passes. Keep the backup until the upgrade is accepted.
5. To roll back, stop all writers, preserve the failed upgraded database for diagnosis, restore the complete pre-upgrade database into a clean path, point the previous build at it and verify. Do not overlay a main database file on stale WAL/SHM files. Post-backup writes must be reconciled; they are not automatically replayed into the old schema.

Local recovery evidence (2026-09-09): an actual v10 build created an isolated fixture with admin/viewer accounts, a device and a CNY 25.00 order. The current build upgraded it, verified owner/legacy-viewer grants, order location and absence of platform escalation. Restoring the untouched backup allowed the actual v10 build to read the same identities and order amount again. The existing running dashboard database was not used for this exercise.

## Verification and remaining gates

Automated coverage includes role/action matrix, cross-role scope isolation, migration/reopen, invitation acceptance/revocation, malformed scopes, audit rollback, last-admin safeguards, real HTTP/WS/MQTT flows, paused asynchronous photo access, simulation revocation and historical relocation/late-order behavior. See the implementation PR for the final build/test result.

No browser was connected during implementation, so actual dialog focus, keyboard navigation, responsive rendering and click flows remain unverified. Real hardware, payment integration and trial capacity/recovery targets remain the separate #49 acceptance gate. Draft implementation is not merged or production acceptance.

## Direct account creation update

The 2026-09-09 user requirement supersedes invitation onboarding. New accounts are directly provisioned by authorized administrators, with duplicate email rejected, password confirmation, hashed initial passwords and mandatory first-login password change. New dealer creation provisions its own new owner account. Migration 17 invalidates unused invitations without altering existing account grants. Public join and invitation management endpoints are removed. The legacy invitation schema is retained for historical evidence; it is not an onboarding option.
