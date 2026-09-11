import type { DatabaseSync } from 'node:sqlite';
import type { User } from './types.js';
import { can, type Permission, type PermissionGrant } from './permissions.js';
import { RegistryError } from './devices/types.js';

export interface ResponsibilityInput {
  assigneeId: string | null;
  expectedRevision: number;
  requestKey: string;
  reason: string;
}
export interface ResponsibilityEvent extends ResponsibilityInput {
  previousAssigneeId: string | null;
  actorId: string;
  revision: number;
  createdAt: number;
}
export interface ResponsibilityView {
  revision: number;
  assigneeId: string | null;
  assigneeLabel: string | null;
  assigneeAvailable: boolean;
  updatedAt: number | null;
  updatedBy: string | null;
  history: ResponsibilityEvent[];
}
const eventColumns = 'previous_assignee_id AS previousAssigneeId,assignee_id AS assigneeId,actor_id AS actorId,request_key AS requestKey,expected_revision AS expectedRevision,revision,reason,created_at AS createdAt';
function fail(status: number, message: string): never { throw new RegistryError(status, message); }

export class OrderResponsibilityStore {
  constructor(
    private readonly db: DatabaseSync,
    private readonly authorize: (actor: User, permission: Permission, locationId?: string) => void,
    private readonly grants: (userId: string, workspaceId: string) => readonly PermissionGrant[],
  ) {}

  private order(actor: User, orderId: string, permission: Permission): string {
    const order = this.db.prepare('SELECT location_id FROM device_orders WHERE workspace_id=? AND order_id=?').get(actor.workspaceId, orderId);
    if (!order) fail(404, 'Order not found');
    const locationId = String(order.location_id);
    this.authorize(actor, permission, locationId);
    return locationId;
  }

  private eligible(userId: string, workspaceId: string, locationId: string): boolean {
    return can(this.grants(userId, workspaceId), 'order.read', { workspaceId, locationId });
  }

  private current(workspaceId: string, orderId: string, locationId: string): ResponsibilityView {
    const row = this.db.prepare('SELECT assignee_id AS assigneeId,revision,updated_at AS updatedAt,updated_by AS updatedBy FROM order_responsibility WHERE workspace_id=? AND order_id=?').get(workspaceId, orderId) as unknown as Pick<ResponsibilityView, 'assigneeId' | 'revision' | 'updatedAt' | 'updatedBy'> | undefined;
    const current = row ?? { assigneeId: null, revision: 0, updatedAt: null, updatedBy: null };
    const assigneeAvailable = current.assigneeId !== null && this.eligible(current.assigneeId, workspaceId, locationId);
    // A profile is resolved only through membership in this order's workspace.
    const member = assigneeAvailable ? this.db.prepare('SELECT u.email FROM users u JOIN memberships m ON m.user_id=u.id WHERE m.workspace_id=? AND u.id=?').get(workspaceId, current.assigneeId!) : undefined;
    const history = this.db.prepare(`SELECT ${eventColumns} FROM order_responsibility_events WHERE workspace_id=? AND order_id=? ORDER BY revision DESC LIMIT 100`).all(workspaceId, orderId) as unknown as ResponsibilityEvent[];
    return { ...current, assigneeLabel: member ? String(member.email) : null, assigneeAvailable, history };
  }

  view(actor: User, orderId: string): ResponsibilityView {
    return this.transaction(() => this.current(actor.workspaceId, orderId, this.order(actor, orderId, 'order.read')), false);
  }

  /** Historical actors remain identifiable after access is revoked; foreign profiles are never resolved. */
  actorLabels(actor: User, orderId: string, ids: readonly string[]): Record<string,string> {
    return this.transaction(() => {
      this.order(actor, orderId, 'order.read');
      const lookup = this.db.prepare('SELECT u.email FROM users u JOIN memberships m ON m.user_id=u.id WHERE m.workspace_id=? AND u.id=?');
      return Object.fromEntries([...new Set(ids)].flatMap(id => {
        const member = lookup.get(actor.workspaceId, id);
        return member ? [[id, String(member.email)]] : [];
      }));
    }, false);
  }

