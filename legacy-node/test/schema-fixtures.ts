import type { DatabaseSync } from 'node:sqlite';

export function removeCustomerPrintMigration(db: DatabaseSync): void {
  db.exec('DROP TABLE IF EXISTS print_compensations;');
  if(db.prepare('PRAGMA table_info(refund_requests)').all().some(item=>item.name==='early_refund'))db.exec('ALTER TABLE refund_requests DROP COLUMN early_refund');
  db.exec('DROP TABLE IF EXISTS customer_account_links; DROP TABLE IF EXISTS customer_platform_identities; DROP TRIGGER IF EXISTS order_print_snapshot_insert; DROP TRIGGER IF EXISTS order_print_snapshot_immutable; DROP TABLE IF EXISTS customer_payment_requests; DROP TABLE IF EXISTS customer_printer_codes; DROP TABLE IF EXISTS customer_albums; DROP TABLE IF EXISTS customer_album_claims; DROP TABLE IF EXISTS customer_sessions; DROP TABLE IF EXISTS device_print_settings; DROP TABLE IF EXISTS customer_accounts;');
  if(db.prepare('PRAGMA table_info(device_orders)').all().some(item=>item.name==='print_snapshot_json'))db.exec('ALTER TABLE device_orders DROP COLUMN print_snapshot_json');
  db.exec('DELETE FROM schema_migrations WHERE version>=29');
}

export function removePaymentChannelMigration(db: DatabaseSync): void {
  removeCustomerPrintMigration(db);
  for(const table of ['payment_attempts','channel_payments','refund_requests']) {
    const columns=['provider','merchant_id','provider_reference',...(table==='refund_requests'?['payment_ids_json']:[])];
    for(const column of columns)if(db.prepare(`PRAGMA table_info(${table})`).all().some(item=>item.name===column))db.exec(`ALTER TABLE ${table} DROP COLUMN ${column}`);
  }
  db.exec('DELETE FROM schema_migrations WHERE version>=28');
}

export function removeServiceCenterMigration(db: DatabaseSync): void { removePaymentChannelMigration(db); db.exec('DROP TABLE IF EXISTS order_responsibility_events; DROP TABLE IF EXISTS order_responsibility; DROP TABLE IF EXISTS supplies_manual_operations; DROP TABLE IF EXISTS reconciliation_cases; DROP TABLE IF EXISTS print_attempts; DROP TABLE IF EXISTS print_jobs; ALTER TABLE devices DROP COLUMN print_protocol; DROP TABLE IF EXISTS service_idempotency; DROP TABLE IF EXISTS service_ticket_links; DROP TABLE IF EXISTS service_requests; DROP TABLE IF EXISTS service_warranties; DELETE FROM schema_migrations WHERE version>=23'); }

export function removeDealerHomeMigration(db: DatabaseSync): void { removeServiceCenterMigration(db); db.exec('DROP TABLE IF EXISTS dealer_readiness_spans; DELETE FROM schema_migrations WHERE version>=22'); }

export function removePhotoDeliveryMigration(db: DatabaseSync): void {
  removeDealerHomeMigration(db);
  db.exec('DROP TABLE IF EXISTS photo_retention_holds; DROP TABLE IF EXISTS photo_claims; DROP TABLE IF EXISTS photo_delivery_policies; DELETE FROM schema_migrations WHERE version>=21');
}

export function removeConfigurationMigration(db: DatabaseSync): void {
  removePhotoDeliveryMigration(db);
  db.exec('DROP TABLE IF EXISTS configuration_deployments; DROP TABLE IF EXISTS configuration_bindings; DROP TABLE IF EXISTS configuration_versions; DROP TABLE IF EXISTS configuration_drafts;');
  for(const [table,columns] of Object.entries({devices:['config_capabilities_json'],device_orders:['pricing_snapshot_json','pricing_report_json']}))for(const column of columns) {
    if(db.prepare(`PRAGMA table_info(${table})`).all().some(item=>item.name===column))db.exec(`ALTER TABLE ${table} DROP COLUMN ${column}`);
  }
  db.exec('DELETE FROM schema_migrations WHERE version>=20');
}

