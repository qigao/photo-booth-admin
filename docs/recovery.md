# Database recovery operator guide

The recovery CLI preserves historical Node-era SQLite databases and verifies consistent snapshots, including committed WAL transactions. For the current Go deployment, use the backup procedure for its configured database. The legacy utility does not switch a running server, replace an existing database, copy deployment secrets or restore S3 objects.

```powershell
npm run db:recovery -- backup C:/secure/admin.sqlite C:/secure/backups/new-bundle
npm run db:recovery -- restore C:/secure/backups/new-bundle C:/secure/rehearsal.sqlite
npm run db:recovery -- inspect C:/secure/rehearsal.sqlite
```

The bundle parent must exist; the bundle itself and the restore destination must not. A restore refuses an existing target or its SQLite WAL/SHM sidecars. Failed bundles or restored targets must remain offline for investigation; the tool does not delete or overwrite them automatically.

The bundle contains `database.sqlite` and `manifest.json`. The manifest includes the schema version, byte length, file SHA256 and per-table row counts/content hashes. Verification runs SQLite integrity and foreign-key checks. The file checksum covers the whole database, including SQLite internal metadata; logical hashes cover all application tables. A matching manifest establishes consistency, not authenticity against an attacker able to replace both files. Store bundles in a protected backup location with independent retention and access controls. Unix directory permissions are restricted on creation; Windows operators must use an appropriately restricted directory ACL.

## Rehearsal

1. Generate a new bundle while the local application is running. No application schema migration is performed by the backup command.
2. Restore into a separate new file. Verify the CLI succeeds and inspect the schema/table manifest.
3. Open the restored file using the matching application build in isolation. Prevent connections to payment providers, devices and external notifications. Check account grants, orders, settlement bills and deletion tombstones together. Do not run two device brokers against the same database.
4. Preserve the rehearsal evidence and record elapsed backup/restore time, snapshot timing and data size. Compare against confirmed RPO/RTO only once those targets are supplied. A successful rehearsal alone does not establish the production recovery objective.

## Before a real cutover

Stop the application and preserve the failed/current database and its sidecars together for investigation. Select a verified recovery point and the matching application version. Restore into a new file, validate it, then change the application database path deliberately. Do not copy an old main SQLite file over an active database or leave unrelated WAL/SHM files at the target path.

A database snapshot does not include photo bytes, object versions, S3 lifecycle configuration, environment secrets, TLS certificates or configuration files outside the database. Those need independent backup and recovery procedures. Application pricing/configuration versions inside SQLite are covered by the database snapshot.

Deletion markers and photo claims are consistent **at the selected snapshot time**. Deletes, grants and revocations occurring later are not present in an older backup. Before restoring public photo access, reconcile later deletion/revocation evidence with storage and invalidate prior public claims and sessions. Keep photo delivery unavailable until that reconciliation is complete; restoring objects or old authorization state can otherwise revive previously revoked access. Application S3 credentials cannot read bucket versioning/lifecycle settings (403). A later [operator inspection and demonstration restore](storage-acceptance.md) returned no versioning status and no lifecycle configuration, then verified a manual cross-host backup/restore of three demo photos. Production coverage, retention and historical-copy erasure remain unverified. Application collection deletion does not remove the retained operator backup.

Payment-provider receipts/refunds after the recovery point require independent reconciliation before processing more refunds or settlement payments. Device credentials and outstanding commands also need deliberate cutover handling; copied database state is not proof that an external operation did or did not occur. Never silently replay an external payment operation from a database snapshot.

## Evidence and open work

The automated recovery tests use real application orders, settlement bills, memberships and photo deletion markers, verify a live WAL snapshot and post-backup mutation boundary, and reject an altered backup or existing target. A concurrent WAL-write regression verifies that inspection reads all tables from one transaction snapshot. All 232 tests and the full build passed. An actual local schema-23 copy/restore verified all 66 application tables on 2026-09-09; six authenticated pages worked on the isolated restored copy. No live database was replaced during that rehearsal.

Recovery tooling is accompanied by [component health/history](health.md), [isolated load rehearsals](pilot-load.md) and [integrated role/finance pilot tests](pilot-acceptance.md). Actual application-key rotation and manual demonstration photo restore are recorded in [storage acceptance](storage-acceptance.md). Production deployment/backup coverage, external monitoring and notification delivery, confirmed load/RPO/RTO and real browser/hardware/payment acceptance remain unfinished gates. The sibling health-history file is outside the SQLite bundle and requires separate retention if needed.
