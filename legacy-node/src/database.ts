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
  `CREATE TABLE memberships (
     user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
     workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
     status TEXT NOT NULL CHECK(status IN ('active','disabled')),
     created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
     PRIMARY KEY(user_id,workspace_id)
   ) STRICT;
   CREATE INDEX memberships_workspace ON memberships(workspace_id,status,user_id);
   CREATE TABLE member_grants (
     id TEXT PRIMARY KEY, user_id TEXT NOT NULL, workspace_id TEXT NOT NULL,
     role TEXT NOT NULL CHECK(role IN ('owner','manager','operations','finance','clerk','viewer','legacy_viewer','refund_approver')),
     scope_kind TEXT NOT NULL CHECK(scope_kind IN ('workspace','locations')),
     created_at INTEGER NOT NULL,
     UNIQUE(workspace_id,id),
     FOREIGN KEY(user_id,workspace_id) REFERENCES memberships(user_id,workspace_id) ON DELETE CASCADE
   ) STRICT;
   CREATE INDEX member_grants_member ON member_grants(user_id,workspace_id,id);
   CREATE TABLE grant_locations (
     grant_id TEXT NOT NULL, workspace_id TEXT NOT NULL, location_id TEXT NOT NULL,
     PRIMARY KEY(grant_id,location_id),
     FOREIGN KEY(workspace_id,grant_id) REFERENCES member_grants(workspace_id,id) ON DELETE CASCADE,
     FOREIGN KEY(workspace_id,location_id) REFERENCES locations(workspace_id,id)
   ) STRICT;
   CREATE TABLE platform_roles (
     user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
     role TEXT NOT NULL CHECK(role='platform_admin'),
     PRIMARY KEY(user_id,role)
   ) STRICT;
   ALTER TABLE sessions ADD COLUMN active_workspace_id TEXT REFERENCES workspaces(id);
   INSERT INTO memberships(user_id,workspace_id,status,created_at,updated_at)
     SELECT id,workspace_id,'active',CAST(unixepoch('subsec') * 1000 AS INTEGER),CAST(unixepoch('subsec') * 1000 AS INTEGER) FROM users;
   INSERT INTO member_grants(id,user_id,workspace_id,role,scope_kind,created_at)
     SELECT 'legacy:' || id,id,workspace_id,CASE role WHEN 'admin' THEN 'owner' ELSE 'legacy_viewer' END,'workspace',CAST(unixepoch('subsec') * 1000 AS INTEGER) FROM users;
   UPDATE sessions SET active_workspace_id=(SELECT workspace_id FROM users WHERE users.id=sessions.user_id) WHERE user_id IS NOT NULL;`,
  `CREATE TABLE invitations (
     id TEXT PRIMARY KEY,
     workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
     issuer_id TEXT NOT NULL REFERENCES users(id),
     email TEXT NOT NULL,
     role TEXT NOT NULL CHECK(role IN ('owner','manager','operations','finance','clerk','viewer','refund_approver')),
     scope_kind TEXT NOT NULL CHECK(scope_kind IN ('workspace','locations')),
     token_hash TEXT NOT NULL UNIQUE,
     created_at INTEGER NOT NULL,
     expires_at INTEGER NOT NULL,
     revoked_at INTEGER,
     consumed_at INTEGER,
     accepted_user_id TEXT REFERENCES users(id),
     CHECK(expires_at > created_at)
   ) STRICT;
   CREATE INDEX invitations_workspace ON invitations(workspace_id,created_at DESC);
   CREATE INDEX invitations_expiry ON invitations(token_hash,expires_at);
   CREATE TABLE invitation_locations (
     invitation_id TEXT NOT NULL REFERENCES invitations(id) ON DELETE CASCADE,
     workspace_id TEXT NOT NULL,
     location_id TEXT NOT NULL,
     PRIMARY KEY(invitation_id,location_id),
   FOREIGN KEY(workspace_id,location_id) REFERENCES locations(workspace_id,id)
   ) STRICT;`,
  `ALTER TABLE reported_payments ADD COLUMN location_id TEXT;
   ALTER TABLE reported_refunds ADD COLUMN location_id TEXT;
   ALTER TABLE device_online_spans ADD COLUMN location_id TEXT;
   ALTER TABLE device_orders ADD COLUMN location_id TEXT;
   UPDATE reported_payments SET location_id=(SELECT location_id FROM devices WHERE devices.id=reported_payments.device_id);
   UPDATE reported_refunds SET location_id=(SELECT location_id FROM reported_payments WHERE reported_payments.workspace_id=reported_refunds.workspace_id AND reported_payments.transaction_id=reported_refunds.payment_transaction_id);
   UPDATE device_online_spans SET location_id=(SELECT location_id FROM devices WHERE devices.id=device_online_spans.device_id);
   UPDATE device_orders SET location_id=(SELECT location_id FROM reported_payments WHERE reported_payments.workspace_id=device_orders.workspace_id AND reported_payments.transaction_id=device_orders.transaction_id);
   CREATE INDEX payments_location_period ON reported_payments(workspace_id,location_id,source,currency,occurred_at);
   CREATE INDEX refunds_location_period ON reported_refunds(workspace_id,location_id,source,currency,occurred_at);
   CREATE INDEX online_location_period ON device_online_spans(workspace_id,location_id,source,start_at);
   CREATE INDEX orders_location ON device_orders(workspace_id,location_id,received_at);`,
  `ALTER TABLE devices ADD COLUMN capabilities_json TEXT NOT NULL DEFAULT '[]';
   ALTER TABLE device_commands ADD COLUMN type TEXT NOT NULL DEFAULT 'diagnostic';
   ALTER TABLE device_commands ADD COLUMN order_id TEXT;
   ALTER TABLE device_commands ADD COLUMN reason TEXT;
   CREATE TABLE payment_attempts (
     id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspaces(id),
     order_id TEXT NOT NULL, request_key TEXT NOT NULL, amount_minor INTEGER NOT NULL CHECK(amount_minor>0),
     currency TEXT NOT NULL, actor_id TEXT, source TEXT NOT NULL CHECK(source IN ('simulation','channel','device_report')),
     status TEXT NOT NULL CHECK(status IN ('pending','confirmed','failed')),
     created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
     UNIQUE(workspace_id,order_id,request_key),
     FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)
   ) STRICT;
   CREATE TABLE channel_payments (
     id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL REFERENCES workspaces(id),
     order_id TEXT NOT NULL, request_key TEXT NOT NULL, amount_minor INTEGER NOT NULL CHECK(amount_minor>0),
     currency TEXT NOT NULL, actor_id TEXT, source TEXT NOT NULL CHECK(source IN ('simulation','channel','device_report')),
     status TEXT NOT NULL CHECK(status IN ('pending','confirmed','failed')),
     created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
     UNIQUE(workspace_id,order_id,request_key),
     FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)
   ) STRICT;
   CREATE INDEX channel_payments_order ON channel_payments(workspace_id,order_id,created_at);
   CREATE TABLE order_fulfillment_events (
     id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, order_id TEXT NOT NULL,
     device_id TEXT NOT NULL REFERENCES devices(id), operation_id TEXT NOT NULL,
     stage TEXT NOT NULL CHECK(stage IN ('capture','upload','print')),
     status TEXT NOT NULL CHECK(status IN ('queued','running','succeeded','failed')),
     sequence INTEGER NOT NULL CHECK(sequence>=0), occurred_at INTEGER NOT NULL,
     received_at INTEGER NOT NULL, message TEXT NOT NULL, accepted INTEGER NOT NULL DEFAULT 1 CHECK(accepted IN (0,1)),
     UNIQUE(workspace_id,order_id,operation_id,sequence),
     FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)
   ) STRICT;
   CREATE INDEX fulfillment_order ON order_fulfillment_events(workspace_id,order_id,operation_id,sequence DESC);
   CREATE TABLE refund_requests (
     id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, order_id TEXT NOT NULL,
     request_key TEXT NOT NULL, requester_id TEXT NOT NULL, amount_minor INTEGER NOT NULL CHECK(amount_minor>0),
     currency TEXT NOT NULL, reason TEXT NOT NULL,
     status TEXT NOT NULL CHECK(status IN ('requested','approved','rejected','processing','succeeded','failed')),
     approver_id TEXT, approval_reason TEXT, processor_source TEXT,
     attempt_count INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
     UNIQUE(workspace_id,order_id,request_key),
     FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)
   ) STRICT;
   CREATE INDEX refunds_order ON refund_requests(workspace_id,order_id,created_at);
   CREATE TABLE refund_events (
     id INTEGER PRIMARY KEY, refund_id TEXT NOT NULL REFERENCES refund_requests(id),
     status TEXT NOT NULL CHECK(status IN ('requested','approved','rejected','processing','succeeded','failed')),
     actor_id TEXT NOT NULL, reason TEXT NOT NULL, created_at INTEGER NOT NULL
   ) STRICT;
   CREATE INDEX refund_events_refund ON refund_events(refund_id,id);`,
  `CREATE TABLE settlement_rules (
    id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, location_id TEXT NOT NULL, currency TEXT NOT NULL,
    effective_at INTEGER NOT NULL, payload TEXT NOT NULL, UNIQUE(workspace_id,location_id,currency,effective_at),
    FOREIGN KEY(workspace_id,location_id) REFERENCES locations(workspace_id,id)
  ) STRICT;
  CREATE TABLE settlement_ledger (
    id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, location_id TEXT NOT NULL, order_id TEXT NOT NULL,
    source TEXT NOT NULL CHECK(source IN ('channel','simulation')), evidence_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK(kind IN ('payment','refund','adjustment')), amount_minor INTEGER NOT NULL,
    currency TEXT NOT NULL, occurred_at INTEGER NOT NULL, rule_at INTEGER NOT NULL, payload TEXT NOT NULL,
    UNIQUE(workspace_id,source,evidence_id,kind),
    FOREIGN KEY(workspace_id,location_id) REFERENCES locations(workspace_id,id)
  ) STRICT;
  CREATE INDEX settlement_ledger_period ON settlement_ledger(workspace_id,location_id,currency,source,occurred_at);
  CREATE TABLE settlement_bills (
    id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,currency TEXT NOT NULL,source TEXT NOT NULL CHECK(source IN ('channel','simulation')),
    from_at INTEGER NOT NULL,to_at INTEGER NOT NULL,request_key TEXT NOT NULL,status TEXT NOT NULL CHECK(status IN ('draft','reviewed','payable','paid','simulated_paid','settled_zero')),
    payload TEXT NOT NULL,UNIQUE(workspace_id,request_key),
    FOREIGN KEY(workspace_id,location_id) REFERENCES locations(workspace_id,id)
  ) STRICT;
  CREATE TABLE settlement_bill_entries (
    ledger_id TEXT PRIMARY KEY REFERENCES settlement_ledger(id),bill_id TEXT NOT NULL REFERENCES settlement_bills(id)
  ) STRICT;
  CREATE TRIGGER settlement_bill_transition BEFORE UPDATE ON settlement_bills WHEN NOT (
    NEW.status=OLD.status OR (OLD.status='draft' AND NEW.status='reviewed') OR (OLD.status='reviewed' AND NEW.status='payable') OR
    (OLD.status='payable' AND ((NEW.status='paid' AND OLD.source='channel') OR (NEW.status='simulated_paid' AND OLD.source='simulation') OR NEW.status='settled_zero'))
  ) BEGIN SELECT RAISE(ABORT,'Invalid settlement status transition or source'); END;
  CREATE TRIGGER settlement_final_receipt BEFORE UPDATE ON settlement_bills WHEN OLD.status IN ('paid','simulated_paid','settled_zero') AND NEW.payload<>OLD.payload BEGIN SELECT RAISE(ABORT,'Final settlement receipt is immutable'); END;
  CREATE TRIGGER settlement_frozen_bill_delete BEFORE DELETE ON settlement_bills WHEN OLD.status<>'draft' BEGIN SELECT RAISE(ABORT,'Reviewed settlement snapshot is immutable'); END;
  CREATE TRIGGER settlement_bill_insert_consistent BEFORE INSERT ON settlement_bills WHEN NEW.status<>'draft' OR
    json_extract(NEW.payload,'$.id') IS NOT NEW.id OR json_extract(NEW.payload,'$.workspaceId') IS NOT NEW.workspace_id OR
    json_extract(NEW.payload,'$.locationId') IS NOT NEW.location_id OR json_extract(NEW.payload,'$.currency') IS NOT NEW.currency OR
    json_extract(NEW.payload,'$.source') IS NOT NEW.source OR json_extract(NEW.payload,'$.from') IS NOT NEW.from_at OR
    json_extract(NEW.payload,'$.to') IS NOT NEW.to_at OR json_extract(NEW.payload,'$.requestKey') IS NOT NEW.request_key OR json_extract(NEW.payload,'$.status') IS NOT NEW.status
    BEGIN SELECT RAISE(ABORT,'Settlement payload must be consistent with columns and initial draft status'); END;
  CREATE TRIGGER settlement_bill_update_consistent BEFORE UPDATE ON settlement_bills WHEN
    json_extract(NEW.payload,'$.id') IS NOT NEW.id OR json_extract(NEW.payload,'$.workspaceId') IS NOT NEW.workspace_id OR
    json_extract(NEW.payload,'$.locationId') IS NOT NEW.location_id OR json_extract(NEW.payload,'$.currency') IS NOT NEW.currency OR
    json_extract(NEW.payload,'$.source') IS NOT NEW.source OR json_extract(NEW.payload,'$.from') IS NOT NEW.from_at OR
    json_extract(NEW.payload,'$.to') IS NOT NEW.to_at OR json_extract(NEW.payload,'$.requestKey') IS NOT NEW.request_key OR json_extract(NEW.payload,'$.status') IS NOT NEW.status OR
    (NEW.status='settled_zero' AND json_extract(NEW.payload,'$.totals.dueMinor') IS NOT 0)
    BEGIN SELECT RAISE(ABORT,'Settlement payload must be consistent with columns and balance'); END;
  CREATE TRIGGER settlement_frozen_bill BEFORE UPDATE ON settlement_bills WHEN OLD.status<>'draft' AND (
    NEW.workspace_id<>OLD.workspace_id OR NEW.location_id<>OLD.location_id OR NEW.currency<>OLD.currency OR NEW.source<>OLD.source OR NEW.from_at<>OLD.from_at OR NEW.to_at<>OLD.to_at OR NEW.request_key<>OLD.request_key OR
    json_remove(NEW.payload,'$.status','$.payment','$.totals.pendingMinor','$.totals.paidMinor','$.totals.simulatedPaidMinor')<>json_remove(OLD.payload,'$.status','$.payment','$.totals.pendingMinor','$.totals.paidMinor','$.totals.simulatedPaidMinor')
  ) BEGIN SELECT RAISE(ABORT,'Reviewed settlement snapshot is immutable'); END;
  CREATE TRIGGER settlement_frozen_entries_delete BEFORE DELETE ON settlement_bill_entries WHEN (SELECT status FROM settlement_bills WHERE id=OLD.bill_id)<>'draft' BEGIN SELECT RAISE(ABORT,'Reviewed settlement snapshot is immutable'); END;
  CREATE TRIGGER settlement_frozen_entries_insert BEFORE INSERT ON settlement_bill_entries WHEN (SELECT status FROM settlement_bills WHERE id=NEW.bill_id)<>'draft' BEGIN SELECT RAISE(ABORT,'Reviewed settlement snapshot is immutable'); END;
  CREATE TRIGGER settlement_entries_no_update BEFORE UPDATE ON settlement_bill_entries BEGIN SELECT RAISE(ABORT,'Settlement assignment is immutable'); END;
  CREATE TRIGGER settlement_ledger_no_update BEFORE UPDATE ON settlement_ledger BEGIN SELECT RAISE(ABORT,'Settlement ledger is immutable'); END;
  CREATE TRIGGER settlement_ledger_no_delete BEFORE DELETE ON settlement_ledger BEGIN SELECT RAISE(ABORT,'Settlement ledger is immutable'); END;
  CREATE TRIGGER settlement_rules_no_update BEFORE UPDATE ON settlement_rules BEGIN SELECT RAISE(ABORT,'Settlement rules are immutable'); END;
  CREATE TRIGGER settlement_rules_no_delete BEFORE DELETE ON settlement_rules BEGIN SELECT RAISE(ABORT,'Settlement rules are immutable'); END;`,
  `ALTER TABLE devices ADD COLUMN components_json TEXT NOT NULL DEFAULT '{}';
   ALTER TABLE devices ADD COLUMN components_seen_at INTEGER;
   ALTER TABLE devices ADD COLUMN observation_source TEXT NOT NULL DEFAULT 'device';
   CREATE TABLE operations_runtime (id INTEGER PRIMARY KEY CHECK(id=1),healthy INTEGER NOT NULL,seen_at INTEGER NOT NULL,since_at INTEGER NOT NULL) STRICT;
   CREATE TABLE operations_settings (workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,payload TEXT NOT NULL,PRIMARY KEY(workspace_id,location_id),FOREIGN KEY(workspace_id,location_id) REFERENCES locations(workspace_id,id)) STRICT;
   CREATE TABLE operations_conditions (identity TEXT PRIMARY KEY,payload TEXT NOT NULL) STRICT;
   CREATE TABLE operations_alerts (id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,identity TEXT NOT NULL,status TEXT NOT NULL CHECK(status IN ('open','acknowledged','resolved')),payload TEXT NOT NULL) STRICT;
   CREATE UNIQUE INDEX operations_active_alert ON operations_alerts(identity) WHERE status<>'resolved';
   CREATE INDEX operations_alert_scope ON operations_alerts(workspace_id,location_id);
   CREATE TABLE operations_tickets (id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,payload TEXT NOT NULL) STRICT;
   CREATE INDEX operations_ticket_scope ON operations_tickets(workspace_id,location_id);
   CREATE TABLE operations_attachments (id TEXT PRIMARY KEY,ticket_id TEXT NOT NULL REFERENCES operations_tickets(id),name TEXT NOT NULL,mime TEXT NOT NULL,digest TEXT NOT NULL,body BLOB NOT NULL CHECK(length(body)<=2097152),created_at INTEGER NOT NULL,UNIQUE(ticket_id,digest)) STRICT;
   CREATE TABLE operations_notifications (id TEXT PRIMARY KEY,alert_id TEXT NOT NULL REFERENCES operations_alerts(id),workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,dedupe_key TEXT NOT NULL UNIQUE,payload TEXT NOT NULL) STRICT;
   CREATE TABLE operations_notification_reads (notification_id TEXT NOT NULL REFERENCES operations_notifications(id),user_id TEXT NOT NULL,read_at INTEGER NOT NULL,PRIMARY KEY(notification_id,user_id)) STRICT;`,
  `ALTER TABLE users ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0 CHECK(must_change_password IN (0,1));
   UPDATE invitations SET revoked_at=CAST(strftime('%s','now') AS INTEGER)*1000 WHERE revoked_at IS NULL AND consumed_at IS NULL;`,

  `ALTER TABLE devices ADD COLUMN lifecycle_state TEXT NOT NULL DEFAULT 'legacy' CHECK(lifecycle_state IN ('legacy','delivered','active','disabled'));
   ALTER TABLE devices ADD COLUMN ownership_started_at INTEGER NOT NULL DEFAULT 0;
   CREATE TABLE device_ownership_history(id INTEGER PRIMARY KEY,device_id TEXT NOT NULL REFERENCES devices(id),workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,device_name TEXT NOT NULL,device_serial TEXT NOT NULL,start_at INTEGER NOT NULL,end_at INTEGER) STRICT;
   CREATE UNIQUE INDEX device_ownership_open ON device_ownership_history(device_id) WHERE end_at IS NULL;
   INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) SELECT id,workspace_id,location_id,name,serial,created_at FROM devices;
   CREATE TABLE device_lifecycle_events(id INTEGER PRIMARY KEY,device_id TEXT NOT NULL REFERENCES devices(id),workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,action TEXT NOT NULL,actor_id TEXT NOT NULL,reason TEXT NOT NULL,created_at INTEGER NOT NULL) STRICT;
   CREATE TABLE device_transfers(id TEXT PRIMARY KEY,device_id TEXT NOT NULL REFERENCES devices(id),device_name TEXT NOT NULL,device_serial TEXT NOT NULL,source_workspace_id TEXT NOT NULL,source_location_id TEXT NOT NULL,target_workspace_id TEXT NOT NULL,target_location_id TEXT NOT NULL,requester_id TEXT NOT NULL,acceptor_id TEXT,status TEXT NOT NULL CHECK(status IN ('requested','accepted','completed','cancelled')),reason TEXT NOT NULL,created_at INTEGER NOT NULL,accepted_at INTEGER,completed_at INTEGER,cancelled_at INTEGER,completion_reason TEXT,platform_override INTEGER NOT NULL DEFAULT 0 CHECK(platform_override IN (0,1)),FOREIGN KEY(target_workspace_id,target_location_id) REFERENCES locations(workspace_id,id)) STRICT;
   CREATE UNIQUE INDEX device_transfer_pending ON device_transfers(device_id) WHERE status IN ('requested','accepted');
   CREATE TRIGGER device_ownership_snapshot_immutable BEFORE UPDATE ON device_ownership_history WHEN NEW.device_id<>OLD.device_id OR NEW.workspace_id<>OLD.workspace_id OR NEW.location_id<>OLD.location_id OR NEW.device_name<>OLD.device_name OR NEW.device_serial<>OLD.device_serial OR NEW.start_at<>OLD.start_at OR OLD.end_at IS NOT NULL OR NEW.end_at IS NULL BEGIN SELECT RAISE(ABORT,'Ownership snapshot is immutable'); END;
   CREATE TRIGGER device_ownership_no_delete BEFORE DELETE ON device_ownership_history BEGIN SELECT RAISE(ABORT,'Ownership snapshot is immutable'); END;
   CREATE TRIGGER device_lifecycle_no_update BEFORE UPDATE ON device_lifecycle_events BEGIN SELECT RAISE(ABORT,'Lifecycle evidence is immutable'); END;
   CREATE TRIGGER device_lifecycle_no_delete BEFORE DELETE ON device_lifecycle_events BEGIN SELECT RAISE(ABORT,'Lifecycle evidence is immutable'); END;
   CREATE TABLE device_event_quarantine(id INTEGER PRIMARY KEY,device_id TEXT NOT NULL REFERENCES devices(id),workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,event_id TEXT NOT NULL,received_at INTEGER NOT NULL,source TEXT NOT NULL,reason TEXT NOT NULL,payload TEXT NOT NULL CHECK(length(CAST(payload AS BLOB))<=8192),UNIQUE(device_id,event_id)) STRICT;
   ALTER TABLE device_orders ADD COLUMN device_name TEXT NOT NULL DEFAULT '';
   ALTER TABLE device_orders ADD COLUMN device_serial TEXT NOT NULL DEFAULT '';
   UPDATE device_orders SET device_name=COALESCE((SELECT name FROM devices WHERE id=device_orders.device_id),''),device_serial=COALESCE((SELECT serial FROM devices WHERE id=device_orders.device_id),'');`,
  `CREATE TABLE supplies_profiles(workspace_id TEXT NOT NULL,model TEXT NOT NULL,source TEXT NOT NULL CHECK(source IN ('device','simulation')),payload TEXT NOT NULL,PRIMARY KEY(workspace_id,model,source)) STRICT;
   CREATE TABLE supplies_inventory(workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,model TEXT NOT NULL,source TEXT NOT NULL CHECK(source IN ('device','simulation')),paper INTEGER NOT NULL CHECK(paper>=0),ribbon INTEGER NOT NULL CHECK(ribbon>=0),PRIMARY KEY(workspace_id,location_id,model,source),FOREIGN KEY(workspace_id,location_id) REFERENCES locations(workspace_id,id)) STRICT;
   CREATE TABLE supplies_loads(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,device_id TEXT NOT NULL REFERENCES devices(id),source TEXT NOT NULL CHECK(source IN ('device','simulation')),payload TEXT NOT NULL) STRICT;
   CREATE INDEX supplies_load_scope ON supplies_loads(workspace_id,location_id,device_id,source);
   CREATE TABLE supplies_history(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,device_id TEXT,source TEXT NOT NULL,payload TEXT NOT NULL) STRICT;
   CREATE INDEX supplies_history_scope ON supplies_history(workspace_id,location_id);
   CREATE TABLE supplies_alerts(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,load_id TEXT NOT NULL UNIQUE REFERENCES supplies_loads(id),payload TEXT NOT NULL) STRICT;
   CREATE TABLE supplies_evidence(device_id TEXT NOT NULL,source TEXT NOT NULL,event_id TEXT NOT NULL,PRIMARY KEY(device_id,source,event_id)) STRICT;
   CREATE TABLE supplies_prints(device_id TEXT NOT NULL,source TEXT NOT NULL,operation_id TEXT NOT NULL,order_id TEXT NOT NULL,load_id TEXT REFERENCES supplies_loads(id),occurred_at INTEGER NOT NULL,explicit_load INTEGER NOT NULL CHECK(explicit_load IN (0,1)),counted INTEGER NOT NULL DEFAULT 0 CHECK(counted IN (0,1)),PRIMARY KEY(device_id,source,operation_id)) STRICT;`,
  `ALTER TABLE devices ADD COLUMN config_capabilities_json TEXT NOT NULL DEFAULT '[]';
   ALTER TABLE device_orders ADD COLUMN pricing_snapshot_json TEXT NOT NULL DEFAULT 'null';
   ALTER TABLE device_orders ADD COLUMN pricing_report_json TEXT NOT NULL DEFAULT 'null';
   CREATE TABLE configuration_drafts(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,payload TEXT NOT NULL) STRICT;
   CREATE TABLE configuration_versions(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,payload TEXT NOT NULL) STRICT;
   CREATE TRIGGER configuration_versions_no_update BEFORE UPDATE ON configuration_versions BEGIN SELECT RAISE(ABORT,'Configuration version is immutable'); END;
   CREATE TRIGGER configuration_versions_no_delete BEFORE DELETE ON configuration_versions BEGIN SELECT RAISE(ABORT,'Configuration version is immutable'); END;
   CREATE TABLE configuration_bindings(workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,source TEXT NOT NULL,version_id TEXT NOT NULL REFERENCES configuration_versions(id),payload TEXT NOT NULL,PRIMARY KEY(workspace_id,location_id,source)) STRICT;
   CREATE TABLE configuration_deployments(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,device_id TEXT NOT NULL REFERENCES devices(id),source TEXT NOT NULL,payload TEXT NOT NULL) STRICT;
   CREATE INDEX configuration_deployment_scope ON configuration_deployments(workspace_id,location_id,device_id,source);`,

  `CREATE TABLE photo_delivery_policies(workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id),revision INTEGER NOT NULL CHECK(revision>=1),claim_ttl_seconds INTEGER NOT NULL CHECK(claim_ttl_seconds BETWEEN 60 AND 2592000),signed_ttl_seconds INTEGER NOT NULL CHECK(signed_ttl_seconds BETWEEN 15 AND 900),retention_days INTEGER CHECK(retention_days BETWEEN 1 AND 3650)) STRICT;
   CREATE TABLE photo_claims(id TEXT PRIMARY KEY,token_hash TEXT NOT NULL UNIQUE CHECK(length(token_hash)=64),workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,location_id TEXT NOT NULL,source TEXT NOT NULL CHECK(source IN ('device','simulation')),issuer_id TEXT NOT NULL REFERENCES users(id),download INTEGER NOT NULL CHECK(download IN (0,1)),created_at INTEGER NOT NULL,expires_at INTEGER NOT NULL,revoked_at INTEGER,FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;
   CREATE INDEX photo_claim_order ON photo_claims(workspace_id,order_id,created_at);
   CREATE TRIGGER photo_claim_scope_immutable BEFORE UPDATE ON photo_claims WHEN NEW.id<>OLD.id OR NEW.token_hash<>OLD.token_hash OR NEW.workspace_id<>OLD.workspace_id OR NEW.order_id<>OLD.order_id OR NEW.location_id<>OLD.location_id OR NEW.source<>OLD.source OR NEW.issuer_id<>OLD.issuer_id OR NEW.download<>OLD.download OR NEW.created_at<>OLD.created_at OR NEW.expires_at<>OLD.expires_at OR (OLD.revoked_at IS NOT NULL AND NEW.revoked_at IS NOT OLD.revoked_at) BEGIN SELECT RAISE(ABORT,'Claim scope is immutable'); END;
   CREATE TABLE photo_retention_holds(workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,held INTEGER NOT NULL CHECK(held IN (0,1)),reason TEXT NOT NULL,actor_id TEXT NOT NULL REFERENCES users(id),updated_at INTEGER NOT NULL,PRIMARY KEY(workspace_id,order_id),FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;`,
  `CREATE TABLE dealer_readiness_spans(id INTEGER PRIMARY KEY,device_id TEXT NOT NULL REFERENCES devices(id),workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,device_name TEXT NOT NULL,source TEXT NOT NULL CHECK(source IN ('device','simulation')),custody_id INTEGER NOT NULL,state TEXT NOT NULL CHECK(state IN ('available','busy','blocked','unknown')),start_at INTEGER NOT NULL,end_at INTEGER NOT NULL CHECK(end_at>=start_at)) STRICT;
   CREATE INDEX dealer_readiness_scope ON dealer_readiness_spans(workspace_id,location_id,source,start_at,end_at);
   CREATE INDEX dealer_readiness_device ON dealer_readiness_spans(device_id,id);`,
  `CREATE TABLE service_warranties(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,device_id TEXT NOT NULL REFERENCES devices(id),custody_id TEXT NOT NULL,source TEXT NOT NULL CHECK(source IN ('device','simulation')),revision INTEGER NOT NULL CHECK(revision>0),payload TEXT NOT NULL,UNIQUE(workspace_id,device_id,custody_id,source,revision)) STRICT;
   CREATE INDEX service_warranty_scope ON service_warranties(workspace_id,location_id,device_id);
   CREATE TRIGGER service_warranty_no_update BEFORE UPDATE ON service_warranties BEGIN SELECT RAISE(ABORT,'Warranty revision is immutable'); END;
   CREATE TRIGGER service_warranty_no_delete BEFORE DELETE ON service_warranties BEGIN SELECT RAISE(ABORT,'Warranty revision is immutable'); END;
   CREATE TABLE service_requests(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,device_id TEXT,source TEXT NOT NULL CHECK(source IN ('device','simulation')),status TEXT NOT NULL CHECK(status IN ('submitted','confirmed','shipped','received','rejected','cancelled')),revision INTEGER NOT NULL CHECK(revision>0),payload TEXT NOT NULL) STRICT;
   CREATE INDEX service_request_scope ON service_requests(workspace_id,location_id,source);
   CREATE TRIGGER service_request_snapshot BEFORE UPDATE ON service_requests WHEN NEW.id<>OLD.id OR NEW.workspace_id<>OLD.workspace_id OR NEW.location_id<>OLD.location_id OR NEW.device_id IS NOT OLD.device_id OR NEW.source<>OLD.source OR json_remove(NEW.payload,'$.status','$.revision','$.updatedAt','$.history')<>json_remove(OLD.payload,'$.status','$.revision','$.updatedAt','$.history') BEGIN SELECT RAISE(ABORT,'Service request snapshot is immutable'); END;
   CREATE TABLE service_ticket_links(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,target_kind TEXT NOT NULL CHECK(target_kind IN ('device','request')),target_id TEXT NOT NULL,custody_id TEXT NOT NULL,source TEXT NOT NULL,ticket_id TEXT NOT NULL REFERENCES operations_tickets(id),payload TEXT NOT NULL) STRICT;
   CREATE INDEX service_ticket_target ON service_ticket_links(workspace_id,target_kind,target_id,source);
   CREATE TRIGGER service_ticket_no_update BEFORE UPDATE ON service_ticket_links BEGIN SELECT RAISE(ABORT,'Service ticket association is immutable'); END;
   CREATE TRIGGER service_ticket_no_delete BEFORE DELETE ON service_ticket_links BEGIN SELECT RAISE(ABORT,'Service ticket association is immutable'); END;
   CREATE TABLE service_idempotency(workspace_id TEXT NOT NULL,request_key TEXT NOT NULL,fingerprint TEXT NOT NULL,result TEXT NOT NULL,PRIMARY KEY(workspace_id,request_key)) STRICT;`,
  `CREATE TABLE print_jobs(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,payload TEXT NOT NULL,UNIQUE(workspace_id,order_id),FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;
   CREATE TABLE print_attempts(id TEXT PRIMARY KEY,job_id TEXT NOT NULL REFERENCES print_jobs(id),payload TEXT NOT NULL) STRICT;
   CREATE INDEX print_attempt_job ON print_attempts(job_id);
   ALTER TABLE devices ADD COLUMN print_protocol INTEGER NOT NULL DEFAULT 0;`,
  `CREATE TABLE reconciliation_cases(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,location_id TEXT NOT NULL,order_id TEXT NOT NULL,source TEXT NOT NULL CHECK(source IN ('channel','simulation')),currency TEXT NOT NULL,type TEXT NOT NULL,updated_at INTEGER NOT NULL,payload TEXT NOT NULL,UNIQUE(workspace_id,location_id,order_id,source,currency,type),FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;
   CREATE INDEX reconciliation_case_scope ON reconciliation_cases(workspace_id,location_id,source,currency);
   CREATE TRIGGER reconciliation_case_identity BEFORE UPDATE ON reconciliation_cases WHEN NEW.id<>OLD.id OR NEW.workspace_id<>OLD.workspace_id OR NEW.location_id<>OLD.location_id OR NEW.order_id<>OLD.order_id OR NEW.source<>OLD.source OR NEW.currency<>OLD.currency OR NEW.type<>OLD.type BEGIN SELECT RAISE(ABORT,'Case identity is immutable'); END;
   CREATE TRIGGER reconciliation_case_no_delete BEFORE DELETE ON reconciliation_cases BEGIN SELECT RAISE(ABORT,'Case history is retained'); END;`,
  `CREATE TABLE supplies_manual_operations(workspace_id TEXT NOT NULL,request_key TEXT NOT NULL,fingerprint TEXT NOT NULL,result TEXT NOT NULL,PRIMARY KEY(workspace_id,request_key)) STRICT;
   CREATE TRIGGER supplies_manual_no_update BEFORE UPDATE ON supplies_manual_operations BEGIN SELECT RAISE(ABORT,'Manual operation evidence is immutable'); END;
   CREATE TRIGGER supplies_manual_no_delete BEFORE DELETE ON supplies_manual_operations BEGIN SELECT RAISE(ABORT,'Manual operation evidence is retained'); END;`,
  `CREATE TABLE order_responsibility(workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,assignee_id TEXT REFERENCES users(id),revision INTEGER NOT NULL CHECK(revision>=1),updated_at INTEGER NOT NULL,updated_by TEXT NOT NULL REFERENCES users(id),PRIMARY KEY(workspace_id,order_id),FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;
   CREATE TABLE order_responsibility_events(workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,request_key TEXT NOT NULL,expected_revision INTEGER NOT NULL CHECK(expected_revision>=0),revision INTEGER NOT NULL CHECK(revision=expected_revision+1),previous_assignee_id TEXT REFERENCES users(id),assignee_id TEXT REFERENCES users(id),actor_id TEXT NOT NULL REFERENCES users(id),reason TEXT NOT NULL CHECK(length(trim(reason)) BETWEEN 1 AND 500),created_at INTEGER NOT NULL,PRIMARY KEY(workspace_id,order_id,request_key),UNIQUE(workspace_id,order_id,revision),FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;
   CREATE TRIGGER order_responsibility_events_no_update BEFORE UPDATE ON order_responsibility_events BEGIN SELECT RAISE(ABORT,'Responsibility history is immutable'); END;
   CREATE TRIGGER order_responsibility_events_no_delete BEFORE DELETE ON order_responsibility_events BEGIN SELECT RAISE(ABORT,'Responsibility history is immutable'); END;`,
  `ALTER TABLE payment_attempts ADD COLUMN provider TEXT CHECK(provider IN ('alipay','wechat','paypal'));
   ALTER TABLE payment_attempts ADD COLUMN merchant_id TEXT;
   ALTER TABLE payment_attempts ADD COLUMN provider_reference TEXT;
   ALTER TABLE channel_payments ADD COLUMN provider TEXT CHECK(provider IN ('alipay','wechat','paypal'));
   ALTER TABLE channel_payments ADD COLUMN merchant_id TEXT;
   ALTER TABLE channel_payments ADD COLUMN provider_reference TEXT;
   ALTER TABLE refund_requests ADD COLUMN provider TEXT CHECK(provider IN ('alipay','wechat','paypal'));
   ALTER TABLE refund_requests ADD COLUMN merchant_id TEXT;
   ALTER TABLE refund_requests ADD COLUMN provider_reference TEXT;
   ALTER TABLE refund_requests ADD COLUMN payment_ids_json TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(payment_ids_json) AND json_type(payment_ids_json)='array');`,
  `CREATE TABLE device_print_settings(workspace_id TEXT NOT NULL,device_id TEXT NOT NULL REFERENCES devices(id),mode TEXT NOT NULL CHECK(mode IN ('immediate','deferred')),copies INTEGER NOT NULL CHECK(copies BETWEEN 1 AND 20),enabled_printer INTEGER NOT NULL CHECK(enabled_printer IN (0,1)),revision INTEGER NOT NULL CHECK(revision>0),operator_id TEXT NOT NULL REFERENCES users(id),ownership_started_at INTEGER NOT NULL,location_id TEXT NOT NULL,PRIMARY KEY(workspace_id,device_id)) STRICT;
   ALTER TABLE device_orders ADD COLUMN print_snapshot_json TEXT NOT NULL DEFAULT 'null' CHECK(json_valid(print_snapshot_json));
   CREATE TRIGGER order_print_snapshot_insert AFTER INSERT ON device_orders BEGIN UPDATE device_orders SET print_snapshot_json=COALESCE((SELECT json_object('mode',s.mode,'copies',s.copies,'operatorId',s.operator_id,'ownershipStartedAt',s.ownership_started_at,'locationId',s.location_id) FROM device_print_settings s JOIN devices d ON d.id=s.device_id AND d.workspace_id=s.workspace_id WHERE s.workspace_id=NEW.workspace_id AND s.device_id=NEW.device_id AND s.location_id=NEW.location_id AND s.location_id=d.location_id AND s.ownership_started_at=d.ownership_started_at),'null') WHERE workspace_id=NEW.workspace_id AND order_id=NEW.order_id; END;
   CREATE TRIGGER order_print_snapshot_immutable BEFORE UPDATE OF print_snapshot_json ON device_orders WHEN OLD.print_snapshot_json<>'null' AND NEW.print_snapshot_json<>OLD.print_snapshot_json BEGIN SELECT RAISE(ABORT,'Order print snapshot is immutable'); END;
   CREATE TABLE customer_sessions(id TEXT PRIMARY KEY,token_hash TEXT NOT NULL UNIQUE,csrf TEXT NOT NULL,expires_at INTEGER NOT NULL,revoked_at INTEGER) STRICT;
   CREATE TABLE customer_album_claims(token_hash TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,issuer_id TEXT NOT NULL REFERENCES users(id),expires_at INTEGER NOT NULL,consumed_by TEXT REFERENCES customer_sessions(id),consumed_at INTEGER,FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;
   CREATE INDEX customer_album_claim_order ON customer_album_claims(workspace_id,order_id);
   CREATE TABLE customer_albums(workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,customer_id TEXT NOT NULL REFERENCES customer_sessions(id),operator_id TEXT NOT NULL REFERENCES users(id),created_at INTEGER NOT NULL,PRIMARY KEY(workspace_id,order_id),FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;
   CREATE INDEX customer_album_owner ON customer_albums(customer_id,created_at);
   CREATE TABLE customer_printer_codes(token_hash TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,device_id TEXT NOT NULL REFERENCES devices(id),location_id TEXT NOT NULL,ownership_started_at INTEGER NOT NULL,created_at INTEGER NOT NULL) STRICT;
   CREATE TABLE customer_payment_requests(id TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,kind TEXT NOT NULL CHECK(kind IN ('customer','automation','device')),requester_id TEXT NOT NULL,request_key TEXT NOT NULL,actor_id TEXT NOT NULL REFERENCES users(id),provider TEXT NOT NULL CHECK(provider IN ('alipay','wechat','paypal')),amount_minor INTEGER NOT NULL CHECK(amount_minor>0),currency TEXT NOT NULL,merchant_id TEXT NOT NULL,source TEXT NOT NULL CHECK(source='simulation'),status TEXT NOT NULL CHECK(status IN ('pending','confirmed','failed','expired')),created_at INTEGER NOT NULL,expires_at INTEGER NOT NULL,updated_at INTEGER NOT NULL,UNIQUE(kind,requester_id,request_key),FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;
   CREATE INDEX customer_payment_pending ON customer_payment_requests(status,created_at);`,
  `CREATE TABLE customer_accounts(id TEXT PRIMARY KEY,created_at INTEGER NOT NULL,merged_into TEXT REFERENCES customer_accounts(id)) STRICT;
   INSERT INTO customer_accounts(id,created_at) SELECT id,0 FROM customer_sessions;
   CREATE TABLE customer_sessions_v30(id TEXT PRIMARY KEY,customer_id TEXT NOT NULL REFERENCES customer_accounts(id),provider TEXT CHECK(provider IN ('wechat','alipay')),token_hash TEXT NOT NULL UNIQUE,csrf TEXT NOT NULL,expires_at INTEGER NOT NULL,revoked_at INTEGER) STRICT;
   INSERT INTO customer_sessions_v30 SELECT id,id,NULL,token_hash,csrf,expires_at,revoked_at FROM customer_sessions;
   CREATE TABLE customer_album_claims_v30(token_hash TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,issuer_id TEXT NOT NULL REFERENCES users(id),expires_at INTEGER NOT NULL,consumed_by TEXT REFERENCES customer_accounts(id),consumed_at INTEGER,FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;
   INSERT INTO customer_album_claims_v30 SELECT * FROM customer_album_claims;
   CREATE TABLE customer_albums_v30(workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,customer_id TEXT NOT NULL REFERENCES customer_accounts(id),operator_id TEXT NOT NULL REFERENCES users(id),created_at INTEGER NOT NULL,PRIMARY KEY(workspace_id,order_id),FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;
   INSERT INTO customer_albums_v30 SELECT * FROM customer_albums;
   DROP TABLE customer_album_claims;
   DROP TABLE customer_albums;
   DROP TABLE customer_sessions;
   ALTER TABLE customer_sessions_v30 RENAME TO customer_sessions;
   ALTER TABLE customer_album_claims_v30 RENAME TO customer_album_claims;
   ALTER TABLE customer_albums_v30 RENAME TO customer_albums;
   CREATE INDEX customer_album_claim_order ON customer_album_claims(workspace_id,order_id);
   CREATE INDEX customer_album_owner ON customer_albums(customer_id,created_at);
   CREATE INDEX customer_session_account ON customer_sessions(customer_id,expires_at);
   CREATE TABLE customer_platform_identities(provider TEXT NOT NULL CHECK(provider IN ('wechat','alipay')),app_id TEXT NOT NULL,subject TEXT NOT NULL,customer_id TEXT NOT NULL REFERENCES customer_accounts(id),PRIMARY KEY(provider,app_id,subject),UNIQUE(customer_id,provider,app_id)) STRICT;
   CREATE TABLE customer_account_links(id TEXT PRIMARY KEY,token_hash TEXT NOT NULL UNIQUE,initiator_id TEXT NOT NULL REFERENCES customer_accounts(id),other_id TEXT REFERENCES customer_accounts(id),status TEXT NOT NULL CHECK(status IN ('pending','joined','confirmed','cancelled')),created_at INTEGER NOT NULL,expires_at INTEGER NOT NULL,confirmed_at INTEGER) STRICT;
   CREATE INDEX customer_account_link_initiator ON customer_account_links(initiator_id,expires_at);`,
  `ALTER TABLE refund_requests ADD COLUMN early_refund INTEGER NOT NULL DEFAULT 0 CHECK(early_refund IN (0,1));
   CREATE TABLE print_compensations(
     id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, order_id TEXT NOT NULL, refund_id TEXT NOT NULL,
     attempt_id TEXT NOT NULL UNIQUE, request_key TEXT NOT NULL, requester_id TEXT NOT NULL,
     reason TEXT NOT NULL, status TEXT NOT NULL CHECK(status IN ('queued','succeeded','failed','cancelled')),
     created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
     UNIQUE(workspace_id,refund_id), UNIQUE(workspace_id,order_id,request_key),
     FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id),
     FOREIGN KEY(refund_id) REFERENCES refund_requests(id),
     FOREIGN KEY(attempt_id) REFERENCES print_attempts(id)
   ) STRICT;
   CREATE INDEX print_compensation_scope ON print_compensations(workspace_id,order_id,status);`,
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
