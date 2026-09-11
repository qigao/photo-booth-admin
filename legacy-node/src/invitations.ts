import { createHash, randomBytes, randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { Role } from './permissions.js';
import type { User } from './types.js';

type AssignableRole = Exclude<Role, 'legacy_viewer'>;
type Audit = (actor: User, action: string, target: string, outcome: string) => void;

export interface InvitationInput {
  email: string;
  role: AssignableRole;
  locationIds: string[] | null;
  expiresInMs?: number;
}

export interface InvitationSummary {
  id: string;
  email: string;
  role: AssignableRole;
  locationIds: string[] | null;
  issuerId: string;
  createdAt: number;
  expiresAt: number;
  revokedAt: number | null;
  consumedAt: number | null;
}

type InvitationRow = {
  id: string; workspaceId: string; workspaceName?: string; issuerId: string; email: string;
  role: AssignableRole; scopeKind: 'workspace' | 'locations'; createdAt: number; expiresAt: number;
  revokedAt: number | null; consumedAt: number | null;
};

const DAY = 24 * 60 * 60 * 1000;
const digest = (token: string) => createHash('sha256').update(token).digest('hex');

export class InvitationStore {
  constructor(private readonly db: DatabaseSync, private readonly audit: Audit) {}

  create(actor: User, input: InvitationInput, now = Date.now()): { id: string; token: string; expiresAt: number } {
    return this.transaction(() => {
      this.assertOwner(actor.id, actor.workspaceId);
      const email = this.validateEmail(input.email);
      this.assertAssignableRole(input.role);
      const locations = this.validateScope(actor.workspaceId, input.locationIds);
      const duration = input.expiresInMs ?? 2 * DAY;
      if (!Number.isSafeInteger(duration) || duration <= 0 || duration > 7 * DAY) throw new Error('Invitation expiry must be between 1ms and 7 days');
      const id = randomUUID();
      const token = randomBytes(32).toString('hex');
      const expiresAt = now + duration;
      this.db.prepare(`INSERT INTO invitations
        (id,workspace_id,issuer_id,email,role,scope_kind,token_hash,created_at,expires_at)
        VALUES (?,?,?,?,?,?,?,?,?)`).run(id, actor.workspaceId, actor.id, email, input.role,
          locations === null ? 'workspace' : 'locations', digest(token), now, expiresAt);
      this.insertLocations(id, actor.workspaceId, locations);
      this.audit(actor, 'invitation.created', id, 'succeeded');
      return { id, token, expiresAt };
    });
  }

  list(actor: User): InvitationSummary[] {
    return this.transaction(() => {
      this.assertOwner(actor.id, actor.workspaceId);
      const rows = this.db.prepare(`SELECT id,issuer_id AS issuerId,email,role,scope_kind AS scopeKind,
        created_at AS createdAt,expires_at AS expiresAt,revoked_at AS revokedAt,consumed_at AS consumedAt
        FROM invitations WHERE workspace_id=? ORDER BY created_at DESC,id`).all(actor.workspaceId) as unknown as InvitationRow[];
      return rows.map(row => ({
        id: row.id, email: row.email, role: row.role, locationIds: this.locations(row.id, actor.workspaceId),
        issuerId: row.issuerId, createdAt: row.createdAt, expiresAt: row.expiresAt,
        revokedAt: row.revokedAt, consumedAt: row.consumedAt,
      }));
    });
  }

  revoke(actor: User, id: string, now = Date.now()): void {
    this.transaction(() => {
      this.assertOwner(actor.id, actor.workspaceId);
      const invitation = this.db.prepare('SELECT revoked_at,consumed_at FROM invitations WHERE id=? AND workspace_id=?')
        .get(id, actor.workspaceId) as { revoked_at: number | null; consumed_at: number | null } | undefined;
      if (!invitation) throw new Error('Invitation not found');
      if (invitation.consumed_at !== null) throw new Error('Invitation has already been accepted');
      if (invitation.revoked_at === null) this.db.prepare('UPDATE invitations SET revoked_at=? WHERE id=?').run(now, id);
      this.audit(actor, 'invitation.revoked', id, 'succeeded');
    });
  }

  preview(token: string, now = Date.now()): { email: string; workspaceName: string; expiresAt: number } | null {
    if (!/^[a-f0-9]{64}$/.test(token)) return null;
    const row = this.db.prepare(`SELECT i.email,w.name AS workspaceName,i.expires_at AS expiresAt
      FROM invitations i JOIN workspaces w ON w.id=i.workspace_id
      WHERE i.token_hash=? AND i.revoked_at IS NULL AND i.consumed_at IS NULL AND i.expires_at>?`).get(digest(token), now);
    if (!row) return null;
    return { email: String(row.email), workspaceName: String(row.workspaceName), expiresAt: Number(row.expiresAt) };
  }

  accept(token: string, userId: string, now = Date.now()): { userId: string; workspaceId: string } {
    return this.transaction(() => {
      const invitation = this.validInvitation(token, now);
      const user = this.db.prepare('SELECT email FROM users WHERE id=?').get(userId) as { email: string } | undefined;
      if (!user) throw new Error('User not found');
      if (user.email !== invitation.email) throw new Error('Invitation email must exactly match the account email');
      this.applyInvitation(invitation, userId, now);
      return { userId, workspaceId: invitation.workspaceId };
    });
  }

  acceptNew(token: string, input: { passwordHash: string }, now = Date.now()): { userId: string; workspaceId: string } {
    return this.transaction(() => {
      const invitation = this.validInvitation(token, now);
      if (typeof input.passwordHash !== 'string' || !input.passwordHash) throw new Error('Password hash is required');
      if (this.db.prepare('SELECT 1 FROM users WHERE email=?').get(invitation.email)) throw new Error('An account with this email already exists');
      const userId = randomUUID();
      this.db.prepare(`INSERT INTO users(id,email,password_hash,workspace_id,role) VALUES (?,?,?,?,'viewer')`)
        .run(userId, invitation.email, input.passwordHash, invitation.workspaceId);
      this.applyInvitation(invitation, userId, now);
      return { userId, workspaceId: invitation.workspaceId };
    });
  }

  private validInvitation(token: string, now: number): InvitationRow {
    if (!/^[a-f0-9]{64}$/.test(token)) throw new Error('Invitation is invalid or expired');
    const invitation = this.db.prepare(`SELECT id,workspace_id AS workspaceId,issuer_id AS issuerId,email,role,
      scope_kind AS scopeKind,created_at AS createdAt,expires_at AS expiresAt,revoked_at AS revokedAt,consumed_at AS consumedAt
      FROM invitations WHERE token_hash=?`).get(digest(token)) as InvitationRow | undefined;
    if (!invitation || invitation.revokedAt !== null || invitation.consumedAt !== null || invitation.expiresAt <= now) {
      throw new Error('Invitation is invalid or expired');
    }
    this.assertOwner(invitation.issuerId, invitation.workspaceId);
    this.assertAssignableRole(invitation.role);
    this.validateScope(invitation.workspaceId, this.locations(invitation.id, invitation.workspaceId));
    return invitation;
  }

  private applyInvitation(invitation: InvitationRow, userId: string, now: number): void {
    const existing = this.db.prepare('SELECT status FROM memberships WHERE user_id=? AND workspace_id=?')
      .get(userId, invitation.workspaceId) as { status: 'active' | 'disabled' } | undefined;
    if (existing?.status === 'active') throw new Error('Account is already an active member of this workspace');
    this.db.prepare(`INSERT INTO memberships(user_id,workspace_id,status,created_at,updated_at) VALUES (?,?,'active',?,?)
      ON CONFLICT(user_id,workspace_id) DO UPDATE SET status='active',updated_at=excluded.updated_at`)
      .run(userId, invitation.workspaceId, now, now);
    this.db.prepare('DELETE FROM member_grants WHERE user_id=? AND workspace_id=?').run(userId, invitation.workspaceId);
    const grantId = randomUUID();
    this.db.prepare('INSERT INTO member_grants(id,user_id,workspace_id,role,scope_kind,created_at) VALUES (?,?,?,?,?,?)')
      .run(grantId, userId, invitation.workspaceId, invitation.role, invitation.scopeKind, now);
    const locationIds = this.locations(invitation.id, invitation.workspaceId);
    if (locationIds) {
      const insert = this.db.prepare('INSERT INTO grant_locations(grant_id,workspace_id,location_id) VALUES (?,?,?)');
      for (const locationId of locationIds) insert.run(grantId, invitation.workspaceId, locationId);
    }
    const consumed = this.db.prepare('UPDATE invitations SET consumed_at=?,accepted_user_id=? WHERE id=? AND consumed_at IS NULL AND revoked_at IS NULL')
      .run(now, userId, invitation.id);
    if (consumed.changes !== 1) throw new Error('Invitation is no longer available');
    const actor = this.db.prepare(`SELECT id,email,workspace_id AS workspaceId,'Workspace' AS workspaceName,role FROM users WHERE id=?`).get(userId) as unknown as User;
    this.audit({ ...actor, workspaceId: invitation.workspaceId }, 'invitation.accepted', invitation.id, 'succeeded');
  }

  private locations(invitationId: string, workspaceId: string): string[] | null {
    const scope = this.db.prepare('SELECT scope_kind AS scopeKind FROM invitations WHERE id=?').get(invitationId) as { scopeKind: string } | undefined;
    if (scope?.scopeKind === 'workspace') return null;
    return (this.db.prepare('SELECT location_id AS id FROM invitation_locations WHERE invitation_id=? AND workspace_id=? ORDER BY location_id')
      .all(invitationId, workspaceId) as unknown as { id: string }[]).map(row => row.id);
  }

  private validateEmail(value: string): string {
    if (typeof value !== 'string' || value !== value.trim() || value.length > 200 || !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value)) throw new Error('A valid email is required');
    return value.toLowerCase();
  }

  private assertAssignableRole(role: string): asserts role is AssignableRole {
    if (!['owner', 'manager', 'operations', 'finance', 'clerk', 'viewer', 'refund_approver'].includes(role)) throw new Error('Role is not assignable');
  }

  private validateScope(workspaceId: string, locationIds: string[] | null): string[] | null {
    if (locationIds === null) return null;
    if (!Array.isArray(locationIds) || !locationIds.length || locationIds.length > 1000) throw new Error('Location scope is invalid');
    const unique = [...new Set(locationIds)];
    const lookup = this.db.prepare('SELECT 1 FROM locations WHERE workspace_id=? AND id=? AND deleted_at IS NULL');
    if (unique.some(id => typeof id !== 'string' || !id || id.length > 200 || !lookup.get(workspaceId, id))) throw new Error('Location must be active and belong to the workspace');
    return unique.sort();
  }

  private insertLocations(invitationId: string, workspaceId: string, locationIds: string[] | null): void {
    if (!locationIds) return;
    const insert = this.db.prepare('INSERT INTO invitation_locations(invitation_id,workspace_id,location_id) VALUES (?,?,?)');
    for (const id of locationIds) insert.run(invitationId, workspaceId, id);
  }

  private assertOwner(userId: string, workspaceId: string): void {
    const owner = this.db.prepare(`SELECT 1 FROM memberships m JOIN member_grants g ON g.user_id=m.user_id AND g.workspace_id=m.workspace_id
      WHERE m.user_id=? AND m.workspace_id=? AND m.status='active' AND g.role='owner' AND g.scope_kind='workspace' LIMIT 1`).get(userId, workspaceId);
    if (!owner) throw new Error('Workspace owner role required');
  }

  private transaction<T>(operation: () => T): T {
    this.db.exec('BEGIN IMMEDIATE');
    try { const result = operation(); this.db.exec('COMMIT'); return result; }
    catch (error) { this.db.exec('ROLLBACK'); throw error; }
  }
}
