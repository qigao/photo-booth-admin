import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openDatabase } from '../src/database.js';
import { ServiceCenterStore } from '../src/service-center.js';
import { SuppliesStore } from '../src/supplies.js';
import { OperationsStore } from '../src/operations.js';
import { RegistryError } from '../src/devices/types.js';
import type { Permission } from '../src/permissions.js';
import type { User } from '../src/types.js';
const actor: User = { id: 'u', email: 'u@example.test', workspaceId: 'w', workspaceName: 'W', role: 'admin' };
function setup() { const db = openDatabase(':memory:'); db.exec("INSERT INTO workspaces VALUES ('w','W'),('x','X'); INSERT INTO locations(id,workspace_id,name,address) VALUES ('a','w','A',''),('b','w','B',''),('z','x','Z',''); INSERT INTO devices(id,workspace_id,location_id,name,serial,model,created_at) VALUES ('d','w','a','D','serial','Mini',1); INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) VALUES ('d','w','a','D','serial',1)"); let auditFails = false; const scopes = new Map<Permission, readonly string[] | null>([['service.read', null], ['service.manage', null], ['supplies.manage', null], ['ticket.read', null], ['ticket.update', null]]); const scope = (_a: User, p: Permission) => scopes.has(p) ? scopes.get(p)! : []; const authorize = (a: User, p: Permission, l?: string) => { const ids = scope(a, p); if (ids !== null && (!l || !ids.includes(l)))
    throw new RegistryError(403, 'Permission required'); }; const audit = () => { if (auditFails)
    throw Error('audit failed'); }; const supplies = new SuppliesStore(db, authorize, audit), operations = new OperationsStore(db, authorize, audit), store = new ServiceCenterStore(db, { scope, authorize, audit, supplies, operations }); return { db, store, supplies, scopes, auditFail: (v: boolean) => auditFails = v }; }
