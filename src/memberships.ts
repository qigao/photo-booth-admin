import { randomUUID } from 'node:crypto';
import { EventEmitter } from 'node:events';
import type { DatabaseSync } from 'node:sqlite';
import type { PermissionGrant, Role } from './permissions.js';
import type { User } from './types.js';

export type MembershipStatus = 'active' | 'disabled';
export type RoleName = Role;
type AssignableRole = Exclude<Role, 'legacy_viewer'>;

export interface Membership {
  userId: string;
  workspaceId: string;
  workspaceName: string;
  status: MembershipStatus;
  grants: PermissionGrant[];
}

type Audit = (actor: User, action: string, target: string, outcome: string) => void;
type GrantRow = { id: string; role: Role; scopeKind: 'workspace' | 'locations' };

export class MembershipStore extends EventEmitter {
  constructor(private readonly db: DatabaseSync, private readonly audit: Audit) { super(); }

  grants(userId: string, workspaceId: string): PermissionGrant[] {
    const active = this.db.prepare('SELECT 1 FROM memberships WHERE user_id=? AND workspace_id=? AND status=\'active\'').get(userId, workspaceId);
    if (!active) return [];
    const rows = this.db.prepare(`SELECT id,role,scope_kind AS scopeKind FROM member_grants
      WHERE user_id=? AND workspace_id=? ORDER BY rowid`).all(userId, workspaceId) as unknown as GrantRow[];
    const locations = this.db.prepare('SELECT location_id AS locationId FROM grant_locations WHERE grant_id=? AND workspace_id=? ORDER BY location_id');
    return rows.map(row => ({
      role: row.role,
      scope: {
        workspaceId,
        locationIds: row.scopeKind === 'workspace'
          ? null
          : (locations.all(row.id, workspaceId) as unknown as { locationId: string }[]).map(item => item.locationId),
      },
    }));
  }

  memberships(userId: string): Membership[] {
    const rows = this.db.prepare(`SELECT m.workspace_id AS workspaceId,w.name AS workspaceName,m.status
      FROM memberships m JOIN workspaces w ON w.id=m.workspace_id WHERE m.user_id=? ORDER BY w.name,m.workspace_id`)
      .all(userId) as unknown as Omit<Membership, 'userId' | 'grants'>[];
    return rows.map(row => ({ userId, ...row, grants: this.grants(userId, row.workspaceId) }));
  }

  /** Called by legacy user provisioning, including from an existing transaction. */
  ensureLegacyUser(userId: string): void {
    const user = this.db.prepare('SELECT workspace_id AS workspaceId,role FROM users WHERE id=?').get(userId) as
      { workspaceId: string; role: 'admin' | 'viewer' } | undefined;
    if (!user) throw new Error('User not found');
    const now = Date.now();
    const inserted = this.db.prepare(`INSERT OR IGNORE INTO memberships(user_id,workspace_id,status,created_at,updated_at)
      VALUES (?,?,'active',?,?)`).run(userId, user.workspaceId, now, now);
    if (inserted.changes) {
      this.db.prepare(`INSERT INTO member_grants(id,user_id,workspace_id,role,scope_kind,created_at)
        VALUES (?,?,?,?, 'workspace',?)`).run(`legacy:${userId}`, userId, user.workspaceId, user.role === 'admin' ? 'owner' : 'legacy_viewer', now);
    }
    this.db.prepare('UPDATE sessions SET active_workspace_id=? WHERE user_id=? AND active_workspace_id IS NULL').run(user.workspaceId, userId);
  }

  setMember(actor: User, userId: string, role: AssignableRole, locationIds: string[] | null): void {
    this.transaction(() => {
      this.assertCanManage(actor, userId);
      this.assertAssignableRole(role);
      if (role === 'owner' && locationIds !== null) throw new Error('Owner requires all locations');
      const locations = this.validateScope(actor.workspaceId, locationIds);
      this.assertOwnerRetained(userId, actor.workspaceId, role === 'owner' && locations === null);
      this.upsertActiveMembership(userId, actor.workspaceId);
      this.db.prepare('DELETE FROM member_grants WHERE user_id=? AND workspace_id=?').run(userId, actor.workspaceId);
      this.insertGrant(userId, actor.workspaceId, role, locations);
      this.audit(actor, 'member.updated', `${actor.workspaceId}:${userId}`, 'succeeded');
    });
    this.emit('change', { userId, workspaceId: actor.workspaceId });
  }

  addGrant(actor: User, userId: string, role: AssignableRole, locationIds: string[] | null): void {
    this.transaction(() => {
      this.assertCanManage(actor, userId);
      this.assertAssignableRole(role);
      if (role === 'owner' && locationIds !== null) throw new Error('Owner requires all locations');
      const locations = this.validateScope(actor.workspaceId, locationIds);
      const membership = this.db.prepare('SELECT status FROM memberships WHERE user_id=? AND workspace_id=?')
        .get(userId, actor.workspaceId) as { status: MembershipStatus } | undefined;
      if (membership?.status === 'disabled') throw new Error('Cannot add grants to a disabled member');
      this.upsertActiveMembership(userId, actor.workspaceId);
      this.insertGrant(userId, actor.workspaceId, role, locations);
      this.audit(actor, 'member.updated', `${actor.workspaceId}:${userId}`, 'succeeded');
    });
    this.emit('change', { userId, workspaceId: actor.workspaceId });
  }

