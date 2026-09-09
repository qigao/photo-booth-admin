import { OrderStore } from './orders.js';
import { AnalyticsStore } from './devices/analytics.js';
import { randomUUID, createHash, randomBytes } from 'node:crypto';
import type { Booking, BookingInput, AuditEntry, Role, Session, User, UserCredential, Workspace } from './types.js';
import { openDatabase } from './database.js';
import { parseBooking, parseLegacyBookings } from './booking-validation.js';
import { TelemetryStore } from './devices/telemetry.js';
import { DeviceRegistry } from './devices/store.js';

const userColumns = `u.id, u.email, u.workspace_id AS workspaceId, w.name AS workspaceName, u.role`;
const digest = (value: string) => createHash('sha256').update(value).digest('hex');

export class PlatformStore {
  private readonly db;
  readonly devices: DeviceRegistry;
  readonly telemetry: TelemetryStore;
  readonly analytics: AnalyticsStore;
  readonly orders: OrderStore;
  constructor(file: string) {
    this.db = openDatabase(file);
    this.analytics = new AnalyticsStore(this.db);
    this.orders = new OrderStore(this.db, this.analytics, (actor, action, target, outcome) => this.recordAudit(actor, action, target, outcome));
    this.telemetry = new TelemetryStore(this.db, (actor, action, target, outcome) => this.recordAudit(actor, action, target, outcome), this.analytics, this.orders);
    this.devices = new DeviceRegistry(this.db, (actor, action, target, outcome) => this.recordAudit(actor, action, target, outcome));
  }
  close(): void { this.db.close(); }

  private transaction<T>(operation: () => T): T {
    this.db.exec('BEGIN IMMEDIATE');
    try { const result = operation(); this.db.exec('COMMIT'); return result; }
    catch (error) { this.db.exec('ROLLBACK'); throw error; }
  }

  createWorkspace(name: string): Workspace {
    if (!name.trim() || name.length > 100) throw new Error('Workspace name must contain 1–100 characters');
    const existing = this.db.prepare('SELECT id,name FROM workspaces WHERE name=?').get(name.trim());
    if (existing) return existing as unknown as Workspace;
    const workspace = { id: randomUUID(), name: name.trim() };
    this.db.prepare('INSERT INTO workspaces(id,name) VALUES (?,?)').run(workspace.id, workspace.name);
    return workspace;
  }

