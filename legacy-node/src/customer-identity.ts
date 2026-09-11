import { createHash, randomBytes, randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import { RegistryError } from './devices/types.js';

type Provider = 'wechat' | 'alipay';
export type CustomerSession = { id: string; csrf: string; expiresAt: number; provider: Provider | null };
type Link = { id: string; initiator_id: string; other_id: string | null; status: 'pending' | 'joined' | 'confirmed' | 'cancelled'; expires_at: number };
const token = () => randomBytes(32).toString('base64url');
const hash = (value: unknown) => typeof value === 'string' && /^[A-Za-z0-9_-]{43}$/.test(value) ? createHash('sha256').update(value).digest('hex') : '';
const unavailable = () => new RegistryError(404, 'Account link is unavailable');

export class CustomerIdentityStore {
  constructor(private readonly db: DatabaseSync) {}
  private tx<T>(fn: () => T): T {
    if (this.db.isTransaction) return fn();
    this.db.exec('BEGIN IMMEDIATE');
    try { const result = fn(); this.db.exec('COMMIT'); return result; }
    catch (error) { this.db.exec('ROLLBACK'); throw error; }
  }
  private account() {
    const id = randomUUID();
    this.db.prepare('INSERT INTO customer_accounts(id,created_at) VALUES (?,?)').run(id, Date.now());
    return id;
  }
  private issue(id: string, provider: Provider | null) {
    if (Number(this.db.prepare('SELECT COUNT(*) AS n FROM customer_sessions WHERE revoked_at IS NULL AND expires_at>?').get(Date.now())!.n) >= 10000) throw new RegistryError(429, 'Customer session capacity reached');
    const value = token(), csrf = token(), expiresAt = Date.now() + 7 * 86400000;
    this.db.prepare('INSERT INTO customer_sessions(id,customer_id,provider,token_hash,csrf,expires_at) VALUES (?,?,?,?,?,?)').run(randomUUID(), id, provider, hash(value), csrf, expiresAt);
    return { token: value, id, csrf, expiresAt, provider };
  }
  createBrowserSession() { return this.tx(() => this.issue(this.account(), null)); }
  login(identity: { provider: Provider; appId: string; subject: string }) {
    if (!['wechat', 'alipay'].includes(identity.provider) || typeof identity.appId !== 'string' || !identity.appId.trim() || identity.appId.length > 256 || typeof identity.subject !== 'string' || !identity.subject.trim() || identity.subject.length > 512) throw new RegistryError(422, 'Invalid verified identity');
    return this.tx(() => {
      const row = this.db.prepare('SELECT customer_id FROM customer_platform_identities WHERE provider=? AND app_id=? AND subject=?').get(identity.provider, identity.appId, identity.subject);
      const id = row ? String(row.customer_id) : this.account();
      if (!row) this.db.prepare('INSERT INTO customer_platform_identities(provider,app_id,subject,customer_id) VALUES (?,?,?,?)').run(identity.provider, identity.appId, identity.subject, id);
      if (!this.db.prepare('SELECT 1 FROM customer_accounts WHERE id=? AND merged_into IS NULL').get(id)) throw new RegistryError(409, 'Customer account is unavailable');
      return { ...this.issue(id, identity.provider), provider: identity.provider };
    });
  }
  session(value: unknown): CustomerSession | null {
    return this.db.prepare('SELECT a.id,s.csrf,s.expires_at AS expiresAt,s.provider FROM customer_sessions s JOIN customer_accounts a ON a.id=s.customer_id WHERE s.token_hash=? AND s.revoked_at IS NULL AND s.expires_at>? AND a.merged_into IS NULL').get(hash(value), Date.now()) as CustomerSession | undefined ?? null;
  }
  revoke(value: unknown) { this.db.prepare('UPDATE customer_sessions SET revoked_at=? WHERE token_hash=? AND revoked_at IS NULL').run(Date.now(), hash(value)); }
  assertCustomer(id: string) {
    if (!this.db.prepare('SELECT 1 FROM customer_accounts a JOIN customer_sessions s ON s.customer_id=a.id WHERE a.id=? AND a.merged_into IS NULL AND s.revoked_at IS NULL AND s.expires_at>?').get(id, Date.now())) throw new RegistryError(401, 'Customer session expired');
  }
  createLink(customerId: string) {
    return this.tx(() => {
      this.assertCustomer(customerId);
      this.db.prepare("UPDATE customer_account_links SET status='cancelled' WHERE initiator_id=? AND status IN ('pending','joined')").run(customerId);
      const id = randomUUID(), value = token(), now = Date.now(), expiresAt = now + 5 * 60000;
      this.db.prepare("INSERT INTO customer_account_links(id,token_hash,initiator_id,status,created_at,expires_at) VALUES (?,?,?,'pending',?,?)").run(id, hash(value), customerId, now, expiresAt);
      return { id, token: value, expiresAt };
    });
  }
  joinLink(customerId: string, value: unknown) {
    return this.tx(() => {
      this.assertCustomer(customerId);
      const link = this.db.prepare('SELECT * FROM customer_account_links WHERE token_hash=?').get(hash(value)) as Link | undefined;
      if (!link || link.expires_at <= Date.now() || !['pending', 'joined'].includes(link.status)) throw unavailable();
      this.assertCustomer(link.initiator_id);
      if (link.initiator_id === customerId || (link.other_id && link.other_id !== customerId)) throw new RegistryError(409, 'Account link conflicts');
      this.db.prepare("UPDATE customer_account_links SET other_id=?,status='joined' WHERE id=?").run(customerId, link.id);
      return { id: link.id, status: 'joined' as const };
    });
  }
  link(customerId: string, id: string) {
    this.assertCustomer(customerId);
    const link = this.db.prepare('SELECT * FROM customer_account_links WHERE id=? AND initiator_id=?').get(id, customerId) as Link | undefined;
    if (!link) throw unavailable();
    const otherProviders = link.other_id && link.status === 'joined' ? this.db.prepare('SELECT DISTINCT provider FROM customer_platform_identities WHERE customer_id=? ORDER BY provider').all(link.other_id).map(row => String(row.provider)) : [];
    return { id, status: link.status !== 'confirmed' && link.expires_at <= Date.now() ? 'expired' : link.status, expiresAt: link.expires_at, otherProviders };
  }
  confirmLink(customerId: string, id: string) {
    return this.tx(() => {
      this.assertCustomer(customerId);
      const link = this.db.prepare('SELECT * FROM customer_account_links WHERE id=? AND initiator_id=?').get(id, customerId) as Link | undefined;
      if (!link) throw unavailable();
      if (link.status === 'confirmed') return { id, status: 'confirmed' as const };
      if (link.expires_at <= Date.now() || link.status !== 'joined' || !link.other_id) throw new RegistryError(409, 'Account link is not ready');
      const source = link.other_id;
      this.assertCustomer(source);
      const identityConflict = this.db.prepare('SELECT 1 FROM customer_platform_identities a JOIN customer_platform_identities b ON a.provider=b.provider AND a.app_id=b.app_id WHERE a.customer_id=? AND b.customer_id=?').get(customerId, source);
      const paymentConflict = this.db.prepare("SELECT 1 FROM customer_payment_requests a JOIN customer_payment_requests b ON a.request_key=b.request_key WHERE a.kind='customer' AND b.kind='customer' AND a.requester_id=? AND b.requester_id=?").get(customerId, source);
      // Customer album URLs identify an order without its workspace; merging duplicates would make both inaccessible.
      const albumConflict = this.db.prepare('SELECT 1 FROM customer_albums a JOIN customer_albums b ON a.order_id=b.order_id WHERE a.customer_id=? AND b.customer_id=? LIMIT 1').get(customerId, source);
      if (identityConflict || paymentConflict || albumConflict) throw new RegistryError(409, 'Customer accounts have conflicting identities, albums or payment requests');
      this.db.prepare('UPDATE customer_albums SET customer_id=? WHERE customer_id=?').run(customerId, source);
      this.db.prepare('UPDATE customer_album_claims SET consumed_by=? WHERE consumed_by=?').run(customerId, source);
      this.db.prepare("UPDATE customer_payment_requests SET requester_id=? WHERE kind='customer' AND requester_id=?").run(customerId, source);
      this.db.prepare('UPDATE customer_platform_identities SET customer_id=? WHERE customer_id=?').run(customerId, source);
      this.db.prepare('UPDATE customer_sessions SET revoked_at=? WHERE customer_id=? AND revoked_at IS NULL').run(Date.now(), source);
      this.db.prepare('UPDATE customer_accounts SET merged_into=? WHERE id=?').run(customerId, source);
      this.db.prepare("UPDATE customer_account_links SET status='cancelled' WHERE id<>? AND status IN ('pending','joined') AND (initiator_id IN (?,?) OR other_id IN (?,?))").run(id, customerId, source, customerId, source);
      this.db.prepare("UPDATE customer_account_links SET status='confirmed',confirmed_at=? WHERE id=?").run(Date.now(), id);
      return { id, status: 'confirmed' as const };
    });
  }
}