const request = { expectedCustodyId:'1', locationId: 'a', deviceId: 'd', model: 'Mini', source: 'simulation', paper: 100, ribbon: 10, reason: 'Replenish counted stock', requestKey: 'create' };
const warranty = { deviceId: 'd', expectedCustodyId:'1', source: 'device', startDate: '2026-01-01', endDate: '2026-12-31', contactName: 'Service', contactEmail: 'help@example.test', contactPhone: '+861234', notes: 'Recorded only', reason: 'Initial record', expectedRevision: 0, requestKey: 'warranty' };
test('unknown warranty, calendar validation, revisions, and new-custody contact isolation', () => { const { db, store } = setup(); try {
    assert.equal(store.device(actor, 'd').device.warranty, null);
    assert.throws(() => store.saveWarranty(actor, { ...warranty, startDate: '2026-02-30' }), /Invalid/);
    const w = store.saveWarranty(actor, warranty, 10);
    assert.equal(w.revision, 1);
    assert.deepEqual(store.saveWarranty(actor, warranty, 11), w);
    assert.throws(() => store.saveWarranty(actor, { ...warranty, requestKey: 'next' }), /revision/i);
    db.exec("UPDATE device_ownership_history SET end_at=20; UPDATE devices SET workspace_id='x',location_id='z',ownership_started_at=20; INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) VALUES ('d','x','z','D','serial',20)");
    assert.equal(store.device({ ...actor, workspaceId: 'x' }, 'd').device.warranty, null);
    assert.equal(store.device(actor, 'd').warrantyHistory[0].contactEmail, 'help@example.test');
    assert.throws(() => store.saveWarranty(actor, { ...warranty, expectedRevision: 1, requestKey: 'old' }), /not found/i);
}
finally {
    db.close();
} });
test('receipt is full, source-isolated, atomic with audit and idempotent with fresh permissions', () => { const { db, store, supplies, scopes, auditFail } = setup(); try {
    assert.throws(() => supplies.receiveInTransaction(actor, { locationId: 'a', model: 'Mini', source: 'simulation', paper: 100, ribbon: 10, requestId: 'q', reference: 'r', reason: 'r' }), /transaction/i);
    const created = store.createRequest(actor, request, 10);
    assert.deepEqual(store.createRequest(actor, request, 11), created);
    assert.throws(() => store.createRequest(actor, { ...request, paper: 101 }), /Conflicting/);
    const confirmed = store.transition(actor, created.id, { action: 'confirm', expectedRevision: 1, requestKey: 'confirm', reason: 'Confirmed' }, 20);
    const shipped = store.transition(actor, created.id, { action: 'ship', expectedRevision: confirmed.revision, requestKey: 'ship', reason: 'Manual shipment', reference: 'TEST-SHIP' }, 30);
    const receipt = { action: 'receive', expectedRevision: shipped.revision, requestKey: 'receipt', reason: 'Counted full delivery', reference: 'TEST-RECEIPT', paper: 100, ribbon: 10 };
    assert.throws(() => store.transition(actor, created.id, { ...receipt, paper: 99 }), /quantities/i);
    auditFail(true);
    assert.throws(() => store.transition(actor, created.id, receipt, 40), /audit failed/);
    assert.equal(db.prepare('SELECT COUNT(*) n FROM supplies_inventory').get()!.n, 0);
    auditFail(false);
    const received = store.transition(actor, created.id, receipt, 50);
    assert.equal(received.status, 'received');
    assert.deepEqual(store.transition(actor, created.id, receipt, 60), received);
    assert.equal(db.prepare("SELECT paper FROM supplies_inventory WHERE source='simulation'").get()!.paper, 100);
    assert.equal(db.prepare("SELECT COUNT(*) n FROM supplies_history").get()!.n, 1);
    scopes.delete('supplies.manage');
    assert.throws(() => store.transition(actor, created.id, receipt, 70), /Permission/);
    assert.equal(db.prepare("SELECT COUNT(*) n FROM supplies_inventory WHERE source='device'").get()!.n, 0);
}
finally {
    db.close();
} });
function ticket(db: ReturnType<typeof openDatabase>, id: string, at: number, deviceId = 'd', source = 'simulation') { const t = { id, workspaceId: 'w', locationId: 'a', locationName: 'A', deviceId, deviceName: 'D', source, title: 'Repair ' + id, status: 'open', description: 'private payload', createdAt: at, updatedAt: at, history: [], notes: [], attachments: [] }; db.prepare("INSERT INTO operations_tickets VALUES (?,'w','a',?)").run(id, JSON.stringify(t)); }
test('ticket associations preserve warranty revision and omit all ticket data after read revocation', () => { const { db, store, scopes } = setup(); try {
    ticket(db, 'repair', 10);
    const w = store.saveWarranty(actor, { ...warranty, source: 'simulation' }, 11);
    const linkInput = { deviceId: 'd', expectedCustodyId:'1', source: 'simulation', ticketId: 'repair', expectedRevision: w.revision, requestKey: 'link', reason: 'Related repair' };
    const link = store.linkTicket(actor, linkInput, 12);
    assert.deepEqual(store.linkTicket(actor, linkInput, 13), link);
    assert.equal(store.device(actor, 'd', { source: 'simulation' }).ticketLinks![0].warrantyRevision, 1);
    store.saveWarranty(actor, { ...warranty, source: 'simulation', expectedRevision: 1, requestKey: 'w2' }, 14);
    assert.equal(store.device(actor, 'd', { source: 'simulation' }).ticketLinks![0].warrantyRevision, 1);
    scopes.delete('ticket.read');
    assert.equal('tickets' in store.device(actor, 'd', { source: 'simulation' }), false);
    assert.throws(() => store.linkTicket(actor, linkInput, 15), /Permission/);
    assert.ok(!JSON.stringify(store.device(actor, 'd', { source: 'simulation' })).includes('Repair repair'));
}
finally {
    db.close();
} });
test('legacy custody request cannot link a ticket from a later return to the same dealer', () => { const { db, store } = setup(); try {
    db.exec("INSERT INTO devices(id,workspace_id,location_id,name,serial,model,created_at) VALUES ('legacy','w','a','Legacy','legacy-serial','Mini',1)");
    const r = store.createRequest(actor, { ...request, deviceId: 'legacy', expectedCustodyId:'legacy:0' }, 5);
    db.exec("INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at,end_at) VALUES ('legacy','w','a','Legacy','legacy-serial',1,20),('legacy','x','z','Legacy','legacy-serial',20,30),('legacy','w','a','Legacy','legacy-serial',30,NULL); UPDATE devices SET ownership_started_at=30 WHERE id='legacy'");
    ticket(db, 'new-repair', 40, 'legacy');
    assert.throws(() => store.linkTicket(actor, { requestId: r.id, source: 'simulation', ticketId: 'new-repair', expectedRevision: 1, requestKey: 'link-new', reason: 'Wrong custody' }, 50), /not found/i);
    assert.equal(store.report(actor, { source: 'simulation' }).requests[0].ticketCandidates!.length, 0);
}
finally {
    db.close();
} });
test('status graph, independent location permissions, inventory overflow, and reads without writes', () => { const { db, store, scopes } = setup(); try {
    scopes.set('service.manage', ['a']);
    scopes.set('supplies.manage', ['b']);
    scopes.set('service.read', ['a']);
    assert.throws(() => store.createRequest(actor, { ...request, locationId: 'b' }), /Permission/);
    assert.throws(() => store.report(actor, { locationId: 'b' }), /not found/i);
    assert.throws(() => store.report(actor, { source: ['device'] }), /Invalid/);
    const r = store.createRequest(actor, request);
    assert.throws(() => store.transition(actor, r.id, { action: 'ship', expectedRevision: 1, requestKey: 'badship', reference: 'r', reason: 'r' }), /transition/i);
    const confirmed = store.transition(actor, r.id, { action: 'confirm', expectedRevision: 1, requestKey: 'confirm', reason: 'Confirmed' });
    assert.throws(() => store.transition(actor, r.id, { action: 'cancel', expectedRevision: 1, requestKey: 'stale', reason: 'Cancel' }), /revision/i);
    const shipped = store.transition(actor, r.id, { action: 'ship', expectedRevision: confirmed.revision, requestKey: 'ship', reference: 'tracking', reason: 'Shipped' });
    const receive = { action: 'receive', expectedRevision: shipped.revision, requestKey: 'receive', reference: 'counted', reason: 'Full quantity', paper: 100, ribbon: 10 };
    assert.throws(() => store.transition(actor, r.id, receive), /Permission/);
    scopes.set('supplies.manage', ['a']);
    db.prepare("INSERT INTO supplies_inventory VALUES ('w','a','Mini','simulation',?,0)").run(Number.MAX_SAFE_INTEGER);
    assert.throws(() => store.transition(actor, r.id, receive), /Invalid paper stock/);
    assert.equal(db.prepare('SELECT status FROM service_requests').get()!.status, 'shipped');
    const cancelled = store.transition(actor, r.id, { action: 'cancel', expectedRevision: shipped.revision, requestKey: 'cancel', reason: 'Shipment failed; supplier returning to origin' });
    assert.equal(cancelled.status, 'cancelled');
    assert.equal(db.prepare('SELECT paper FROM supplies_inventory').get()!.paper, Number.MAX_SAFE_INTEGER);
    assert.throws(() => store.transition(actor, r.id, { ...receive, expectedRevision: cancelled.revision }), /transition/i);
    const before = db.prepare('SELECT total_changes() n').get()!.n;
    store.report(actor, { source: 'simulation' });
    store.device(actor, 'd', { source: 'simulation' });
    assert.equal(db.prepare('SELECT total_changes() n').get()!.n, before);
}
finally {
    db.close();
} });
test('warranty rename retry remains identical and source mismatch cannot transition physical requests', () => { const { db, store } = setup(); try {
    const w = store.saveWarranty(actor, warranty, 10);
    db.exec("UPDATE devices SET name='New name'; UPDATE locations SET name='New location name' WHERE id='a'");
    assert.deepEqual(store.saveWarranty(actor, warranty, 20), w);
    assert.equal(store.device(actor, 'd').warrantyTotal, 1);
    const r = store.createRequest(actor, { ...request, source: 'device' });
    assert.throws(() => store.transition(actor, r.id, { action: 'confirm', source: 'simulation', expectedRevision: 1, requestKey: 'wrong-source', reason: 'Wrong source' }), /source mismatch/i);
    assert.equal(db.prepare('SELECT status FROM service_requests').get()!.status, 'submitted');
}
finally {
    db.close();
} });
test('stale custody form is rejected even if the new custody reaches the same revision',()=>{const {db,store}=setup();try{store.saveWarranty(actor,warranty,10);db.exec("UPDATE device_ownership_history SET end_at=20; INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) VALUES ('d','w','b','D','serial',20); UPDATE devices SET location_id='b',ownership_started_at=20");store.saveWarranty(actor,{...warranty,expectedCustodyId:'2',requestKey:'new-custody'},30);assert.throws(()=>store.saveWarranty(actor,{...warranty,expectedRevision:1,requestKey:'stale-form'},40),/custody/i);}finally{db.close();}});
test('ticket-only former custody remains discoverable and explicitly selectable after return',()=>{const {db,store}=setup();try{ticket(db,'repair',10);store.linkTicket(actor,{deviceId:'d',expectedCustodyId:'1',source:'simulation',ticketId:'repair',expectedRevision:0,requestKey:'only-link',reason:'Repair'},12);db.exec("UPDATE device_ownership_history SET end_at=20; INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) VALUES ('d','w','b','D','serial',20); UPDATE devices SET location_id='b',ownership_started_at=20");const old=store.device(actor,'d',{source:'simulation',custodyId:'1'});assert.equal(old.device.locationId,'a');assert.equal(old.device.current,false);assert.equal(old.ticketLinks![0].ticketId,'repair');assert.equal(store.report(actor,{source:'simulation'}).deviceTotal,2);}finally{db.close();}});
test('a stale procurement form cannot bind to returned custody while original retry keeps its snapshot',()=>{const {db,store}=setup();try{const original=store.createRequest(actor,request,10);db.exec("UPDATE device_ownership_history SET end_at=20; INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) VALUES ('d','w','a','D','serial',20); UPDATE devices SET ownership_started_at=20");assert.deepEqual(store.createRequest(actor,request,30),original);assert.throws(()=>store.createRequest(actor,{...request,requestKey:'stale-new'},30),/custody/i);}finally{db.close();}});
