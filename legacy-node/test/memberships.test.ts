import { removeDealerMigrations } from './schema-fixtures.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { openDatabase } from '../src/database.js';
import { MembershipStore } from '../src/memberships.js';
import type { User } from '../src/types.js';

function seed(db: DatabaseSync, workspace: string, user: string, role: 'admin' | 'viewer' = 'admin'): User {
  db.prepare('INSERT INTO workspaces(id,name) VALUES (?,?)').run(workspace, `Workspace ${workspace}`);
  db.prepare('INSERT INTO users(id,email,password_hash,workspace_id,role) VALUES (?,?,?,?,?)')
    .run(user, `${user}@example.com`, 'test', workspace, role);
  return { id: user, email: `${user}@example.com`, workspaceId: workspace, workspaceName: `Workspace ${workspace}`, role };
}

const auditFor = (db: DatabaseSync) => (actor: User, action: string, target: string, outcome: string) => {
  db.prepare('INSERT INTO audit(workspace_id,actor_id,action,target,outcome,created_at) VALUES (?,?,?,?,?,?)')
    .run(actor.workspaceId, actor.id, action, target, outcome, Date.now());
};

test('migration 11 backfills legacy memberships and active sessions and survives reopen', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'frame-membership-'));
  const file = join(dir, 'admin.sqlite');
  let db = openDatabase(file);
  try {
    const admin = seed(db, 'one', 'admin');
    const viewer = seed(db, 'two', 'viewer', 'viewer');
    db.prepare('INSERT INTO sessions(token_hash,user_id,csrf,expires_at,active_workspace_id) VALUES (?,?,?,?,NULL)')
      .run('token', viewer.id, 'csrf', Date.now() + 1000);
    removeDealerMigrations(db);
    db.close(); db = openDatabase(file);
    const memberships = new MembershipStore(db, auditFor(db));
    assert.deepEqual(memberships.grants(admin.id, 'one'), [{ role: 'owner', scope: { workspaceId: 'one', locationIds: null } }]);
    assert.deepEqual(memberships.grants(viewer.id, 'two'), [{ role: 'legacy_viewer', scope: { workspaceId: 'two', locationIds: null } }]);
    assert.equal(db.prepare('SELECT active_workspace_id AS id FROM sessions WHERE token_hash=?').get('token')?.id, 'two');
    db.close(); db = openDatabase(file);
    assert.equal(new MembershipStore(db, auditFor(db)).memberships(admin.id)[0].workspaceName, 'Workspace one');
    assert.equal(db.prepare('SELECT COUNT(*) AS count FROM platform_roles').get()?.count, 0);
  } finally { db.close(); await rm(dir, { recursive: true, force: true }); }
});

