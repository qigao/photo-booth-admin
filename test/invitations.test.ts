import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { DatabaseSync } from 'node:sqlite';
import { openDatabase } from '../src/database.js';
import { InvitationStore } from '../src/invitations.js';
import { MembershipStore } from '../src/memberships.js';
import { PlatformStore } from '../src/store.js';
import type { User } from '../src/types.js';

function seed(db: DatabaseSync, workspace: string, user: string, role: 'admin' | 'viewer' = 'admin'): User {
  db.prepare('INSERT OR IGNORE INTO workspaces(id,name) VALUES (?,?)').run(workspace, `Workspace ${workspace}`);
  db.prepare('INSERT INTO users(id,email,password_hash,workspace_id,role) VALUES (?,?,?,?,?)')
    .run(user, `${user}@example.com`, 'hash', workspace, role);
  const actor = { id: user, email: `${user}@example.com`, workspaceId: workspace, workspaceName: `Workspace ${workspace}`, role };
  new MembershipStore(db, auditFor(db)).ensureLegacyUser(user);
  return actor;
}

const auditFor = (db: DatabaseSync) => (actor: User, action: string, target: string, outcome: string) => {
  db.prepare('INSERT INTO audit(workspace_id,actor_id,action,target,outcome,created_at) VALUES (?,?,?,?,?,?)')
    .run(actor.workspaceId, actor.id, action, target, outcome, Date.now());
};

test('creates hashed expiring invitations and only lists sanitized values', () => {
  const db = openDatabase(':memory:');
  try {
    const owner = seed(db, 'a', 'owner');
    db.prepare('INSERT INTO locations(id,workspace_id,name,address) VALUES (?,?,?,?)').run('shop', 'a', 'Shop', '');
    const store = new InvitationStore(db, auditFor(db));
    const now = 1_700_000_000_000;
    const issued = store.create(owner, { email: 'Staff@Example.COM', role: 'clerk', locationIds: ['shop'] }, now);
    assert.match(issued.token, /^[a-f0-9]{64}$/);
    assert.equal(issued.expiresAt, now + 48 * 60 * 60 * 1000);
    const row = db.prepare('SELECT token_hash AS tokenHash FROM invitations WHERE id=?').get(issued.id);
    assert.equal(row?.tokenHash, createHash('sha256').update(issued.token).digest('hex'));
    assert.equal(JSON.stringify(store.list(owner)).includes(issued.token), false);
    assert.deepEqual({ ...store.preview(issued.token, now)! }, { email: 'staff@example.com', workspaceName: 'Workspace a', expiresAt: issued.expiresAt });
    assert.equal(store.preview(issued.token, issued.expiresAt), null);
    assert.throws(() => store.create(owner, { email: 'x@example.com', role: 'legacy_viewer' as 'viewer', locationIds: null }, now), /assignable/i);
  } finally { db.close(); }
});

test('owner authorization is rechecked for issue and revoke and audit failure rolls back', () => {
  const db = openDatabase(':memory:');
  try {
    const owner = seed(db, 'a', 'owner');
    const stranger = seed(db, 'b', 'stranger', 'viewer');
    const store = new InvitationStore(db, auditFor(db));
    assert.throws(() => store.create(stranger, { email: 'x@example.com', role: 'viewer', locationIds: null }, 10), /owner role required/i);
    const invitation = store.create(owner, { email: 'x@example.com', role: 'viewer', locationIds: null }, 10);
    assert.throws(() => store.revoke(stranger, invitation.id), /owner role required|not found/i);
    db.exec("CREATE TRIGGER reject_invitation_audit BEFORE INSERT ON audit WHEN NEW.action='invitation.revoked' BEGIN SELECT RAISE(ABORT,'audit failure'); END;");
    assert.throws(() => store.revoke(owner, invitation.id), /audit failure/);
    assert.ok(store.preview(invitation.token, 11));
  } finally { db.close(); }
});