export function removeSuppliesMigration(db: DatabaseSync): void {
  removeConfigurationMigration(db);
  db.exec('DROP TABLE IF EXISTS supplies_prints; DROP TABLE IF EXISTS supplies_evidence; DROP TABLE IF EXISTS supplies_alerts; DROP TABLE IF EXISTS supplies_history; DROP TABLE IF EXISTS supplies_loads; DROP TABLE IF EXISTS supplies_inventory; DROP TABLE IF EXISTS supplies_profiles;');
  db.exec('DELETE FROM schema_migrations WHERE version>=19');
}

export function removeDeliveryMigration(db: DatabaseSync): void {
  removeSuppliesMigration(db);
  db.exec('DROP TABLE IF EXISTS device_event_quarantine; DROP TABLE IF EXISTS device_transfers; DROP TABLE IF EXISTS device_lifecycle_events; DROP TABLE IF EXISTS device_ownership_history;');
  for(const [table,columns] of Object.entries({devices:['lifecycle_state','ownership_started_at'],device_orders:['device_name','device_serial']}))for(const column of columns) {
    if(db.prepare(`PRAGMA table_info(${table})`).all().some(item=>item.name===column))db.exec(`ALTER TABLE ${table} DROP COLUMN ${column}`);
  }
  db.exec('DELETE FROM schema_migrations WHERE version>=18');
}

/** Reconstruct the pre-dealer schema used by legacy upgrade fixtures. Test databases only. */
export function removeDealerMigrations(db: DatabaseSync): void {
  removeDeliveryMigration(db);
  db.exec('DROP TABLE IF EXISTS operations_notification_reads; DROP TABLE IF EXISTS operations_notifications; DROP TABLE IF EXISTS operations_attachments; DROP TABLE IF EXISTS operations_tickets; DROP TABLE IF EXISTS operations_alerts; DROP TABLE IF EXISTS operations_conditions; DROP TABLE IF EXISTS operations_settings; DROP TABLE IF EXISTS operations_runtime;');
  db.exec('DROP TABLE IF EXISTS settlement_bill_entries; DROP TABLE IF EXISTS settlement_bills; DROP TABLE IF EXISTS settlement_ledger; DROP TABLE IF EXISTS settlement_rules;');
  db.exec('DROP TABLE IF EXISTS refund_events; DROP TABLE IF EXISTS refund_requests; DROP TABLE IF EXISTS order_fulfillment_events; DROP TABLE IF EXISTS channel_payments; DROP TABLE IF EXISTS payment_attempts;');
  for (const [table, columns] of Object.entries({users:['must_change_password'],devices:['capabilities_json','components_json','components_seen_at','observation_source'],device_commands:['type','order_id','reason']})) for (const column of columns) {
    if(db.prepare(`PRAGMA table_info(${table})`).all().some(item=>item.name===column))db.exec(`ALTER TABLE ${table} DROP COLUMN ${column}`);
  }
  db.exec('DROP INDEX IF EXISTS payments_location_period; DROP INDEX IF EXISTS refunds_location_period; DROP INDEX IF EXISTS online_location_period; DROP INDEX IF EXISTS orders_location;');
  db.exec('DROP TABLE IF EXISTS invitation_locations; DROP TABLE IF EXISTS invitations; DROP TABLE IF EXISTS platform_roles; DROP TABLE IF EXISTS grant_locations; DROP TABLE IF EXISTS member_grants; DROP TABLE IF EXISTS memberships;');
  for(const table of ['device_orders','reported_payments','reported_refunds','device_online_spans']) {
    if(db.prepare(`PRAGMA table_info(${table})`).all().some(column=>column.name==='location_id'))db.exec(`ALTER TABLE ${table} DROP COLUMN location_id`);
  }
  if(db.prepare('PRAGMA table_info(sessions)').all().some(column=>column.name==='active_workspace_id'))db.exec('ALTER TABLE sessions DROP COLUMN active_workspace_id');
  db.exec('DELETE FROM schema_migrations WHERE version>=11');
}
