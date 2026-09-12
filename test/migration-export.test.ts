import test from 'node:test';
import assert from 'node:assert/strict';
import { deriveOperatorSlug, deriveUsername, exportLegacySnapshot } from '../legacy-node/src/migration-export.js';

test('migration exporter derives username without exporting account email', () => {
  assert.equal(deriveUsername('Disty@example.com'), 'disty');
  assert.throws(() => deriveUsername('name+tag@example.com'), /Cannot derive/);
});

test('migration exporter creates a deterministic operator slug', () => {
  assert.equal(deriveOperatorSlug('Dream Booth / Shanghai'), 'dream-booth-shanghai');
  assert.throws(() => deriveOperatorSlug('---'), /Cannot derive/);
});

test('migration exporter excludes password and MQTT credential columns', () => {
  const statements: string[] = [];
  const db = { prepare(sql: string) { statements.push(sql); return { all: () => sql.startsWith('SELECT id,name') ? [{ id: 'op-a', name: 'Studio A' }] : sql.startsWith('SELECT id,email') ? [{ id: 'user-a', email: 'owner@example.com', operator_id: 'op-a', role: 'admin' }] : sql.startsWith('SELECT id,workspace_id AS operator_id,name') ? [] : [{ id: 'device-a', operator_id: 'op-a', location_id: 'location-a', name: 'Booth A', serial: 'A-001', model: 'Mini', connection_state: 'online' }] } } };
  const snapshot = exportLegacySnapshot(db);
  assert.equal(snapshot.users[0]?.username, 'owner');
  assert.equal(Object.hasOwn(snapshot.users[0] ?? {}, 'email'), false);
  assert.equal(Object.hasOwn(snapshot.devices[0] ?? {}, 'credential_hash'), false);
  assert.equal(statements.some(sql => /password_hash|credential_hash|sessions|reported_payments/i.test(sql)), false);
});