  createUser(input: { email: string; passwordHash: string; workspaceId: string; role: Role }): User {
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(input.email) || input.email.length > 200) throw new Error('Invalid email');
    return this.transaction(() => {
      const id = randomUUID();
      this.db.prepare('INSERT INTO users(id,email,password_hash,workspace_id,role) VALUES (?,?,?,?,?)')
        .run(id, input.email.toLowerCase(), input.passwordHash, input.workspaceId, input.role);
      const user = this.user(id)!;
      this.recordAudit({ ...user, id: 'system:cli' }, 'user.created', user.id, 'succeeded');
      return user;
    });
  }

  user(id: string): User | null {
    return this.db.prepare(`SELECT ${userColumns} FROM users u JOIN workspaces w ON w.id=u.workspace_id WHERE u.id=?`).get(id) as unknown as User ?? null;
  }

  credential(email: string): UserCredential | null {
    return this.db.prepare(`SELECT ${userColumns}, u.password_hash AS passwordHash FROM users u JOIN workspaces w ON w.id=u.workspace_id WHERE u.email=?`)
      .get(email.toLowerCase()) as unknown as UserCredential ?? null;
  }

  bookings(workspaceId: string): Booking[] {
    return this.db.prepare(`SELECT id,name,email,date,booth,amount_cents / 100.0 AS amount,status FROM bookings WHERE workspace_id=? ORDER BY created_at DESC,rowid DESC`)
      .all(workspaceId) as unknown as Booking[];
  }

  private insertBooking(workspaceId: string, booking: Booking): void {
    this.db.prepare('INSERT INTO bookings(workspace_id,id,name,email,date,booth,amount_cents,status,created_at) VALUES (?,?,?,?,?,?,?,?,?)')
      .run(workspaceId, booking.id, booking.name, booking.email, booking.date, booking.booth, Math.round(booking.amount * 100), booking.status, Date.now());
  }

  addBooking(actor: User, input: BookingInput): Booking {
    if (actor.role !== 'admin') throw new Error('Administrator role required');
    const valid = parseBooking({ ...input });
    if (!valid) throw new Error('Invalid booking');
    return this.transaction(() => {
      const booking: Booking = { ...valid, id: randomUUID(), status: 'Pending' };
      this.insertBooking(actor.workspaceId, booking);
      this.recordAudit(actor, 'booking.created', booking.id, 'succeeded');
      return booking;
    });
  }

  importBookings(actor: User, value: unknown): number {
    if (actor.role !== 'admin') throw new Error('Administrator role required');
    const bookings = parseLegacyBookings(value);
    const hash = digest(JSON.stringify(bookings));
    return this.transaction(() => {
      if (this.db.prepare('SELECT 1 FROM imports WHERE workspace_id=? AND digest=?').get(actor.workspaceId, hash)) return 0;
      // Legacy JSON stores newest first; SQLite reads newest insertions first.
      for (const booking of [...bookings].reverse()) this.insertBooking(actor.workspaceId, booking);
      this.db.prepare('INSERT INTO imports(workspace_id,digest,imported_at) VALUES (?,?,?)').run(actor.workspaceId, hash, Date.now());
      this.recordAudit(actor, 'bookings.imported', `${bookings.length} legacy records`, 'succeeded');
      return bookings.length;
    });
  }

  recordAudit(actor: User, action: string, target: string, outcome: string): void {
    this.db.prepare('INSERT INTO audit(workspace_id,actor_id,action,target,outcome,created_at) VALUES (?,?,?,?,?,?)')
      .run(actor.workspaceId, actor.id, action, target, outcome, Date.now());
  }

  audit(workspaceId: string): AuditEntry[] {
    return this.db.prepare('SELECT id,actor_id AS actorId,action,target,outcome,created_at AS createdAt FROM audit WHERE workspace_id=? ORDER BY id DESC LIMIT 200')
      .all(workspaceId) as unknown as AuditEntry[];
  }

  createSession(userId: string | null, now = Date.now()): { token: string; csrf: string; expiresAt: number } {
    this.db.prepare('DELETE FROM sessions WHERE expires_at<=?').run(now);
    const count = Number(this.db.prepare('SELECT COUNT(*) AS count FROM sessions').get()?.count);
    if (count >= 10000) throw new Error('Session capacity reached');
    const token = randomBytes(32).toString('hex');
    const csrf = randomBytes(32).toString('hex');
    const expiresAt = now + (userId ? 8 * 60 * 60 * 1000 : 20 * 60 * 1000);
    this.db.prepare('INSERT INTO sessions(token_hash,user_id,csrf,expires_at) VALUES (?,?,?,?)').run(digest(token), userId, csrf, expiresAt);
    return { token, csrf, expiresAt };
  }

  session(token: string, now = Date.now()): Session | null {
    if (!/^[a-f0-9]{64}$/.test(token)) return null;
    const row = this.db.prepare('SELECT token_hash AS tokenHash,user_id AS userId,csrf,expires_at AS expiresAt FROM sessions WHERE token_hash=? AND expires_at>?')
      .get(digest(token), now) as unknown as { tokenHash: string; userId: string | null; csrf: string; expiresAt: number } | undefined;
    if (!row) return null;
    const user = row.userId ? this.user(row.userId) : null;
    if (row.userId && !user) return null;
    return { tokenHash: row.tokenHash, csrf: row.csrf, expiresAt: row.expiresAt, user };
  }

  revokeSession(token: string): void { this.db.prepare('DELETE FROM sessions WHERE token_hash=?').run(digest(token)); }

  consumeLimit(key: string, limit: number, windowMs: number, now = Date.now()): boolean {
    this.db.prepare('DELETE FROM rate_limits WHERE expires_at<=?').run(now);
    const hash = digest(key);
    this.db.prepare(`INSERT INTO rate_limits(key,attempts,expires_at) VALUES (?,1,?) ON CONFLICT(key) DO UPDATE SET attempts=attempts+1`)
      .run(hash, now + windowMs);
    return Number(this.db.prepare('SELECT attempts FROM rate_limits WHERE key=?').get(hash)?.attempts) <= limit;
  }
}
