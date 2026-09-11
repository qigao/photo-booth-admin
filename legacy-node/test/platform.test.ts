import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, rm } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { createHash } from 'node:crypto';
import { DatabaseSync } from 'node:sqlite';

test('SQLite bookings persist and imports are explicit, atomic and workspace scoped', async () => {
  const module = await import('../src/store.js');
  assert.equal(typeof module.PlatformStore, 'function', 'SQLite platform store must exist');
  const dir = await mkdtemp(join(tmpdir(), 'frame-db-'));
  const file = join(dir, 'admin.sqlite');
  let store = new module.PlatformStore(file);
  try {
    const a = store.createWorkspace('Studio A');
    const b = store.createWorkspace('Studio B');
    const actor = store.createUser({ email: 'admin@example.com', passwordHash: 'test-hash', workspaceId: a.id, role: 'admin' });
    assert.deepEqual(store.bookings(a.id), []);
    const booking = store.addBooking(actor, { name: 'Private event', email: 'client@example.com', date: '2026-10-12', booth: 'Classic', amount: 250.5 });
    assert.deepEqual(store.bookings(b.id), []);
    assert.equal(store.audit(a.id).filter(row => row.action === 'booking.created').length, 1);
    const session = store.createSession(actor.id);
    const inspector = new DatabaseSync(file);
    try {
      const key = inspector.prepare('SELECT token_hash FROM sessions').get()?.token_hash;
      assert.equal(key, createHash('sha256').update(session.token).digest('hex'));
      assert.notEqual(key, session.token);
      inspector.exec("CREATE TRIGGER reject_booking_audit BEFORE INSERT ON audit WHEN NEW.action='booking.created' BEGIN SELECT RAISE(ABORT,'audit unavailable'); END;");
      assert.throws(() => store.addBooking(actor, { ...booking, name: 'Must roll back' }), /audit unavailable/);
      assert.equal(store.bookings(a.id).length, 1);
      inspector.exec('DROP TRIGGER reject_booking_audit');
    } finally { inspector.close(); }
    store.close();
    store = new module.PlatformStore(file);
    assert.equal(store.session(session.token)?.user?.id, actor.id);
    assert.equal(store.session(session.token, session.expiresAt), null);
    assert.equal(store.bookings(a.id)[0].amount, 250.5);
    assert.equal(store.bookings(a.id)[0].id, booking.id);
    const adminB = store.createUser({ email: 'b@example.com', passwordHash: 'test-hash', workspaceId: b.id, role: 'admin' });
    const legacy = [{ ...booking, id: 'legacy-1', status: 'Confirmed' }, { ...booking, id: 'legacy-older', status: 'Completed' }];
    assert.equal(store.importBookings(adminB, legacy), 2);
    assert.equal(store.importBookings(adminB, legacy), 0);
    assert.deepEqual(store.bookings(b.id).map(row => row.id), ['legacy-1', 'legacy-older']);
    assert.throws(() => store.importBookings(adminB, [{ ...booking, id: 'legacy-2' }, { ...booking, id: 'bad', amount: -1 }]));
    assert.equal(store.bookings(b.id).length, 2);
    assert.throws(() => store.importBookings(adminB, [{ ...booking, id: 'new' }, { ...booking, id: 'legacy-1', name: 'conflict' }]));
    assert.equal(store.bookings(b.id).length, 2);
    assert.equal(store.audit(a.id).some(row => row.actorId === adminB.id), false);
    assert.equal(store.audit(b.id).filter(row => row.action === 'bookings.imported').length, 1);
    const imported = new DatabaseSync(file);
    try { assert.equal(imported.prepare('SELECT COUNT(*) AS count FROM imports').get()?.count, 1); }
    finally { imported.close(); }
    const viewer = store.createUser({ email: 'viewer@example.com', passwordHash: 'test-hash', workspaceId: a.id, role: 'viewer' });
    assert.throws(() => store.addBooking(viewer, booking), /Administrator/);
    assert.throws(() => store.importBookings(viewer, legacy), /Administrator/);
    assert.equal(store.consumeLimit('test-limit', 1, 1000, 100), true);
    assert.equal(store.consumeLimit('test-limit', 1, 1000, 200), false);
    assert.equal(store.consumeLimit('test-limit', 1, 1000, 1100), true);
  } finally { store.close(); await rm(dir, { recursive: true, force: true }); }
});

test('a future database schema is rejected without modifying existing data', async () => {
  const { PlatformStore } = await import('../src/store.js');
  const dir = await mkdtemp(join(tmpdir(), 'frame-future-'));
  const file = join(dir, 'future.sqlite');
  const db = new DatabaseSync(file);
  try {
    db.exec("CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY); INSERT INTO schema_migrations VALUES (99); CREATE TABLE sentinel(value TEXT); INSERT INTO sentinel VALUES ('preserve me');");
    assert.throws(() => new PlatformStore(file), /newer/);
    assert.equal(db.prepare('SELECT value FROM sentinel').get()?.value, 'preserve me');
    assert.equal(db.prepare('SELECT version FROM schema_migrations').get()?.version, 99);
    assert.equal(db.prepare("SELECT COUNT(*) AS count FROM sqlite_master WHERE name='users'").get()?.count, 0);
  } finally { db.close(); await rm(dir, { recursive: true, force: true }); }
});