  candidates(actor: User, orderId: string): { id: string; label: string }[] {
    return this.transaction(() => {
      const locationId = this.order(actor, orderId, 'order.manage');
      const members = this.db.prepare("SELECT u.id,u.email AS label FROM memberships m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? AND m.status='active' ORDER BY u.email,u.id").all(actor.workspaceId) as unknown as { id: string; label: string }[];
      return members.filter(member => this.eligible(member.id, actor.workspaceId, locationId));
    }, false);
  }

  assign(actor: User, orderId: string, input: ResponsibilityInput): ResponsibilityView {
    return this.transaction(() => {
      // Authorization must be fresh even for an exact replay of an accepted request.
      const locationId = this.order(actor, orderId, 'order.manage');
      if (!input || (input.assigneeId !== null && (typeof input.assigneeId !== 'string' || !input.assigneeId || input.assigneeId.length > 200))) fail(422, 'Choose an eligible member or unassigned');
      if (!Number.isSafeInteger(input.expectedRevision) || input.expectedRevision < 0) fail(422, 'Invalid responsibility revision');
      if (typeof input.requestKey !== 'string' || !/^[a-f0-9-]{36}$/i.test(input.requestKey)) fail(422, 'Invalid responsibility request key');
      if (typeof input.reason !== 'string' || !input.reason.trim() || input.reason.trim().length > 500) fail(422, 'A reason is required (maximum 500 characters)');
      const reason = input.reason.trim();
      const previous = this.db.prepare(`SELECT ${eventColumns} FROM order_responsibility_events WHERE workspace_id=? AND order_id=? AND request_key=?`).get(actor.workspaceId, orderId, input.requestKey) as unknown as ResponsibilityEvent | undefined;
      if (previous) {
        if (previous.actorId !== actor.id || previous.assigneeId !== input.assigneeId || previous.expectedRevision !== input.expectedRevision || previous.reason !== reason) fail(409, 'Conflicting responsibility request');
        return this.current(actor.workspaceId, orderId, locationId);
      }
      const current = this.current(actor.workspaceId, orderId, locationId);
      if (current.revision !== input.expectedRevision) fail(409, 'Responsibility changed. Reload and try again');
      if (input.assigneeId !== null && !this.eligible(input.assigneeId, actor.workspaceId, locationId)) fail(422, 'Choose an active member with order access at this location');
      const revision = current.revision + 1, now = Date.now();
      this.db.prepare('INSERT INTO order_responsibility(workspace_id,order_id,assignee_id,revision,updated_at,updated_by) VALUES (?,?,?,?,?,?) ON CONFLICT(workspace_id,order_id) DO UPDATE SET assignee_id=excluded.assignee_id,revision=excluded.revision,updated_at=excluded.updated_at,updated_by=excluded.updated_by').run(actor.workspaceId, orderId, input.assigneeId, revision, now, actor.id);
      this.db.prepare('INSERT INTO order_responsibility_events(workspace_id,order_id,request_key,expected_revision,revision,previous_assignee_id,assignee_id,actor_id,reason,created_at) VALUES (?,?,?,?,?,?,?,?,?,?)').run(actor.workspaceId, orderId, input.requestKey, input.expectedRevision, revision, current.assigneeId, input.assigneeId, actor.id, reason, now);
      return this.current(actor.workspaceId, orderId, locationId);
    });
  }

  private transaction<T>(operation: () => T, write = true): T {
    this.db.exec(write ? 'BEGIN IMMEDIATE' : 'BEGIN');
    try { const result = operation(); this.db.exec('COMMIT'); return result; }
    catch (error) { this.db.exec('ROLLBACK'); throw error; }
  }
}
