import { CustomerIdentityStore } from './customer-identity.js';
import { CustomerPrintStore } from './customer-print.js';
import {queryAudit} from './audit-query.js';
import { PrintJobStore } from './print-jobs.js';
import { OrderResponsibilityStore } from './order-responsibility.js';
import { DealerHomeStore } from './dealer-home.js';
import { ServiceCenterStore } from './service-center.js';
import { PhotoDeliveryStore } from './photo-delivery.js';
import { ConfigurationStore } from './configuration.js';
import { SuppliesStore } from './supplies.js';
import { DeviceLifecycleStore } from './device-lifecycle.js';
import { OperationsStore } from './operations.js';
import { SettlementStore } from './settlements.js';
import { OrderWorkflowStore } from './order-workflows.js';
import { OrderStore } from './orders.js';
import { MembershipStore } from './memberships.js';
import { InvitationStore } from './invitations.js';
import { PlatformAdminStore } from './platform-admin.js';
import { can, allowedLocations, type Permission, type Role as MemberRole } from './permissions.js';
import { RegistryError } from './devices/types.js';
import { AnalyticsStore } from './devices/analytics.js';
import { randomUUID, createHash, randomBytes } from 'node:crypto';
import type { Booking, BookingInput, AuditEntry, Role, Session, User, UserCredential, Workspace } from './types.js';
import { openDatabase } from './database.js';
import { parseBooking, parseLegacyBookings } from './booking-validation.js';
import { TelemetryStore } from './devices/telemetry.js';
import { DeviceRegistry } from './devices/store.js';

const userColumns = `u.id, u.email, u.workspace_id AS workspaceId, w.name AS workspaceName, u.role, u.must_change_password AS mustChangePassword`;
const digest = (value: string) => createHash('sha256').update(value).digest('hex');

