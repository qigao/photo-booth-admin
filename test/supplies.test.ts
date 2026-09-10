import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openDatabase } from '../src/database.js';
import { SuppliesStore } from '../src/supplies.js';
import type { User } from '../src/types.js';

test('raw bounded report and receipt observations survive ignored and accepted accounting', () => {
    const s=setup(); try {
        s.load();s.print('one',200);const loadId=s.detail().loadId!;
        s.store.ingestReport({id:'dev',workspaceId:'ws'},{id:'late-raw',loadId,sequence:12,paperRemaining:88,ribbonRemaining:88,printCounter:12,occurredAt:150},'device',220);
        assert.equal(s.detail().availableCopies,99);
        const late=s.detail().history.find(h=>h.observation?.id==='late-raw')!;
        assert.equal(late.observation?.paperRemaining,88);assert.equal(late.observation?.ribbonRemaining,88);assert.equal(late.observation?.printCounter,12);assert.equal(late.observation?.occurredAt,150);
        s.print('failed-known',230,{status:'failed',printedCopies:0,wastedCopies:2});s.print('receipt',240,{printedCopies:3,wastedCopies:1});
        const failure=s.detail().history.find(h=>h.observation?.operationId==='failed-known')!;
        assert.equal(failure.observation?.wastedCopies,2);assert.equal(failure.observation?.status,'failed');
        assert.equal(s.detail().history.find(h=>h.observation?.operationId==='receipt')?.observation?.printedCopies,3);
    } finally {s.db.close();}
});
test('late operation start makes the counted current load uncertain once; fresh inspection supersedes it',()=>{
    const s=setup();try {
        s.load();s.print('terminal-first',210);assert.equal(s.detail().availableCopies,99);
        assert.equal(s.store.reconcileOperationStart({id:'dev',workspaceId:'ws'},'terminal-first','device',50,220),true);
        assert.equal(s.detail().availableCopies,null);assert.equal(s.detail().confidence,'uncertain');
        assert.equal(s.store.reconcileOperationStart({id:'dev',workspaceId:'ws'},'terminal-first','device',40,230),false);
        s.store.inspect(actor,{deviceId:'dev',source:'device',paper:99,ribbon:198,reason:'count'},240);
        s.print('inspected-later',250);s.store.inspect(actor,{deviceId:'dev',source:'device',paper:98,ribbon:196,reason:'count'},260);
        assert.equal(s.store.reconcileOperationStart({id:'dev',workspaceId:'ws'},'inspected-later','device',50,270),false);
        assert.equal(s.detail().availableCopies,98);
        s.print('explicit',280,{supplyLoadId:s.detail().loadId,printedCopies:1});
        assert.equal(s.store.reconcileOperationStart({id:'dev',workspaceId:'ws'},'explicit','device',50,290),false);
        s.db.exec("UPDATE devices SET location_id='next',ownership_started_at=300 WHERE id='dev'");
        s.store.inspect(actor,{deviceId:'dev',source:'device',paper:50,ribbon:100,reason:'new owner count'},310);
        assert.equal(s.store.reconcileOperationStart({id:'dev',workspaceId:'ws'},'inspected-later','device',50,320),false);assert.equal(s.detail().availableCopies,50);
    }finally{s.db.close();}
});
const actor: User = { id: 'op', email: 'op@example.com', workspaceId: 'ws', workspaceName: 'Shop', role: 'admin' };
function setup() {
    const db = openDatabase(':memory:');
    db.exec("INSERT INTO workspaces VALUES ('ws','Shop'); INSERT INTO locations(id,workspace_id,name,address) VALUES ('loc','ws','Shop',''),('next','ws','Next',''); INSERT INTO devices(id,workspace_id,location_id,name,serial,model,created_at) VALUES ('dev','ws','loc','Booth','S','Mini',1)");
    let denied = false, brokenAudit = false;
    const store = new SuppliesStore(db, () => {
        assert.ok(db.isTransaction);
        if (denied)
            throw Error('revoked');
    }, () => {
        if (brokenAudit)
            throw Error('audit failure');
    });
    const configure = (source: 'device' | 'simulation' = 'device') => store.configure(actor, { model: 'Mini', source, paperCapacity: 100, ribbonCapacity: 200, paperPerCopy: 1, ribbonPerCopy: 2, lowThresholdPercent: 20 });
    const load = () => { configure(); store.adjustStock(actor, { locationId: 'loc', model: 'Mini', source: 'device', paperDelta: 200, ribbonDelta: 400, reason: 'delivery' }); return store.replace(actor, { deviceId: 'dev', source: 'device', paper: 100, ribbon: 200, reason: 'replace' }, 100); };
    const detail = () => store.detail(actor, 'dev', 'device', 1000);
    const print = (operationId: string, occurredAt: number, extra: Record<string, unknown> = {}) => store.ingestPrint({ id: 'dev', workspaceId: 'ws' }, { id: operationId + occurredAt, operationId, orderId: 'order', status: 'succeeded', occurredAt, ...extra }, 'device', 110, occurredAt);
    return { db, store, configure, load, detail, print, revoke: () => { denied = true; }, breakAudit: () => { brokenAudit = true; } };
}
test('explicit profiles, capacities, stock rollback and source separation', () => {
    const s = setup();
    try {
        assert.equal(s.detail().availableCopies, null);
        assert.throws(() => s.store.replace(actor, { deviceId: 'dev', source: 'device', paper: 10, ribbon: 20, reason: 'load' }, 10), /profile/i);
        s.load();
        assert.equal(s.detail().availableCopies, 100);
        assert.equal(s.store.detail(actor, 'dev', 'simulation', 1000).availableCopies, null);
        assert.throws(() => s.store.replace(actor, { deviceId: 'dev', source: 'device', paper: 101, ribbon: 200, reason: 'load' }, 200), /capacity/i);
        s.breakAudit();
        assert.throws(() => s.store.replace(actor, { deviceId: 'dev', source: 'device', paper: 50, ribbon: 100, reason: 'load' }, 200), /audit/);
        assert.equal(s.store.report('ws', {}, null, 1000).inventory[0].paper, 100);
        assert.equal(s.detail().paperRemaining, 100);
        s.revoke();
        assert.throws(() => s.configure(), /revoked/);
    }
    finally {
        s.db.close();
    }
});
test('print once per operation, reprints, report ordering/reset and inspection recovery', () => {
    const s = setup();
    try {
        s.load();
        const loadId = s.detail().loadId!;
        s.print('p1', 200);
        s.print('p1', 201);
        assert.equal(s.detail().availableCopies, 99);
        assert.equal(s.detail().confidence, 'estimated');
        s.print('p2', 210, { printedCopies: 2, wastedCopies: 1 });
        assert.equal(s.detail().availableCopies, 96);
        s.store.ingestReport({ id: 'dev', workspaceId: 'ws' }, { id: 'late', loadId, sequence: 1, paperRemaining: 99, ribbonRemaining: 198, printCounter: 1, occurredAt: 205 }, 'device', 220);
        assert.equal(s.detail().availableCopies, 96);
        s.store.ingestReport({ id: 'dev', workspaceId: 'ws' }, { id: 'fresh', loadId, sequence: 2, paperRemaining: 95, ribbonRemaining: 190, printCounter: 5, occurredAt: 230 }, 'device', 230);
        assert.equal(s.detail().availableCopies, 95);
        s.store.ingestReport({ id: 'dev', workspaceId: 'ws' }, { id: 'reset', loadId, sequence: 3, paperRemaining: 100, ribbonRemaining: 200, printCounter: 0, occurredAt: 240 }, 'device', 240);
        assert.equal(s.detail().availableCopies, null);
        assert.equal(s.detail().confidence, 'uncertain');
        s.store.inspect(actor, { deviceId: 'dev', source: 'device', paper: 90, ribbon: 180, reason: 'counted' }, 250);
        assert.equal(s.detail().availableCopies, 90);
        s.print('failed', 260, { status: 'failed' });
        assert.equal(s.detail().availableCopies, null);
    }
    finally {
        s.db.close();
    }
});
test('custody and replacement boundaries, history scope and low alert recovery', () => {
    const s = setup();
    try {
        s.load();
        const first = s.detail().loadId!;
        s.store.inspect(actor, { deviceId: 'dev', source: 'device', paper: 10, ribbon: 20, reason: 'count' }, 200);
        s.store.inspect(actor, { deviceId: 'dev', source: 'device', paper: 9, ribbon: 18, reason: 'count' }, 210);
        assert.equal(s.detail().alerts.length, 1);
        s.store.inspect(actor, { deviceId: 'dev', source: 'device', paper: 50, ribbon: 100, reason: 'count' }, 220);
        assert.equal(s.detail().alerts[0].status, 'resolved');
        s.store.replace(actor, { deviceId: 'dev', source: 'device', paper: 100, ribbon: 200, reason: 'replace' }, 300);
        s.print('old', 310, { supplyLoadId: first, printedCopies: 1 });
        assert.equal(s.detail().availableCopies, 100);
        s.db.exec("UPDATE devices SET location_id='next',ownership_started_at=400 WHERE id='dev'");
        assert.equal(s.detail().availableCopies, null);
        assert.equal(s.store.report('ws', {}, ['next'], 500).history.length, 0);
        assert.ok(s.store.report('ws', {}, ['loc'], 500).history.length > 0);
        s.db.exec("UPDATE devices SET location_id='loc',ownership_started_at=600 WHERE id='dev'");
        assert.equal(s.detail().availableCopies, null);
    }
    finally {
        s.db.close();
    }
});
test('model and source consumption rates are isolated; audit failure restores inspection', () => {
    const s = setup();
    try {
        s.load();
        s.configure('simulation');
        s.store.adjustStock(actor, { locationId: 'loc', model: 'Mini', source: 'simulation', paperDelta: 30, ribbonDelta: 60, reason: 'virtual stock' });
        s.store.replace(actor, { deviceId: 'dev', source: 'simulation', paper: 30, ribbon: 60, reason: 'virtual load' }, 100);
        s.store.configure(actor, { model: 'Classic', source: 'device', paperCapacity: 20, ribbonCapacity: 30, paperPerCopy: 2, ribbonPerCopy: 3, lowThresholdPercent: 10 });
        s.db.exec("INSERT INTO devices(id,workspace_id,location_id,name,serial,model,created_at) VALUES ('other','ws','loc','Classic','T','Classic',1)");
        s.store.inspect(actor, { deviceId: 'other', source: 'device', paper: 19, ribbon: 30, reason: 'count' }, 100);
        assert.equal(s.store.detail(actor, 'other', 'device', 1000).availableCopies, 9);
        assert.equal(s.store.report('ws', {model:'Classic'}, null).history.some(h=>h.deviceId==='dev'), false);
        s.store.ingestPrint({ id: 'dev', workspaceId: 'ws' }, { id: 'sim', operationId: 'same', orderId: 'o', status: 'succeeded', occurredAt: 150 }, 'simulation', 110, 150);
        assert.equal(s.store.detail(actor, 'dev', 'simulation', 1000).availableCopies, 29);
        assert.equal(s.detail().availableCopies, 100);
        s.print('same', 150);
        assert.equal(s.detail().availableCopies, 99);
        s.breakAudit();
        assert.throws(() => s.store.inspect(actor, { deviceId: 'dev', source: 'device', paper: 1, ribbon: 2, reason: 'count' }, 200), /audit/);
        assert.equal(s.detail().availableCopies, 99);
    }
    finally {
        s.db.close();
    }
});
test('ownership generation invalidates loads even when locations and timestamps match', () => {
    const s = setup();
    try {
        s.db.exec("INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) VALUES ('dev','ws','loc','Booth','S',0)");
        s.load();
        s.db.exec("UPDATE device_ownership_history SET end_at=0 WHERE device_id='dev'; INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) VALUES ('dev','ws','loc','Booth','S',0)");
        assert.equal(s.detail().availableCopies, null);
        s.store.inspect(actor, { deviceId: 'dev', source: 'device', paper: 25, ribbon: 50, reason: 'new custody count' }, 200);
        assert.equal(s.detail().availableCopies, 25);
    }
    finally {
        s.db.close();
    }
});
test('ignored cross-workspace load report retains historical scope', () => {
    const s = setup();
    try {
        s.load();
        const loadId = s.detail().loadId!;
        s.db.exec("INSERT INTO workspaces VALUES ('newws','New');INSERT INTO locations(id,workspace_id,name,address) VALUES ('newloc','newws','New','');UPDATE devices SET workspace_id='newws',location_id='newloc',ownership_started_at=300 WHERE id='dev'");
        s.store.ingestReport({ id: 'dev', workspaceId: 'newws' }, { id: 'old', loadId, sequence: 1, paperRemaining: 10, ribbonRemaining: 20, printCounter: 90, occurredAt: 200 }, 'device', 400);
        assert.equal(s.store.report('newws', {}, null, 500).history.length, 0);
        assert.ok(s.store.report('ws', {}, null, 500).history.some(h => h.reason === 'load mismatch'));
    }
    finally {
        s.db.close();
    }
});
test('success with only waste count still estimates one printed copy; deleted devices reject edits', () => {
    const s = setup();
    try {
        s.load();
        s.print('waste-only', 200, { wastedCopies: 2 });
        assert.equal(s.detail().availableCopies, 97);
        assert.equal(s.detail().confidence, 'estimated');
        s.db.exec("UPDATE devices SET deleted_at=300 WHERE id='dev'");
        assert.throws(() => s.store.inspect(actor, { deviceId: 'dev', source: 'device', paper: 1, ribbon: 2, reason: 'count' }, 400), /not found/i);
    }
    finally {
        s.db.close();
    }
});
test('low reminders reopen one load alert and replacement resolves retired load', () => {
    const s = setup();
    try {
        s.load();
        const inspect = (paper: number, now: number) => s.store.inspect(actor, { deviceId: 'dev', source: 'device', paper, ribbon: paper * 2, reason: 'count' }, now);
        inspect(10, 200);
        const id = s.detail().alerts[0].id;
        inspect(50, 210);
        inspect(10, 220);
        assert.equal(s.detail().alerts.length, 1);
        assert.equal(s.detail().alerts[0].id, id);
        assert.equal(s.detail().alerts[0].status, 'open');
        s.store.replace(actor, { deviceId: 'dev', source: 'device', paper: 100, ribbon: 200, reason: 'new load' }, 300);
        assert.equal(s.detail().alerts[0].status, 'resolved');
    }
    finally {
        s.db.close();
    }
});
