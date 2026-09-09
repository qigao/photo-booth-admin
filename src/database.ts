import { DatabaseSync } from 'node:sqlite';
import { mkdirSync } from 'node:fs';
import { dirname } from 'node:path';

const migrations = [
  `CREATE TABLE workspaces (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE) STRICT;
   CREATE TABLE users (
     id TEXT PRIMARY KEY, email TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL,
     workspace_id TEXT NOT NULL REFERENCES workspaces(id),
     role TEXT NOT NULL CHECK(role IN ('admin','viewer'))
   ) STRICT;
   CREATE TABLE bookings (
     workspace_id TEXT NOT NULL REFERENCES workspaces(id), id TEXT NOT NULL,
     name TEXT NOT NULL, email TEXT NOT NULL, date TEXT NOT NULL,
     booth TEXT NOT NULL CHECK(booth IN ('Classic','Mirror','360 Studio','Mini')),
     amount_cents INTEGER NOT NULL CHECK(amount_cents BETWEEN 0 AND 10000000),
     status TEXT NOT NULL CHECK(status IN ('Confirmed','Pending','Completed')),
     created_at INTEGER NOT NULL, PRIMARY KEY(workspace_id,id)
   ) STRICT;
   CREATE TABLE sessions (
     token_hash TEXT PRIMARY KEY, user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
     csrf TEXT NOT NULL, expires_at INTEGER NOT NULL
   ) STRICT;
   CREATE INDEX sessions_expiry ON sessions(expires_at);
   CREATE TABLE audit (
     id INTEGER PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspaces(id),
     actor_id TEXT NOT NULL, action TEXT NOT NULL, target TEXT NOT NULL,
     outcome TEXT NOT NULL, created_at INTEGER NOT NULL
   ) STRICT;
   CREATE INDEX audit_workspace ON audit(workspace_id,id DESC);
   CREATE TABLE imports (
     workspace_id TEXT NOT NULL REFERENCES workspaces(id), digest TEXT NOT NULL,
     imported_at INTEGER NOT NULL, PRIMARY KEY(workspace_id,digest)
   ) STRICT;
   CREATE TABLE rate_limits (key TEXT PRIMARY KEY, attempts INTEGER NOT NULL, expires_at INTEGER NOT NULL) STRICT;`,
  `CREATE TABLE locations (
     id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspaces(id),
     name TEXT NOT NULL COLLATE NOCASE, address TEXT NOT NULL,
     UNIQUE(workspace_id,name), UNIQUE(workspace_id,id)
   ) STRICT;
   CREATE TABLE devices (
     id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspaces(id),
     location_id TEXT NOT NULL, name TEXT NOT NULL, serial TEXT NOT NULL UNIQUE,
     model TEXT NOT NULL CHECK(model IN ('Classic','Mirror','360 Studio','Mini')),
     firmware_version TEXT, config_version TEXT, last_seen_at INTEGER,
     connection_state TEXT NOT NULL DEFAULT 'not-connected' CHECK(connection_state IN ('not-connected','online','offline','stale')),
     availability TEXT NOT NULL DEFAULT 'unknown' CHECK(availability IN ('unknown','available','busy','maintenance')),
     health TEXT NOT NULL DEFAULT 'unknown' CHECK(health IN ('unknown','healthy','warning','fault')),
     credential_hash TEXT, credential_status TEXT NOT NULL DEFAULT 'not-issued' CHECK(credential_status IN ('not-issued','active','revoked')),
     credential_version INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL,
     FOREIGN KEY(workspace_id,location_id) REFERENCES locations(workspace_id,id)
   ) STRICT;
   CREATE INDEX devices_workspace ON devices(workspace_id,location_id);`,
  `CREATE TABLE device_events (
     device_id TEXT NOT NULL REFERENCES devices(id), event_id TEXT NOT NULL,
     received_at INTEGER NOT NULL, PRIMARY KEY(device_id,event_id)
   ) STRICT;
   CREATE TABLE device_commands (
     id TEXT PRIMARY KEY, device_id TEXT NOT NULL REFERENCES devices(id),
     workspace_id TEXT NOT NULL REFERENCES workspaces(id), actor_id TEXT NOT NULL,
     request_key TEXT NOT NULL, created_at INTEGER NOT NULL, expires_at INTEGER NOT NULL,
     status TEXT NOT NULL CHECK(status IN ('pending','acknowledged','succeeded','failed','timed-out')),
     acknowledged_at INTEGER, completed_at INTEGER, message TEXT,
     UNIQUE(workspace_id,device_id,request_key)
   ) STRICT;
   CREATE INDEX commands_device ON device_commands(workspace_id,device_id,created_at DESC);
   CREATE INDEX commands_expiry ON device_commands(status,expires_at);`,
  `ALTER TABLE locations ADD COLUMN latitude REAL CHECK(latitude BETWEEN -90 AND 90);
   ALTER TABLE locations ADD COLUMN longitude REAL CHECK(longitude BETWEEN -180 AND 180 AND ((latitude IS NULL AND longitude IS NULL) OR (latitude IS NOT NULL AND longitude IS NOT NULL)));
   ALTER TABLE locations ADD COLUMN operating_status TEXT NOT NULL DEFAULT 'active' CHECK(operating_status IN ('active','maintenance','inactive'));`,
  `ALTER TABLE locations ADD COLUMN deleted_at INTEGER;
   ALTER TABLE devices ADD COLUMN deleted_at INTEGER;`,
  `CREATE TABLE IF NOT EXISTS analytics_demo_devices (device_id TEXT PRIMARY KEY REFERENCES devices(id)) STRICT;
   CREATE TABLE IF NOT EXISTS reported_payments (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id), transaction_id TEXT NOT NULL,
    device_id TEXT NOT NULL REFERENCES devices(id), amount_minor INTEGER NOT NULL CHECK(amount_minor>0),
    currency TEXT NOT NULL, occurred_at INTEGER NOT NULL, received_at INTEGER NOT NULL,
    source TEXT NOT NULL CHECK(source IN ('device','simulation')), PRIMARY KEY(workspace_id,transaction_id)
   ) STRICT;
   CREATE INDEX IF NOT EXISTS payments_period ON reported_payments(workspace_id,source,currency,occurred_at);
   CREATE TABLE IF NOT EXISTS device_online_spans (
    id INTEGER PRIMARY KEY, workspace_id TEXT NOT NULL, device_id TEXT NOT NULL REFERENCES devices(id),
    start_at INTEGER NOT NULL, end_at INTEGER NOT NULL, health TEXT NOT NULL,
    source TEXT NOT NULL CHECK(source IN ('device','simulation'))
   ) STRICT;
   CREATE INDEX IF NOT EXISTS online_device ON device_online_spans(workspace_id,device_id,source,start_at);
   CREATE TABLE IF NOT EXISTS analytics_coverage (
    id INTEGER PRIMARY KEY, start_at INTEGER NOT NULL, end_at INTEGER NOT NULL, workspace_id TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL CHECK(source IN ('runtime','simulation'))
   ) STRICT;`,
  `CREATE TABLE IF NOT EXISTS reported_refunds (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id), transaction_id TEXT NOT NULL,
    payment_transaction_id TEXT NOT NULL, device_id TEXT NOT NULL REFERENCES devices(id),
    amount_minor INTEGER NOT NULL CHECK(amount_minor>0), currency TEXT NOT NULL,
    occurred_at INTEGER NOT NULL, received_at INTEGER NOT NULL,
    source TEXT NOT NULL CHECK(source IN ('device','simulation')),
    PRIMARY KEY(workspace_id,transaction_id),
    FOREIGN KEY(workspace_id,payment_transaction_id) REFERENCES reported_payments(workspace_id,transaction_id)
   ) STRICT;
   CREATE INDEX IF NOT EXISTS refunds_period ON reported_refunds(workspace_id,source,currency,occurred_at);
   CREATE INDEX IF NOT EXISTS refunds_payment ON reported_refunds(workspace_id,payment_transaction_id);`,
  `CREATE TABLE IF NOT EXISTS device_orders (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id), order_id TEXT NOT NULL,
    device_id TEXT NOT NULL REFERENCES devices(id), transaction_id TEXT NOT NULL,
    photo_count INTEGER NOT NULL CHECK(photo_count BETWEEN 0 AND 20), photos_json TEXT NOT NULL,
    received_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
    PRIMARY KEY(workspace_id,order_id), UNIQUE(workspace_id,transaction_id),
    FOREIGN KEY(workspace_id,transaction_id) REFERENCES reported_payments(workspace_id,transaction_id)
   ) STRICT;
   CREATE INDEX IF NOT EXISTS orders_device ON device_orders(workspace_id,device_id,received_at);`,
  `CREATE TABLE IF NOT EXISTS order_photo_deletions (
    workspace_id TEXT NOT NULL, order_id TEXT NOT NULL, photo_index INTEGER NOT NULL,
    status TEXT NOT NULL CHECK(status IN ('pending','deleted')), actor_id TEXT NOT NULL,
    requested_at INTEGER NOT NULL, deleted_at INTEGER,
    PRIMARY KEY(workspace_id,order_id,photo_index),
    FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)
   ) STRICT;`,
  `CREATE TABLE IF NOT EXISTS order_collection_deletions (
    workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,status TEXT NOT NULL CHECK(status IN ('pending','deleted')),
    actor_id TEXT NOT NULL,requested_at INTEGER NOT NULL,deleted_at INTEGER,
    PRIMARY KEY(workspace_id,order_id),FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)
   ) STRICT;`,
];

export function openDatabase(file: string): DatabaseSync {
  if (file !== ':memory:') mkdirSync(dirname(file), { recursive: true });
  const db = new DatabaseSync(file);
  try {
    db.exec('PRAGMA foreign_keys=ON; PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;');
    db.exec('BEGIN IMMEDIATE');
    try {
      db.exec('CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY) STRICT;');
      const row = db.prepare('SELECT COALESCE(MAX(version),0) AS version FROM schema_migrations').get();
      const version = Number(row?.version);
      if (version > migrations.length) throw new Error('Database schema is newer than this application');
      for (let i = version; i < migrations.length; i++) {
        db.exec(migrations[i]);
        db.prepare('INSERT INTO schema_migrations(version) VALUES (?)').run(i + 1);
      }
      db.exec('COMMIT');
    } catch (error) { db.exec('ROLLBACK'); throw error; }
    return db;
  } catch (error) { db.close(); throw error; }
}