  disable(actor: User, userId: string): void {
    this.transaction(() => {
      this.assertCanManage(actor, userId);
      const membership = this.db.prepare('SELECT status FROM memberships WHERE user_id=? AND workspace_id=?').get(userId, actor.workspaceId);
      if (!membership) throw new Error('Membership not found');
      this.assertOwnerRetained(userId, actor.workspaceId, false);
      this.db.prepare("UPDATE memberships SET status='disabled',updated_at=? WHERE user_id=? AND workspace_id=?")
        .run(Date.now(), userId, actor.workspaceId);
      this.audit(actor, 'member.disabled', `${actor.workspaceId}:${userId}`, 'succeeded');
    });
    this.emit('change', { userId, workspaceId: actor.workspaceId });
  }

  private assertCanManage(actor: User, userId: string): void {
    if (actor.id === userId) throw new Error('Members cannot change their own grants');
    const owner = this.db.prepare(`SELECT 1 FROM memberships m JOIN member_grants g
      ON g.user_id=m.user_id AND g.workspace_id=m.workspace_id
      WHERE m.user_id=? AND m.workspace_id=? AND m.status='active'
        AND g.role='owner' AND g.scope_kind='workspace' LIMIT 1`).get(actor.id, actor.workspaceId);
    if (!owner) throw new Error('Workspace owner role required');
    if (!this.db.prepare('SELECT 1 FROM memberships WHERE user_id=? AND workspace_id=?').get(userId,actor.workspaceId)) throw new Error('Membership not found in this workspace');
  }

  private assertOwnerRetained(userId: string, workspaceId: string, remainsOwner: boolean): void {
    if (remainsOwner) return;
    const targetIsOwner = this.db.prepare(`SELECT 1 FROM memberships m JOIN member_grants g
      ON g.user_id=m.user_id AND g.workspace_id=m.workspace_id
      WHERE m.user_id=? AND m.workspace_id=? AND m.status='active' AND g.role='owner' AND g.scope_kind='workspace' LIMIT 1`)
      .get(userId, workspaceId);
    if (!targetIsOwner) return;
    const owners = Number(this.db.prepare(`SELECT COUNT(DISTINCT m.user_id) AS count FROM memberships m JOIN member_grants g
      ON g.user_id=m.user_id AND g.workspace_id=m.workspace_id
      WHERE m.workspace_id=? AND m.status='active' AND g.role='owner' AND g.scope_kind='workspace'`).get(workspaceId)?.count);
    if (owners <= 1) throw new Error('Cannot remove the last active workspace owner');
  }

  private validateScope(workspaceId: string, locationIds: string[] | null): string[] | null {
    if (locationIds === null) return null;
    if (!Array.isArray(locationIds) || locationIds.length > 1000) throw new Error('Location scope must be an array of at most 1000 locations');
    const unique = [...new Set(locationIds)];
    if (!unique.length || unique.some(id => typeof id !== 'string' || !id || id.length > 200)) throw new Error('Location IDs must contain 1–200 characters');
    const lookup = this.db.prepare('SELECT 1 FROM locations WHERE workspace_id=? AND id=?');
    if (unique.some(id => !lookup.get(workspaceId, id))) throw new Error('Location must belong to the active workspace');
    return unique.sort();
  }

  private assertAssignableRole(role: string): asserts role is AssignableRole {
    if (!['owner', 'manager', 'operations', 'finance', 'clerk', 'viewer', 'refund_approver'].includes(role)) {
      throw new Error('Role is not assignable');
    }
  }

  private upsertActiveMembership(userId: string, workspaceId: string): void {
    if (!this.db.prepare('SELECT 1 FROM users WHERE id=?').get(userId)) throw new Error('User not found');
    const now = Date.now();
    this.db.prepare(`INSERT INTO memberships(user_id,workspace_id,status,created_at,updated_at) VALUES (?,?,'active',?,?)
      ON CONFLICT(user_id,workspace_id) DO UPDATE SET status='active',updated_at=excluded.updated_at`).run(userId, workspaceId, now, now);
  }

  private insertGrant(userId: string, workspaceId: string, role: Role, locationIds: string[] | null): void {
    const id = randomUUID();
    this.db.prepare('INSERT INTO member_grants(id,user_id,workspace_id,role,scope_kind,created_at) VALUES (?,?,?,?,?,?)')
      .run(id, userId, workspaceId, role, locationIds === null ? 'workspace' : 'locations', Date.now());
    if (locationIds) {
      const insert = this.db.prepare('INSERT INTO grant_locations(grant_id,workspace_id,location_id) VALUES (?,?,?)');
      for (const locationId of locationIds) insert.run(id, workspaceId, locationId);
    }
  }

  private transaction<T>(operation: () => T): T {
    this.db.exec('BEGIN IMMEDIATE');
    try { const result = operation(); this.db.exec('COMMIT'); return result; }
    catch (error) { this.db.exec('ROLLBACK'); throw error; }
  }
}

export type { PermissionGrant } from './permissions.js';
