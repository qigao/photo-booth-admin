import { randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import { RegistryError } from './devices/types.js';
import type { User, Workspace } from './types.js';

type Audit = (actor: User, action: string, target: string, outcome: string) => void;
export interface PlatformRoleRow { id: string; email: string; platformAdmin: boolean; }
export interface PlatformWorkspace extends Workspace { ownerEmails: string[]; }

export class PlatformAdminStore {
  constructor(private readonly db: DatabaseSync, private readonly audit: Audit) {}

  private transaction<T>(operation: () => T): T {
    this.db.exec('BEGIN IMMEDIATE');
    try { const result = operation(); this.db.exec('COMMIT'); return result; }
    catch (error) { this.db.exec('ROLLBACK'); throw error; }
  }

  private requireAdmin(actor: User): void {
    if (!this.isAdmin(actor.id)) throw new RegistryError(403, 'Platform administrator role required');
  }

  isAdmin(userId: string): boolean {
    return !!this.db.prepare("SELECT 1 FROM platform_roles WHERE user_id=? AND role='platform_admin'").get(userId);
  }

  provision(userId: string, role: 'platform_admin' | null): void {
    this.transaction(() => {
      const user = this.db.prepare('SELECT id,email,workspace_id AS workspaceId FROM users WHERE id=?').get(userId) as
        { id: string; email: string; workspaceId: string } | undefined;
      if (!user) throw new Error('Existing account required');
      if (role === 'platform_admin') {
        this.db.prepare("INSERT OR IGNORE INTO platform_roles(user_id,role) VALUES (?,'platform_admin')").run(userId);
      } else {
        const assigned = Number(this.db.prepare("SELECT COUNT(*) AS count FROM platform_roles WHERE role='platform_admin'").get()?.count);
        if (this.isAdmin(userId) && assigned <= 1) throw new Error('Cannot remove the last platform administrator');
        this.db.prepare("DELETE FROM platform_roles WHERE user_id=? AND role='platform_admin'").run(userId);
      }
      this.audit({ ...user, workspaceName: '', role: 'viewer', id: 'system:cli' }, 'platform.role.provisioned', userId, role ?? 'removed');
    });
  }

  listRoles(actor: User): PlatformRoleRow[] {
    this.requireAdmin(actor);
    return this.db.prepare(`SELECT u.id,u.email,CASE WHEN p.user_id IS NULL THEN 0 ELSE 1 END AS platformAdmin
      FROM users u LEFT JOIN platform_roles p ON p.user_id=u.id AND p.role='platform_admin' ORDER BY u.email`)
      .all().map(row => ({ id: String(row.id), email: String(row.email), platformAdmin: Boolean(row.platformAdmin) }));
  }

  setRole(actor: User, targetId: string, enabled: boolean): void {
    this.transaction(() => {
      this.requireAdmin(actor);
      if (actor.id === targetId && !enabled) throw new Error('You cannot remove your own platform role');
      if (!this.db.prepare('SELECT 1 FROM users WHERE id=?').get(targetId)) throw new Error('Account not found');
      if (enabled) this.db.prepare("INSERT OR IGNORE INTO platform_roles(user_id,role) VALUES (?,'platform_admin')").run(targetId);
      else {
        const assigned = Number(this.db.prepare("SELECT COUNT(*) AS count FROM platform_roles WHERE role='platform_admin'").get()?.count);
        if (this.isAdmin(targetId) && assigned <= 1) throw new Error('Cannot remove the last platform administrator');
        this.db.prepare("DELETE FROM platform_roles WHERE user_id=? AND role='platform_admin'").run(targetId);
      }
      this.audit(actor, 'platform.role.updated', targetId, enabled ? 'enabled' : 'disabled');
    });
  }

  workspaces(actor: User): PlatformWorkspace[] {
    this.requireAdmin(actor);
    const workspaces = this.db.prepare('SELECT id,name FROM workspaces ORDER BY name').all() as unknown as Workspace[];
    const owners = this.db.prepare(`SELECT m.workspace_id AS workspaceId,u.email FROM memberships m
      JOIN member_grants g ON g.user_id=m.user_id AND g.workspace_id=m.workspace_id
      JOIN users u ON u.id=m.user_id
      WHERE m.status='active' AND g.role='owner' AND g.scope_kind='workspace' ORDER BY u.email`).all() as
      unknown as { workspaceId: string; email: string }[];
    return workspaces.map(workspace => ({ ...workspace, ownerEmails: owners.filter(row => row.workspaceId === workspace.id).map(row => row.email) }));
  }

  createWorkspace(actor: User, name: string, ownerEmail: string, passwordHash: string): Workspace {
    const normalizedName = name.trim();
    if (!normalizedName || normalizedName.length > 100) throw new Error('Dealer name must contain 1–100 characters');
    const email = ownerEmail.trim().toLowerCase();
    if (email.length > 200 || !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) throw new Error('Enter a valid owner email address');
    if (!/^scrypt:[a-f0-9]{32}:[a-f0-9]{128}$/.test(passwordHash)) throw new Error('A valid initial password is required');
    return this.transaction(() => {
      this.requireAdmin(actor);
      if (this.db.prepare('SELECT 1 FROM users WHERE email=? COLLATE NOCASE').get(email)) throw new Error('An account with this email already exists. Use a new owner email address');
      const owner = { id: randomUUID() };
      const workspace = { id: randomUUID(), name: normalizedName };
      const now = Date.now();
      this.db.prepare('INSERT INTO workspaces(id,name) VALUES (?,?)').run(workspace.id, workspace.name);
      this.db.prepare('INSERT INTO users(id,email,password_hash,workspace_id,role,must_change_password) VALUES (?,?,?,?,?,1)')
        .run(owner.id, email, passwordHash, workspace.id, 'admin');
      this.db.prepare('INSERT INTO memberships(user_id,workspace_id,status,created_at,updated_at) VALUES (?,?,?,?,?)')
        .run(owner.id, workspace.id, 'active', now, now);
      this.db.prepare("INSERT INTO member_grants(id,user_id,workspace_id,role,scope_kind,created_at) VALUES (?,?,?,?,?,?)")
        .run(randomUUID(), owner.id, workspace.id, 'owner', 'workspace', now);
      this.audit({ ...actor, workspaceId: workspace.id, workspaceName: workspace.name }, 'platform.workspace.created', workspace.id, 'succeeded');
      return workspace;
    });
  }
}
