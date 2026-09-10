import { test } from 'node:test';
import assert from 'node:assert/strict';
import { DatabaseSync } from 'node:sqlite';
import { openDatabase } from '../src/database.js';
import { PlatformAdminStore } from '../src/platform-admin.js';
import { MembershipStore } from '../src/memberships.js';
import type { User } from '../src/types.js';

const passwordHash = `scrypt:${'a'.repeat(32)}:${'b'.repeat(128)}`;

const auditFor = (db: DatabaseSync) => (actor: User, action: string, target: string, outcome: string) => {
  db.prepare('INSERT INTO audit(workspace_id,actor_id,action,target,outcome,created_at) VALUES (?,?,?,?,?,?)')
    .run(actor.workspaceId, actor.id, action, target, outcome, Date.now());
};

function seed(db: DatabaseSync, workspaceId: string, userId: string, email = `${userId}@example.com`, role: 'admin' | 'viewer' = 'admin'): User {
  db.prepare('INSERT OR IGNORE INTO workspaces(id,name) VALUES (?,?)').run(workspaceId, `Workspace ${workspaceId}`);
  db.prepare('INSERT INTO users(id,email,password_hash,workspace_id,role) VALUES (?,?,?,?,?)').run(userId, email, 'hash', workspaceId, role);
  new MembershipStore(db, auditFor(db)).ensureLegacyUser(userId);
  return { id: userId, email, workspaceId, workspaceName: `Workspace ${workspaceId}`, role };
}

test('dealer ownership does not grant platform administration and platform administration grants no dealer access', () => {
  const db = openDatabase(':memory:');
  try {
    const owner = seed(db, 'dealer', 'owner');
    const platform = seed(db, 'home', 'platform', 'platform@example.com', 'viewer');
    const store = new PlatformAdminStore(db, auditFor(db));
    store.provision(platform.id, 'platform_admin');

    assert.equal(store.isAdmin(owner.id), false);
    assert.throws(() => store.workspaces(owner), /platform administrator/i);
    assert.equal(store.isAdmin(platform.id), true);
    assert.deepEqual(new MembershipStore(db, auditFor(db)).grants(platform.id, 'dealer'), []);
  } finally { db.close(); }
});

test('runtime checks are fresh and provision requires an existing account', () => {
  const db = openDatabase(':memory:');
  try {
    const actor = seed(db, 'home', 'platform');
    const store = new PlatformAdminStore(db, auditFor(db));
    assert.throws(() => store.provision('missing', 'platform_admin'), /account/i);
    store.provision(actor.id, 'platform_admin');
    assert.deepEqual(store.listRoles(actor).map(row => ({ id: row.id, platformAdmin: row.platformAdmin })), [{ id: actor.id, platformAdmin: true }]);
    db.prepare('DELETE FROM platform_roles WHERE user_id=?').run(actor.id);
    assert.equal(store.isAdmin(actor.id), false);
    assert.throws(() => store.listRoles(actor), /platform administrator/i);
  } finally { db.close(); }
});

test('platform role changes prevent self-demotion and preserve the last administrator', () => {
  const db = openDatabase(':memory:');
  try {
    const first = seed(db, 'one', 'first');
    const second = seed(db, 'two', 'second');
    const store = new PlatformAdminStore(db, auditFor(db));
    store.provision(first.id, 'platform_admin');
    assert.throws(() => store.provision(first.id, null), /last platform administrator/i);
    assert.throws(() => store.setRole(first, first.id, false), /own platform role/i);
    store.setRole(first, second.id, true);
    assert.equal(store.isAdmin(second.id), true);
    store.setRole(first, second.id, false);
    assert.equal(store.isAdmin(second.id), false);
    assert.ok(db.prepare("SELECT 1 FROM audit WHERE actor_id=? AND action='platform.role.updated' AND target=?").get(first.id, second.id));
  } finally { db.close(); }
});