export class PlatformStore {
  private readonly db;
  readonly devices: DeviceRegistry;
  readonly telemetry: TelemetryStore;
  readonly analytics: AnalyticsStore;
  readonly orders: OrderStore;
  readonly workflows: OrderWorkflowStore;
  readonly printJobs: PrintJobStore;
  readonly customerPrint: CustomerPrintStore;
  readonly customerIdentity: CustomerIdentityStore;
  readonly orderResponsibility: OrderResponsibilityStore;
  readonly settlements: SettlementStore;
  readonly operations: OperationsStore;
  readonly lifecycle: DeviceLifecycleStore;
  readonly dealerHome: DealerHomeStore;
  readonly serviceCenter: ServiceCenterStore;
  readonly photoDelivery: PhotoDeliveryStore;
  readonly configuration: ConfigurationStore;
  readonly supplies: SuppliesStore;
  readonly memberships: MembershipStore;
  readonly invitations: InvitationStore;
  readonly platform: PlatformAdminStore;
  constructor(file: string) {
    this.db = openDatabase(file);
    this.memberships = new MembershipStore(this.db, (actor, action, target, outcome) => this.recordAudit(actor, action, target, outcome));
    this.orderResponsibility = new OrderResponsibilityStore(this.db, (actor, permission, locationId) => this.authorize(actor, permission, locationId), (userId, workspaceId) => this.memberships.grants(userId, workspaceId));
    this.invitations = new InvitationStore(this.db, (actor, action, target, outcome) => this.recordAudit(actor, action, target, outcome));
    this.platform = new PlatformAdminStore(this.db, (actor, action, target, outcome) => this.recordAudit(actor, action, target, outcome));
    this.analytics = new AnalyticsStore(this.db);
    this.supplies = new SuppliesStore(this.db,(actor,permission,locationId)=>this.authorize(actor,permission,locationId),(actor,action,target,outcome)=>this.recordAudit(actor,action,target,outcome));
    this.operations = new OperationsStore(this.db, (actor, permission, locationId) => this.authorize(actor, permission, locationId), (actor, action, target, outcome) => this.recordAudit(actor, action, target, outcome));
    this.settlements = new SettlementStore(this.db, (actor, permission, locationId) => this.authorize(actor, permission, locationId), (actor, action, target, outcome) => this.recordAudit(actor, action, target, outcome));
    this.configuration = new ConfigurationStore(this.db,(actor,permission,locationId)=>this.authorize(actor,permission,locationId),(actor,action,target,outcome)=>this.recordAudit(actor,action,target,outcome));
    this.orders = new OrderStore(this.db, this.analytics, (actor, action, target, outcome) => this.recordAudit(actor, action, target, outcome), (actor, permission, locationId) => this.authorize(actor, permission, locationId),this.configuration);
    this.photoDelivery=new PhotoDeliveryStore(this.db,this.orders,(actor,permission,locationId)=>this.authorize(actor,permission,locationId),(actor,action,target,outcome)=>this.recordAudit(actor,action,target,outcome));
    this.printJobs = new PrintJobStore(this.db,(actor,permission,locationId)=>this.authorize(actor,permission,locationId),(actor,action,target,outcome)=>this.recordAudit(actor,action,target,outcome),id=>this.user(id));
    this.workflows = new OrderWorkflowStore(this.db, (actor, permission, locationId) => this.authorize(actor, permission, locationId), (actor, action, target, outcome) => this.recordAudit(actor, action, target, outcome),this.printJobs);
    this.customerIdentity = new CustomerIdentityStore(this.db);
    this.customerPrint = new CustomerPrintStore(this.db,{identities:this.customerIdentity,orders:this.orders,workflows:this.workflows,printJobs:this.printJobs,user:id=>this.user(id),authorize:(actor,permission,locationId)=>this.authorize(actor,permission,locationId),audit:(actor,action,target,outcome)=>this.recordAudit(actor,action,target,outcome)});
    this.telemetry = new TelemetryStore(this.db, (actor, action, target, outcome) => this.recordAudit(actor, action, target, outcome), this.analytics, this.orders, (actor, permission, locationId) => this.authorize(actor, permission, locationId), this.workflows, this.supplies, this.configuration,this.printJobs,this.customerPrint);
    this.devices = new DeviceRegistry(this.db, (actor, action, target, outcome) => this.recordAudit(actor, action, target, outcome), (actor, permission, locationId) => this.authorize(actor, permission, locationId));
    this.lifecycle = new DeviceLifecycleStore(this.db,(actor,permission,locationId)=>this.authorize(actor,permission,locationId),(actor,action,target,outcome)=>this.recordAudit(actor,action,target,outcome),id=>this.platform.isAdmin(id),(id,from,to)=>{this.devices.emit('credential',id);this.devices.emit('change',from);if(to!==from)this.devices.emit('change',to);});
    this.dealerHome=new DealerHomeStore(this.db,{scope:(actor,permission)=>this.scope(actor,permission),authorize:(actor,permission,locationId)=>this.authorize(actor,permission,locationId),operations:this.operations,workflows:this.workflows,settlements:this.settlements});
    this.serviceCenter=new ServiceCenterStore(this.db,{scope:(actor,permission)=>this.scope(actor,permission),authorize:(actor,permission,locationId)=>this.authorize(actor,permission,locationId),audit:(actor,action,target,outcome)=>this.recordAudit(actor,action,target,outcome),supplies:this.supplies,operations:this.operations});
  }
  close(): void { this.db.close(); }
  databaseHealth(): 'healthy' { this.db.prepare('SELECT MAX(version) FROM schema_migrations').get(); return 'healthy'; }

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
      this.memberships.ensureLegacyUser(id);
      const user = this.user(id)!;
      this.recordAudit({ ...user, id: 'system:cli' }, 'user.created', user.id, 'succeeded');
      return user;
    });
  }

  createMember(actor: User, input: { email: string; passwordHash: string; role: Exclude<MemberRole, 'legacy_viewer'>; locationIds: string[] | null }): User {
    if(!/^scrypt:[a-f0-9]{32}:[a-f0-9]{128}$/.test(input.passwordHash))throw new Error('A valid initial password is required');
    const email=input.email.trim().toLowerCase();
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)||email.length>200) throw new Error('Invalid email');
    return this.transaction(()=>{
      this.authorize(actor,'member.manage');
      if(this.db.prepare('SELECT 1 FROM users WHERE lower(email)=?').get(email))throw new Error('Email already belongs to an account');
      if(!['owner','manager','operations','finance','clerk','viewer','refund_approver'].includes(input.role))throw new Error('Role is not assignable');
      if(input.role==='owner'&&input.locationIds!==null)throw new Error('Owner requires all locations');
      const locations=input.locationIds===null?null:[...new Set(input.locationIds)];
      if(locations&&(!locations.length||locations.length>1000||locations.some(id=>typeof id!=='string'||!this.db.prepare('SELECT 1 FROM locations WHERE workspace_id=? AND id=? AND deleted_at IS NULL').get(actor.workspaceId,id))))throw new Error('Choose active locations in this workspace');
      const id=randomUUID(),grantId=randomUUID(),now=Date.now();
      this.db.prepare("INSERT INTO users(id,email,password_hash,workspace_id,role,must_change_password) VALUES (?,?,?,?,'viewer',1)").run(id,email,input.passwordHash,actor.workspaceId);
      this.db.prepare("INSERT INTO memberships(user_id,workspace_id,status,created_at,updated_at) VALUES (?,?,'active',?,?)").run(id,actor.workspaceId,now,now);
      this.db.prepare('INSERT INTO member_grants(id,user_id,workspace_id,role,scope_kind,created_at) VALUES (?,?,?,?,?,?)').run(grantId,id,actor.workspaceId,input.role,locations===null?'workspace':'locations',now);
      for(const location of locations??[])this.db.prepare('INSERT INTO grant_locations(grant_id,workspace_id,location_id) VALUES (?,?,?)').run(grantId,actor.workspaceId,location);
      this.recordAudit(actor,'member.created',id,'succeeded');return this.user(id)!;
    });
  }

  changePassword(sessionToken: string, expectedHash: string, passwordHash: string): void {
    if(!/^scrypt:[a-f0-9]{32}:[a-f0-9]{128}$/.test(passwordHash))throw new Error('A valid password hash is required');
    this.transaction(()=>{
      const session=this.session(sessionToken);if(!session?.user)throw new Error('Session expired');
      const result=this.db.prepare('UPDATE users SET password_hash=?,must_change_password=0 WHERE id=? AND password_hash=?').run(passwordHash,session.user.id,expectedHash);
      if(!result.changes)throw new Error('Password changed. Reload and try again');
      this.db.prepare('DELETE FROM sessions WHERE user_id=? AND token_hash<>?').run(session.user.id,digest(sessionToken));
      this.recordAudit(session.user,'auth.password_changed',session.user.id,'succeeded');
    });
  }

  user(id: string): User | null {
    return this.db.prepare(`SELECT ${userColumns} FROM users u JOIN workspaces w ON w.id=u.workspace_id WHERE u.id=?`).get(id) as unknown as User ?? null;
  }

  can(actor: User, permission: Permission, locationId?: string): boolean {
    return can(this.memberships.grants(actor.id, actor.workspaceId), permission, { workspaceId: actor.workspaceId, locationId });
  }

  scope(actor: User, permission: Permission): readonly string[] | null {
    return allowedLocations(this.memberships.grants(actor.id, actor.workspaceId), permission, actor.workspaceId);
  }

  authorize(actor: User, permission: Permission, locationId?: string): void {
    if (!this.can(actor, permission, locationId)) throw new RegistryError(403, 'Permission required');
  }

  switchWorkspace(token: string, workspaceId: string): void {
    const session = this.session(token);
    if (!session?.user || !this.memberships.grants(session.user.id, workspaceId).length) throw new RegistryError(403, 'Workspace unavailable');
    this.db.prepare('UPDATE sessions SET active_workspace_id=? WHERE token_hash=?').run(workspaceId, digest(token));
  }

  memberDirectory(actor: User) {
    this.authorize(actor, 'member.manage');
    const rows=this.db.prepare('SELECT u.id,u.email,m.status FROM memberships m JOIN users u ON u.id=m.user_id WHERE m.workspace_id=? ORDER BY u.email').all(actor.workspaceId) as unknown as {id:string;email:string;status:string}[];
    return rows.map(row=>({...row,grants:this.memberships.grants(row.id,actor.workspaceId)}));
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
  queryAudit(actor:User,input:Record<string,unknown>,limit=100){
    return this.transaction(()=>{this.authorize(actor,'audit.read');return queryAudit(this.db,actor.workspaceId,input,limit);});
  }

  createVerifiedSession(userId: string, verifiedHash: string): { token: string; csrf: string; expiresAt: number } | null {
    return this.transaction(()=>{
      const credential=this.db.prepare('SELECT password_hash FROM users WHERE id=?').get(userId);
      if(credential?.password_hash!==verifiedHash)return null;
      return this.createSession(userId);
    });
  }

  createSession(userId: string | null, now = Date.now()): { token: string; csrf: string; expiresAt: number } {
    this.db.prepare('DELETE FROM sessions WHERE expires_at<=?').run(now);
    const count = Number(this.db.prepare('SELECT COUNT(*) AS count FROM sessions').get()?.count);
    if (count >= 10000) throw new Error('Session capacity reached');
    const token = randomBytes(32).toString('hex');
    const csrf = randomBytes(32).toString('hex');
    const expiresAt = now + (userId ? 8 * 60 * 60 * 1000 : 20 * 60 * 1000);
    const home=userId?this.user(userId)?.workspaceId:undefined;
    const memberships=userId?this.memberships.memberships(userId).filter(m=>m.status==='active' && m.grants.length):[];
    const workspaceId=memberships.find(m=>m.workspaceId===home)?.workspaceId ?? memberships[0]?.workspaceId ?? null;
    this.db.prepare('INSERT INTO sessions(token_hash,user_id,csrf,expires_at,active_workspace_id) VALUES (?,?,?,?,?)').run(digest(token), userId, csrf, expiresAt, workspaceId);
    return { token, csrf, expiresAt };
  }

  session(token: string, now = Date.now()): Session | null {
    if (!/^[a-f0-9]{64}$/.test(token)) return null;
    const row = this.db.prepare('SELECT token_hash AS tokenHash,user_id AS userId,csrf,expires_at AS expiresAt,active_workspace_id AS workspaceId FROM sessions WHERE token_hash=? AND expires_at>?')
      .get(digest(token), now) as unknown as { tokenHash: string; userId: string | null; csrf: string; expiresAt: number; workspaceId: string | null } | undefined;
    if (!row) return null;
    let user = row.userId ? this.user(row.userId) : null;
    if (row.userId && !user) return null;
    if (user) {
      const workspaceId = row.workspaceId ?? user.workspaceId;
      const grants = this.memberships.grants(user.id, workspaceId);
      if (!grants.length && !this.platform.isAdmin(user.id)) return null;
      const workspace = this.db.prepare('SELECT name FROM workspaces WHERE id=?').get(workspaceId);
      if (!workspace) return null;
      user = { ...user, workspaceId, workspaceName: String(workspace.name), role: grants.some(g => g.role === 'owner' && g.scope.locationIds === null) ? 'admin' : 'viewer' };
    }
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
