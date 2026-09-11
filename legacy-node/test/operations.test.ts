import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openDatabase } from '../src/database.js';
import { OperationsStore } from '../src/operations.js';
import type { User } from '../src/types.js';
test('private attachments enforce ten-file bound and historical device transfer scope', () => {
    const { db, store, heartbeat, tick } = setup();
    try {
        heartbeat(0); tick(0);
        const ticket = store.createTicket(actor, { deviceId: 'dev', source: 'device', title: 'Inspect', description: 'Inspect device' });
        for (let i = 0; i < 10; i++) store.addAttachment(actor, ticket.id, { name: `proof-${i}.pdf`, body: Buffer.from(`%PDF-1.4\n${i}`) });
        assert.throws(() => store.addAttachment(actor, ticket.id, { name: 'eleven.pdf', body: Buffer.from('%PDF-1.4\neleven') }), /limit/);
        db.exec("INSERT INTO locations(id,workspace_id,name,address) VALUES ('new','ws','New',''); UPDATE devices SET location_id='new' WHERE id='dev'");
        assert.equal(store.ticket('ws', ticket.id, ['new']), null);
        assert.equal(store.ticket('ws', ticket.id, ['loc'])!.locationName, 'Shop');
        assert.throws(() => store.createTicket(actor, { deviceId: 'dev', source: 'simulation', title: 'Wrong', description: 'Wrong source' }), /Source/);
    } finally { db.close(); }
});
const actor: User = { id: 'operator', email: 'op@example.com', workspaceId: 'ws', workspaceName: 'Shop', role: 'admin' };
function setup() {
    const db = openDatabase(':memory:');
    db.exec(`INSERT INTO workspaces VALUES ('ws','Shop'); INSERT INTO locations(id,workspace_id,name,address) VALUES ('loc','ws','Shop',''); INSERT INTO devices(id,workspace_id,location_id,name,serial,model,created_at) VALUES ('dev','ws','loc','Booth','S','Mini',1);`);
    let allowed = true;
    const store = new OperationsStore(db, () => { assert.ok(db.isTransaction); if (!allowed)
        throw new Error('revoked'); }, () => { });
    const heartbeat = (now: number, printer = 'healthy') => db.prepare("UPDATE devices SET last_seen_at=?,components_seen_at=?,components_json=?,availability='available',connection_state='online' WHERE id='dev'").run(now, now, JSON.stringify({ printer, camera: 'healthy', paper: 'ready', upload: 'healthy' }));
    const tick = (now: number) => { store.observeRuntime(true, now); store.evaluate(now); };
    return { db, store, heartbeat, tick, revoke: () => { allowed = false; } };
}
test('fault delay, deduplication, interruption and fresh recovery', () => {
    const { db, store, heartbeat, tick } = setup();
    try {
        for (let t = 0; t <= 30000; t += 1000) {
            heartbeat(t, 'fault');
            tick(t);
        }
        const [alert] = store.alerts('ws', {}, null);
        assert.equal(alert.kind, 'printer');
        store.evaluate(30000);
        assert.equal(store.alerts('ws', {}, null).length, 1);
        store.observeRuntime(false, 31000);
        store.evaluate(90000);
        assert.equal(store.deviceStatus('ws', 'dev', null, 90000).readiness, 'unknown');
        assert.equal(store.alerts('ws', {}, null)[0].status, 'open');
        for (let t = 100000; t <= 110000; t += 1000) {
            heartbeat(t);
            tick(t);
        }
        assert.equal(store.alerts('ws', {}, null)[0].status, 'resolved');
        assert.equal(store.deviceStatus('ws', 'dev', null, 110000).readiness, 'available');
    }
    finally {
        db.close();
    }
});
test('broker downtime never counts toward offline delay', () => {
    const { db, store, heartbeat, tick } = setup();
    try {
        heartbeat(0);
        tick(0);
        store.observeRuntime(false, 1000);
        tick(100000);
        assert.equal(store.alerts('ws', {}, null).length, 0);
        for (let t = 101000; t <= 161000; t += 1000)
            tick(t);
        assert.equal(store.alerts('ws', {}, null).filter(a => a.kind === 'offline').length, 1);
    }
    finally {
        db.close();
    }
});
test('historical scope, revoked mutations, attachments and tickets do not alter evidence', () => {
    const { db, store, heartbeat, tick, revoke } = setup();
    try {
        for (let t = 0; t <= 30000; t += 1000) {
            heartbeat(t, 'fault');
            tick(t);
        }
        const alert = store.alerts('ws', {}, null)[0];
        const ticket = store.createTicket(actor, { deviceId: 'dev', alertId: alert.id, source: 'device', title: 'Printer', description: 'Repair' }, 31000);
        assert.equal(store.ticket('ws', ticket.id, []), null);
        assert.equal(store.tickets('ws', {}, []).length, 0);
        const attachment = store.addAttachment(actor, ticket.id, { name: 'proof.pdf', body: Buffer.from('%PDF-1.4\nproof') });
        assert.equal(store.addAttachment(actor, ticket.id, { name: 'same.pdf', body: Buffer.from('%PDF-1.4\nproof') }).id, attachment.id);
        assert.equal(store.attachment('ws', attachment.id, []), null);
        assert.throws(() => store.addAttachment(actor, ticket.id, { name: 'bad.png', body: Buffer.from('<svg/>') }), /type/i);
        assert.throws(() => store.addAttachment(actor, ticket.id, { name: 'large.pdf', body: Buffer.alloc(2097153) }), /size/i);
        assert.equal(store.alerts('ws', {}, null)[0].status, 'open');
        revoke();
        assert.throws(() => store.addNote(actor, ticket.id, 'test'), /revoked/);
    }
    finally {
        db.close();
    }
});
test('silence suppresses notifications, delivery retries, escalation and reads are scoped', () => {
    const { db, store, heartbeat, tick } = setup();
    try {
        db.exec(`INSERT INTO users(id,email,password_hash,workspace_id,role) VALUES ('operator','op@example.com','x','ws','admin'); INSERT INTO memberships VALUES ('operator','ws','active',0,0); INSERT INTO member_grants VALUES ('grant','operator','ws','operations','locations',0); INSERT INTO grant_locations VALUES ('grant','ws','loc');`);
        store.configure(actor, { locationId: 'loc', delayMs: 1000, recoveryMs: 1000, escalateMs: 2000, repeatMs: 60000, silenceUntil: 5000 }, 0);
        for (let t = 0; t <= 4000; t += 1000) {
            heartbeat(t, 'fault');
            tick(t);
        }
        assert.equal(store.alerts('ws', {}, null).length, 1);
        assert.equal(store.notifications(actor, null).length, 0);
        db.exec(`CREATE TRIGGER fail_notification BEFORE INSERT ON operations_notifications BEGIN SELECT RAISE(ABORT,'delivery unavailable'); END;`);
        heartbeat(5000);
        store.observeRuntime(true, 5000);
        assert.throws(() => store.evaluate(5000), /delivery unavailable/);
        db.exec('DROP TRIGGER fail_notification');
        heartbeat(5000, 'fault');
        store.evaluate(5000);
        assert.equal(store.notifications(actor, null).length, 2);
        store.evaluate(5000);
        assert.equal(store.notifications(actor, null).length, 2);
        assert.equal(store.notificationPage(actor,null).unread,2);
        const n = store.notifications(actor, null)[0];
        store.readNotification(actor, n.id, 5001);
        assert.equal(store.notifications(actor, null)[0].readAt, 5001);
        assert.equal(store.notificationPage(actor,null).unread,1);
        assert.equal(store.notificationPage(actor,[]).unread,0);
        const template=store.notifications(actor,null)[0];
        for(let i=0;i<605;i++){const id='more-'+i;db.prepare('INSERT INTO operations_notifications VALUES (?,?,?,?,?,?)').run(id,template.alertId,'ws','loc',id,JSON.stringify({...template,id}));}
        assert.equal(store.notificationPage(actor,null).unread,606);
        assert.equal(store.notificationPage(actor,null).rows.length,100);
        assert.equal(store.notificationPage(actor,null,7).rows.length,7);
        assert.equal(store.notifications(actor, []).length, 0);
        db.exec("UPDATE memberships SET status='disabled'");
        assert.equal(store.notifications(actor, null).length, 0);
        assert.equal(store.notificationPage(actor,null).unread,0);
    }
    finally {
        db.close();
    }
});
test('fresh eligible assignment, full ticket lifecycle and reopen retain hardware alerts', () => {
    const { db, store, heartbeat, tick } = setup();
    try {
        db.exec(`INSERT INTO users(id,email,password_hash,workspace_id,role) VALUES ('operator','op@example.com','x','ws','admin'); INSERT INTO memberships VALUES ('operator','ws','active',0,0); INSERT INTO member_grants VALUES ('grant','operator','ws','operations','locations',0); INSERT INTO grant_locations VALUES ('grant','ws','loc');`);
        for (let t = 0; t <= 30000; t += 1000) {
            heartbeat(t, 'fault');
            tick(t);
        }
        const alert = store.alerts('ws', {}, null)[0];
        const t = store.createTicket(actor, { deviceId: 'dev', alertId: alert.id, source: 'device', title: 'Repair', description: 'Fault observed' });
        assert.equal(store.eligibleAssignees(actor, t.id).length, 1);
        assert.throws(() => store.assign(actor, t.id, 'missing', 'dispatch'), /eligible/);
        store.assign(actor, t.id, actor.id, 'dispatch');
        store.transition(actor, t.id, 'in_progress', 'working');
        db.exec("UPDATE memberships SET status='disabled'");
        assert.throws(() => store.transition(actor, t.id, 'resolved', 'done'), /eligible/);
        db.exec("UPDATE memberships SET status='active'");
        store.transition(actor, t.id, 'resolved', 'part replaced');
        store.transition(actor, t.id, 'closed', 'reviewed');
        assert.equal(store.alerts('ws', {}, null)[0].status, 'open');
        assert.equal(store.deviceStatus('ws', 'dev', null, 30000).readiness, 'blocked');
        store.transition(actor, t.id, 'reopen', 'Still failing');
        assert.equal(store.ticket('ws', t.id, null)!.status, 'open');
        assert.equal(store.ticket('ws', t.id, null)!.history.length, 6);
    }
    finally {
        db.close();
    }
});
test('flapping and missing observations reset consecutive fault timers; never-connected stays unknown', () => {
    const { db, store, heartbeat, tick } = setup();
    try {
        for (let t = 0; t <= 65000; t += 1000)
            tick(t);
        assert.equal(store.alerts('ws', {}, null).length, 0);
        assert.equal(store.deviceStatus('ws', 'dev', null, 65000).connectivity, 'unknown');
        for (let t = 66000; t <= 95000; t += 1000) {
            heartbeat(t, t === 80000 ? 'healthy' : 'fault');
            tick(t);
        }
        assert.equal(store.alerts('ws', {}, null).length, 0);
        db.prepare('UPDATE devices SET components_json=?').run('{}');
        tick(96000);
        for (let t = 97000; t <= 125000; t += 1000) {
            heartbeat(t, 'fault');
            tick(t);
        }
        assert.equal(store.alerts('ws', {}, null).length, 0);
    }
    finally {
        db.close();
    }
});


test('explicit disconnect masks fresh component faults and never continues hardware fault timers',()=>{
 const {db,store,heartbeat,tick}=setup();
 try {
  heartbeat(0,'fault');tick(0);
  db.exec("UPDATE devices SET connection_state='offline' WHERE id='dev'");
  tick(1000);
  const status=store.deviceStatus('ws','dev',null,1000);
  assert.notEqual(status.connectivity,'online');assert.equal(status.components.printer,'unknown');
  for(let t=2000;t<=31000;t+=1000)tick(t);
  assert.equal(store.alerts('ws',{kind:'printer'},null).length,0);
 }finally{db.close();}
});


test('runtime recovery requires a new heartbeat before reusing component health',()=>{
 const {db,store,heartbeat,tick}=setup();
 try {
  heartbeat(1000);tick(1000);assert.equal(store.deviceStatus('ws','dev',null,1000).readiness,'available');
  store.observeRuntime(false,2000);store.observeRuntime(true,3000);
  assert.equal(store.deviceStatus('ws','dev',null,3000).readiness,'unknown');
  heartbeat(3001);tick(3001);assert.equal(store.deviceStatus('ws','dev',null,3001).readiness,'available');
 }finally{db.close();}
});