test('accepts an existing exact-email account and refuses active replacement or stale authorization', () => {
  const db = openDatabase(':memory:');
  try {
    const owner = seed(db, 'a', 'owner');
    const recipient = seed(db, 'home', 'recipient', 'viewer');
    db.prepare('INSERT INTO locations(id,workspace_id,name,address) VALUES (?,?,?,?)').run('shop', 'a', 'Shop', '');
    const store = new InvitationStore(db, auditFor(db));
    const invitation = store.create(owner, { email: recipient.email, role: 'operations', locationIds: ['shop'] }, 100);
    assert.throws(() => store.accept(invitation.token, owner.id, 101), /email/i);
    assert.deepEqual(store.accept(invitation.token, recipient.id, 101), { userId: recipient.id, workspaceId: 'a' });
    const memberships = new MembershipStore(db, auditFor(db));
    assert.deepEqual(memberships.grants(recipient.id, 'a'), [{ role: 'operations', scope: { workspaceId: 'a', locationIds: ['shop'] } }]);

    const duplicate = store.create(owner, { email: recipient.email, role: 'viewer', locationIds: null }, 200);
    assert.throws(() => store.accept(duplicate.token, recipient.id, 201), /active member/i);
    db.prepare("UPDATE memberships SET status='disabled' WHERE user_id=? AND workspace_id='a'").run(recipient.id);
    const disabled = store.create(owner, { email: recipient.email, role: 'finance', locationIds: null }, 300);
    assert.deepEqual(store.accept(disabled.token, recipient.id, 301), { userId: recipient.id, workspaceId: 'a' });
    assert.deepEqual(memberships.grants(recipient.id, 'a'), [{ role: 'finance', scope: { workspaceId: 'a', locationIds: null } }]);

    const stale = store.create(owner, { email: 'late@example.com', role: 'clerk', locationIds: ['shop'] }, 400);
    db.prepare('UPDATE locations SET deleted_at=? WHERE id=?').run(401, 'shop');
    assert.throws(() => store.acceptNew(stale.token, { passwordHash: 'new-hash' }, 402), /location/i);
  } finally { db.close(); }
});

test('acceptNew creates a legacy viewer identity plus destination grant atomically', () => {
  const db = openDatabase(':memory:');
  try {
    const owner = seed(db, 'a', 'owner');
    const store = new InvitationStore(db, auditFor(db));
    const invitation = store.create(owner, { email: 'new@example.com', role: 'manager', locationIds: null }, 100);
    const result = store.acceptNew(invitation.token, { passwordHash: 'password-hash' }, 101);
    const user = db.prepare('SELECT email,password_hash AS passwordHash,workspace_id AS workspaceId,role FROM users WHERE id=?').get(result.userId);
    assert.deepEqual({ ...user }, { email: 'new@example.com', passwordHash: 'password-hash', workspaceId: 'a', role: 'viewer' });
    assert.deepEqual(new MembershipStore(db, auditFor(db)).grants(result.userId, 'a'), [{ role: 'manager', scope: { workspaceId: 'a', locationIds: null } }]);
    assert.equal(store.preview(invitation.token, 102), null);
  } finally { db.close(); }
});

test('canonicalizes mixed-case invitations for new and existing login accounts', () => {
  const store = new PlatformStore(':memory:');
  try {
    const workspace = store.createWorkspace('Canonical');
    const home = store.createWorkspace('Existing home');
    const owner = store.createUser({ email: 'Owner@Example.COM', passwordHash: 'owner-hash', workspaceId: workspace.id, role: 'admin' });
    const existing = store.createUser({ email: 'Existing@Example.COM', passwordHash: 'existing-hash', workspaceId: home.id, role: 'viewer' });

    const forNew = store.invitations.create(owner, { email: 'Alice@Example.COM', role: 'viewer', locationIds: null }, 100);
    const acceptedNew = store.invitations.acceptNew(forNew.token, { passwordHash: 'alice-hash' }, 101);
    assert.equal(store.credential('alice@example.com')?.id, acceptedNew.userId);
    assert.equal(store.credential('ALICE@EXAMPLE.COM')?.email, 'alice@example.com');

    const forExisting = store.invitations.create(owner, { email: 'Existing@Example.COM', role: 'finance', locationIds: null }, 200);
    assert.deepEqual(store.invitations.accept(forExisting.token, existing.id, 201), { userId: existing.id, workspaceId: workspace.id });
  } finally { store.close(); }
});