test('historical multi-workspace memberships retain paired roles and validated location scopes', () => {
  const db = openDatabase(':memory:');
  try {
    const ownerA = seed(db, 'a', 'owner-a');
    const ownerB = seed(db, 'b', 'owner-b');
    const target = seed(db, 'home', 'target', 'viewer');
    const store = new MembershipStore(db, auditFor(db));
    [ownerA, ownerB, target].forEach(user => store.ensureLegacyUser(user.id));
    db.prepare('INSERT INTO locations(id,workspace_id,name,address) VALUES (?,?,?,?)').run('a1', 'a', 'A1', '');
    db.prepare('INSERT INTO locations(id,workspace_id,name,address) VALUES (?,?,?,?)').run('x', 'a', 'X', '');
    db.prepare('INSERT INTO locations(id,workspace_id,name,address) VALUES (?,?,?,?)').run('y', 'a', 'Y', '');
    db.prepare('INSERT INTO locations(id,workspace_id,name,address) VALUES (?,?,?,?)').run('b1', 'b', 'B1', '');
    // Historical memberships predate direct account provisioning.
    for(const workspace of ['a','b']) db.prepare("INSERT INTO memberships(user_id,workspace_id,status,created_at,updated_at) VALUES (?,?,'active',0,0)").run(target.id,workspace);
    store.setMember(ownerA, target.id, 'manager', ['a1', 'a1']);
    store.addGrant(ownerA, target.id, 'finance', ['a1']);
    store.setMember(ownerB, target.id, 'viewer', null);
    const beforeInvalidOwner=store.grants(target.id,'a'),auditCount=db.prepare('SELECT COUNT(*) n FROM audit').get()!.n;
    for(const operation of ['setMember','addGrant'] as const) {
      assert.throws(()=>store[operation](ownerA,target.id,'owner',['a1']),/Owner requires all locations/);
      assert.deepEqual(store.grants(target.id,'a'),beforeInvalidOwner);
      assert.equal(db.prepare('SELECT COUNT(*) n FROM audit').get()!.n,auditCount);
    }
    assert.deepEqual(store.grants(target.id, 'a'), [
      { role: 'manager', scope: { workspaceId: 'a', locationIds: ['a1'] } },
      { role: 'finance', scope: { workspaceId: 'a', locationIds: ['a1'] } },
    ]);
    assert.equal(store.memberships(target.id).length, 3);
    assert.throws(() => store.setMember(ownerA, target.id, 'clerk', ['b1']), /workspace/i);
    assert.throws(() => store.setMember(ownerA, target.id, 'clerk', []), /location/i);
    assert.throws(() => store.setMember(ownerA, target.id, 'clerk', 'xy' as unknown as string[]), /location/i);
    assert.throws(() => store.setMember(ownerA, target.id, 'legacy_viewer' as 'viewer', null), /assignable/i);
  } finally { db.close(); }
});

test('membership changes re-query owners, revoke grants, protect self and last owner, and roll back with audit', () => {
  const db = openDatabase(':memory:');
  try {
    const owner = seed(db, 'a', 'owner');
    const target = seed(db, 'home', 'target', 'viewer');
    const store = new MembershipStore(db, auditFor(db));
    store.ensureLegacyUser(owner.id); store.ensureLegacyUser(target.id);
    db.prepare("INSERT INTO memberships(user_id,workspace_id,status,created_at,updated_at) VALUES (?,'a','active',0,0)").run(target.id);
    assert.throws(() => store.setMember(owner, owner.id, 'viewer', null), /own/i);
    assert.throws(() => store.disable(owner, owner.id), /own|last owner/i);
    store.setMember(owner, target.id, 'owner', null);
    const targetInA = { ...target, workspaceId: 'a', workspaceName: 'Workspace a' };
    store.disable(owner, target.id);
    assert.deepEqual(store.grants(target.id, 'a'), []);
    assert.equal(store.memberships(target.id).find(item => item.workspaceId === 'a')?.status, 'disabled');
    assert.throws(() => store.setMember(targetInA, owner.id, 'viewer', null), /owner role required/i);

    store.setMember(owner, target.id, 'viewer', null);
    db.exec("CREATE TRIGGER reject_member_audit BEFORE INSERT ON audit WHEN NEW.action='member.updated' BEGIN SELECT RAISE(ABORT,'audit failure'); END;");
    assert.throws(() => store.setMember(owner, target.id, 'finance', null), /audit failure/);
    assert.equal(store.grants(target.id, 'a')[0].role, 'viewer');
  } finally { db.close(); }
});

test('adding a grant cannot reactivate a disabled member or restore retained owner grants', () => {
  const db = openDatabase(':memory:');
  try {
    const owner = seed(db, 'a', 'owner');
    const target = seed(db, 'home', 'target', 'viewer');
    const store = new MembershipStore(db, auditFor(db));
    store.ensureLegacyUser(owner.id); store.ensureLegacyUser(target.id);
    db.prepare("INSERT INTO memberships(user_id,workspace_id,status,created_at,updated_at) VALUES (?,'a','active',0,0)").run(target.id);
    store.setMember(owner, target.id, 'owner', null);
    store.disable(owner, target.id);
    assert.throws(() => store.addGrant(owner, target.id, 'viewer', null), /disabled/i);
    assert.deepEqual(store.grants(target.id, 'a'), []);
    assert.equal(store.memberships(target.id).find(item => item.workspaceId === 'a')?.status, 'disabled');
  } finally { db.close(); }
});