test('mutations reject an actor whose platform role was revoked after authentication', () => {
  const db = openDatabase(':memory:');
  try {
    const actor = seed(db, 'home', 'actor');
    const remaining = seed(db, 'other', 'remaining');
    const target = seed(db, 'target-home', 'target');
    const store = new PlatformAdminStore(db, auditFor(db));
    store.provision(actor.id, 'platform_admin');
    store.provision(remaining.id, 'platform_admin');
    store.setRole(remaining, actor.id, false);

    assert.throws(() => store.setRole(actor, target.id, true), /platform administrator/i);
    assert.throws(() => store.createWorkspace(actor, 'Forbidden Dealer', target.email, passwordHash), /platform administrator/i);
    assert.equal(store.isAdmin(target.id), false);
    assert.equal(db.prepare('SELECT 1 FROM workspaces WHERE name=?').get('Forbidden Dealer'), undefined);
  } finally { db.close(); }
});

test('mutating authorization is evaluated inside the write transaction', () => {
  const db = openDatabase(':memory:');
  try {
    const actor = seed(db, 'home', 'actor');
    const target = seed(db, 'target-home', 'target');
    const initial = new PlatformAdminStore(db, auditFor(db));
    initial.provision(actor.id, 'platform_admin');
    class TransactionCheckingStore extends PlatformAdminStore {
      override isAdmin(userId: string): boolean {
        assert.equal(db.isTransaction, true, 'authorization must share the mutation transaction');
        return super.isAdmin(userId);
      }
    }
    const store = new TransactionCheckingStore(db, auditFor(db));
    store.setRole(actor, target.id, true);
  } finally { db.close(); }
});

test('creates a dealer and independent owner atomically and rolls back every record on audit failure', () => {
  const db = openDatabase(':memory:');
  try {
    const actor = seed(db, 'platform-home', 'platform');
    const store = new PlatformAdminStore(db, auditFor(db));
    store.provision(actor.id, 'platform_admin');
    const workspace = store.createWorkspace(actor, ' New Dealer ', 'OWNER@example.com', passwordHash);
    const owner = db.prepare('SELECT id,email,password_hash,workspace_id,role,must_change_password FROM users WHERE email=?').get('owner@example.com')!;
    assert.equal(owner.password_hash, passwordHash);
    assert.equal(owner.workspace_id, workspace.id);
    assert.equal(owner.role, 'admin');
    assert.equal(owner.must_change_password, 1);

    assert.equal(workspace.name, 'New Dealer');
    assert.deepEqual(new MembershipStore(db, auditFor(db)).grants(String(owner.id), workspace.id), [{ role: 'owner', scope: { workspaceId: workspace.id, locationIds: null } }]);
    assert.deepEqual(new MembershipStore(db, auditFor(db)).grants(actor.id, workspace.id), []);
    assert.ok(db.prepare("SELECT 1 FROM audit WHERE workspace_id=? AND actor_id=? AND action='platform.workspace.created' AND target=?").get(workspace.id, actor.id, workspace.id));
    assert.ok(store.workspaces(actor).some(row => row.id === workspace.id && row.ownerEmails.includes('owner@example.com')));

    assert.throws(() => store.createWorkspace(actor, 'Duplicate', 'OWNER@example.com', passwordHash), /already exists/i);
    assert.equal(db.prepare('SELECT 1 FROM workspaces WHERE name=?').get('Duplicate'), undefined);
    for (const email of ['', 'bad', 'a@b', 'a'.repeat(201)]) {
      assert.throws(() => store.createWorkspace(actor, 'Invalid', email, passwordHash), /email/i);
    }
    assert.throws(() => store.createWorkspace(actor, 'Invalid', 'valid@example.com', 'plaintext'), /password/i);
    db.exec("CREATE TRIGGER reject_platform_workspace_audit BEFORE INSERT ON audit WHEN NEW.action='platform.workspace.created' BEGIN SELECT RAISE(ABORT,'audit failure'); END;");
    assert.throws(() => store.createWorkspace(actor, 'Rollback Dealer', 'rollback@example.com', passwordHash), /audit failure/);
    assert.equal(db.prepare('SELECT 1 FROM workspaces WHERE name=?').get('Rollback Dealer'), undefined);
    assert.equal(db.prepare('SELECT 1 FROM users WHERE email=?').get('rollback@example.com'), undefined);
    assert.equal(db.prepare('SELECT COUNT(*) AS count FROM memberships').get()?.count, 2);
    assert.equal(db.prepare('SELECT COUNT(*) AS count FROM member_grants').get()?.count, 2);
  } finally { db.close(); }
});
