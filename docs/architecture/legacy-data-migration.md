# Legacy data migration runbook

The retired Node application and the current Go service use separate databases.
The repository retains an offline exporter and a Go importer. Migration is an
explicit, reviewable snapshot exchange.

## Scope

The first importer moves only the core records needed to bring the admin fleet
online:

- legacy `workspaces` → Go `tenants` (visible as 运营商);
- legacy `users` → Go operator users, with a username derived from the legacy
  email local-part;
- legacy `locations` → location IDs used by Go stations;
- legacy `devices` → Go `stations`.

Bookings, orders, images, albums, sessions, audit history, payment/refund
evidence, settlements, MQTT principals, device credentials and uploaded files
are deliberately excluded. Those domains need a separately mapped, verified
import contract; copying their SQLite tables would create false ownership or
payment evidence.

## Export

Run against a stopped or read-only copy of the legacy database. The exporter
opens SQLite read-only, never exports password hashes or device credential
hashes, and creates the output file with exclusive creation:

```text
npm run migration:export -- --database data/admin.sqlite --output migration.json
```

The exporter fails instead of guessing when an account email cannot produce a
valid username or when two accounts would collide. Review the JSON and the
record counts before sending it to the Go host.

## Go dry run and apply

Run the Go service migrations on the target database first. Then validate the
snapshot without writing:

```text
go run ./cmd/migrate-legacy -snapshot migration.json -database "$DATABASE_URL"
```

The importer is idempotent by source IDs and refuses conflicts in names,
slugs, usernames, serials, ownership, or locations. To write, use the
explicit apply switch only after reviewing the dry-run report:

```text
go run ./cmd/migrate-legacy -snapshot migration.json -database "$DATABASE_URL" -apply
```

Imported users have no copied password hash and are marked
`password_change_required`. An administrator must set a new password through
the Go admin UI/API before the account can log in. No MQTT principal or device
credential is created by this import; provision and synchronize those through
the Go MQTT administration workflow after verifying the station inventory.

Back up the target database using its database-native backup procedure before
`-apply`. Keep the original Node database and snapshot unchanged for rollback.
