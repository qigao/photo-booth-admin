import type { DatabaseSync } from 'node:sqlite';
import { randomUUID } from 'node:crypto';
/** Device-side durable dedupe example. A real driver must persist intent before touching hardware. */
export class SimulatorPrint {
    constructor(private readonly db: DatabaseSync) { db.exec('CREATE TABLE IF NOT EXISTS print_receipts(id TEXT PRIMARY KEY,fingerprint TEXT NOT NULL,receipts TEXT NOT NULL) STRICT'); }
    receive(input: unknown, mode: 'success' | 'failure' | 'timeout' | 'duplicate' | 'partial' = 'success', now = Date.now()): string[] | null {
        if (!input || typeof input !== 'object')
            return null;
        const c = input as Record<string, unknown>;
        if (c.v !== 1 || !['print.execute', 'print.query'].includes(String(c.type)) || !['id', 'jobId', 'orderId'].every(k => typeof c[k] === 'string' && /^[a-f0-9-]{36}$/i.test(c[k] as string)) || !Number.isSafeInteger(c.copies) || Number(c.copies) < 1 || Number(c.copies) > 100 || !Number.isSafeInteger(c.expiresAt) || Number(c.expiresAt) <= now || Number(c.expiresAt) > now + 30000 || Object.keys(c).some(k => !['v', 'type', 'id', 'jobId', 'orderId', 'copies', 'expiresAt', 'manifestPath'].includes(k)))
            return null;
        if (c.manifestPath !== undefined && c.manifestPath !== `/device-print/${encodeURIComponent(String(c.orderId))}/${encodeURIComponent(String(c.id))}/materials`) return null;
        // Keep pathless fingerprints compatible with existing durable simulator receipts.
        const fingerprint = JSON.stringify([c.jobId, c.orderId, c.copies, ...(c.manifestPath === undefined ? [] : [c.manifestPath])]), old = this.db.prepare('SELECT fingerprint,receipts FROM print_receipts WHERE id=?').get(String(c.id));
        if (old)
            return old.fingerprint === fingerprint ? JSON.parse(String(old.receipts)) as string[] : null;
        // The simulator records outcomes only: it does not fetch private S3 materials or operate hardware.
        const event = (status: string, sequence: number, printedCopies?: number, wastedCopies?: number) => JSON.stringify({ v: 1, id: randomUUID(), type: 'fulfillment', orderId: c.orderId, operationId: c.id, stage: 'print', status, sequence, occurredAt: now, message: `Simulated print ${status}; no materials were fetched and no physical printer was operated.`, ...(printedCopies === undefined ? {} : { printedCopies, wastedCopies }) });
        const receipts = c.type === 'print.query' ? [event('failed', 1, 0, 0)] : [event('running', 0), ...(mode === 'timeout' ? [] : [event(mode === 'partial' || mode === 'failure' ? 'failed' : 'succeeded', 1, mode === 'failure' ? 0 : mode === 'partial' ? Math.max(0, Number(c.copies) - 1) : Number(c.copies), mode === 'partial' || mode === 'failure' ? 1 : 0)])];
        this.db.prepare('INSERT INTO print_receipts(id,fingerprint,receipts) VALUES (?,?,?)').run(String(c.id), fingerprint, JSON.stringify(receipts));
        return receipts;
    }
}
