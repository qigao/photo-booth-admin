import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openDatabase } from '../src/database.js';
import { ConfigurationStore, parseConfiguration, type Configuration } from '../src/configuration.js';
import type { User } from '../src/types.js';
const actor: User = { id: 'op', email: 'op@example.com', workspaceId: 'ws', workspaceName: 'Shop', role: 'admin' };
const config: Configuration = { currency: 'CNY', packages: [{ id: 'standard', name: 'Standard', priceMinor: 1000, copies: 2 }], timezone: 'Asia/Shanghai', weeklyHours: Array(7).fill(null), captureCountdownSeconds: 3, printEnabled: true };
function setup() { const db = openDatabase(':memory:'); db.exec(`INSERT INTO workspaces VALUES ('ws','Shop'); INSERT INTO locations(id,workspace_id,name,address) VALUES ('loc','ws','Shop',''),('next','ws','Next',''); INSERT INTO devices(id,workspace_id,location_id,name,serial,model,created_at,credential_status,config_capabilities_json) VALUES ('dev','ws','loc','Booth','S','Mini',1,'active','["config-apply","config-rollback"]');`); let denied = false; const store = new ConfigurationStore(db, (_a, _p, loc) => { if (denied && !loc)
    throw Error('denied'); }, () => { }); const draft = (locationId: string | null = null, c = config) => store.saveDraft(actor, { locationId, source: 'device', config: c, reason: 'pricing' }); const publish = (locationId: string | null = null, c = config, now = 100) => { const d = draft(locationId, c); return store.publish(actor, d.id, d.revision, store.preview(actor, d.id).expectedVersionId, now); }; return { db, store, draft, publish, deny: () => { denied = true; } }; }
test('rejects secrets and invalid bounded configuration', () => { assert.throws(() => parseConfiguration({ ...config, password: 'secret' })); assert.throws(() => parseConfiguration({ ...config, packages: [{ ...config.packages[0], priceMinor: 1.1 }] })); assert.throws(() => parseConfiguration({ ...config, weeklyHours: Array(7).fill({ start: 900, end: 100 }) })); });
test('revision conflicts, immutable versions, inherited defaults and explicit overrides', () => { const s = setup(); try {
    const first = s.publish();
    const draft = s.draft();
    s.store.saveDraft(actor, { ...draft, id: draft.id, revision: draft.revision, reason: 'edit' });
    assert.throws(() => s.store.publish(actor, draft.id, draft.revision, first.version.id), /revision/i);
    const override = s.publish('loc', { ...config, currency: 'USD' }, 110);
    s.publish(null, { ...config, currency: 'EUR' }, 120);
    assert.equal(s.store.report(actor, null, 'device').devices[0].desiredVersionId, override.version.id);
    assert.throws(() => s.db.prepare('UPDATE configuration_versions SET payload=? WHERE id=?').run('{}', first.version.id), /immutable/i);
    s.deny();
    assert.throws(() => s.draft(), /denied/);
}
finally {
    s.db.close();
} });
test('forward and monotonic receipts enforce expiry source custody and immutable pricing', () => { const s = setup(); try {
    const p = s.publish();
    const dep = p.deployments[0], d = { id: 'dev', workspaceId: 'ws' };
    assert.equal(s.store.forward(d, 'simulation', dep.id, 110), null);
    assert.ok(s.store.forward(d, 'device', dep.id, 110));
    const receipt = { deploymentId: dep.id, versionId: p.version.id, expectedVersionId: null, sequence: 2, status: 'applied' as const, occurredAt: 120 };
    assert.equal(s.store.receipt(d, receipt, 'device', 120), true);
    assert.equal(s.store.receipt(d, { ...receipt, sequence: 1, status: 'acknowledged' }, 'device', 121), false);
    assert.equal(s.store.snapshotForOrder(d, 'device', { versionId: p.version.id, packageId: 'standard' }, 125)?.priceMinor, 1000);
    s.publish(null, { ...config, packages: [{ ...config.packages[0], priceMinor: 2000 }] }, 130);
    assert.equal(s.store.snapshotForOrder(d, 'device', { versionId: p.version.id, packageId: 'standard' }, 125)?.priceMinor, 1000);
    s.db.exec("UPDATE devices SET ownership_started_at=140 WHERE id='dev'");
    assert.equal(s.store.snapshotForOrder(d, 'device', { versionId: p.version.id, packageId: 'standard' }, 150), null);
}
finally {
    s.db.close();
} });
test('superseded retry, unsupported rollback, expiry and credentials cannot activate', () => { const s = setup(); try {
    const a = s.publish();
    const b = s.publish(null, { ...config, currency: 'USD' }, 110);
    assert.throws(() => s.store.retry(actor, a.deployments[0].id, 120), /supersed|binding/i);
    s.db.exec("UPDATE devices SET config_capabilities_json='[\"config-apply\"]' WHERE id='dev'");
    assert.throws(() => s.store.rollback(actor, b.deployments[0].id, a.version.id, 120), /rollback/i);
    const d = { id: 'dev', workspaceId: 'ws' };
    assert.equal(s.store.forward(d, 'device', b.deployments[0].id, b.deployments[0].expiresAt + 1), null);
    const c = s.publish(null, config, 200);
    s.db.exec("UPDATE devices SET credential_version=1 WHERE id='dev'");
    assert.equal(s.store.forward(d, 'device', c.deployments[0].id, 210), null);
}
finally {
    s.db.close();
} });
test('explicit inherit requires publish and stale default cannot silently replace reviewed content', () => { const s = setup(); try {
    const first = s.publish();
    s.publish('loc', { ...config, currency: 'USD' }, 110);
    const d = s.store.saveDraft(actor, { locationId: 'loc', source: 'device', config, reason: 'inherit', inherit: true });
    const preview = s.store.preview(actor, d.id);
    assert.equal(s.store.report(actor, null, 'device').devices[0].desiredVersionId === first.version.id, false);
    s.publish(null, { ...config, currency: 'EUR' }, 120);
    assert.throws(() => s.store.publish(actor, d.id, d.revision, preview.expectedVersionId, 130), /default changed/i);
    const refreshed = s.store.saveDraft(actor, { ...d, revision: d.revision });
    s.store.publish(actor, refreshed.id, refreshed.revision, preview.expectedVersionId, 140);
    assert.equal(s.store.report(actor, null, 'device').bindings.filter(b => b.locationId === 'loc').length, 0);
    assert.equal(s.store.report(actor, null, 'device').devices[0].desiredVersionId, s.store.report(actor, null, 'device').bindings.find(b => b.locationId === null)?.versionId);
}
finally {
    s.db.close();
} });
test('queued is not sent; wrong CAS, expired and unauthorised receipts never confirm', () => { const s = setup(); try {
    const p = s.publish(), dep = p.deployments[0], device = { id: 'dev', workspaceId: 'ws' };
    assert.ok(s.store.command(device, 'device', dep.id, 110));
    assert.equal(s.store.report(actor, null, 'device').deployments[0].status, 'queued');
    const e = { deploymentId: dep.id, versionId: p.version.id, expectedVersionId: null, sequence: 1, status: 'applied' as const, occurredAt: 120 };
    assert.equal(s.store.receipt(device, e, 'device', 120), false);
    s.store.forward(device, 'device', dep.id, 115);
    assert.equal(s.store.receipt(device, { ...e, expectedVersionId: 'forged' }, 'device', 120), false);
    s.deny();
    assert.equal(s.store.receipt(device, e, 'device', 120), false);
    assert.equal(s.store.expire(dep.expiresAt), 1);
    assert.equal(s.store.receipt(device, { ...e, occurredAt: dep.expiresAt - 1 }, 'device', dep.expiresAt + 1), false);
    assert.equal(s.store.report(actor, null, 'device').devices[0].confirmedVersionId, null);
}
finally {
    s.db.close();
} });
test('supported rollback preserves binding and cannot resurrect superseded rollback retry', () => { const s = setup(); try {
    const device = { id: 'dev', workspaceId: 'ws' }, first = s.publish();
    const apply = (p: ReturnType<typeof s.publish>, at: number) => { const d = p.deployments[0]; s.store.forward(device, 'device', d.id, at); assert.equal(s.store.receipt(device, { deploymentId: d.id, versionId: p.version.id, expectedVersionId: d.expectedVersionId, sequence: 1, status: 'applied', occurredAt: at + 1 }, 'device', at + 1), true); };
    apply(first, 101);
    const second = s.publish(null, { ...config, currency: 'USD' }, 110);
    apply(second, 111);
    const rollback = s.store.rollback(actor, second.deployments[0].id, first.version.id, 120);
    assert.equal(rollback.bindingVersionId, second.version.id);
    assert.equal(s.store.forward(device, 'device', rollback.id, 121)?.rollback, true);
    assert.equal(s.store.receipt(device, { deploymentId: rollback.id, versionId: first.version.id, expectedVersionId: second.version.id, sequence: 1, status: 'applied', occurredAt: 122 }, 'device', 122), true);
    assert.equal(s.store.report(actor, null, 'device').devices[0].confirmedVersionId, first.version.id);
    assert.equal(s.store.report(actor, null, 'device').devices[0].desiredVersionId, second.version.id);
    s.publish(null, { ...config, currency: 'EUR' }, 130);
    assert.throws(() => s.store.retry(actor, rollback.id, 140), /superseded/i);
}
finally {
    s.db.close();
} });
test('audit failure rolls back publication and receipt participates in caller transaction', () => { const s = setup(); try {
    const broken = new ConfigurationStore(s.db, () => { }, () => { throw Error('audit failed'); });
    const draft = s.draft();
    assert.throws(() => broken.publish(actor, draft.id, draft.revision, null, 100), /audit failed/);
    assert.equal(s.store.report(actor, null, 'device').versions.length, 0);
    const p = s.store.publish(actor, draft.id, draft.revision, null, 100), d = p.deployments[0], device = { id: 'dev', workspaceId: 'ws' };
    s.store.forward(device, 'device', d.id, 110);
    s.db.exec('BEGIN IMMEDIATE');
    assert.equal(s.store.receipt(device, { deploymentId: d.id, versionId: p.version.id, expectedVersionId: null, sequence: 1, status: 'applied', occurredAt: 120 }, 'device', 120), true);
    s.db.exec('ROLLBACK');
    assert.equal(s.store.report(actor, null, 'device').devices[0].confirmedVersionId, null);
}
finally {
    s.db.close();
} });

test('observed firmware heartbeat does not replace confirmed application evidence',()=>{const s=setup();try{const p=s.publish(),dep=p.deployments[0],device={id:'dev',workspaceId:'ws'};s.store.forward(device,'device',dep.id,110);s.db.prepare('UPDATE devices SET config_version=? WHERE id=?').run(p.version.id,device.id);assert.equal(s.store.report(actor,null,'device').devices[0].confirmedVersionId,null);assert.equal(s.store.receipt(device,{deploymentId:dep.id,versionId:p.version.id,expectedVersionId:null,sequence:1,status:'applied',occurredAt:120},'device',120),true);}finally{s.db.close();}});

test('package IDs match telemetry slugs while display names retain Unicode', () => {
    for (const id of ['two words', '照片', 'standard.v2', ' standard', 'standard ', '', 'a'.repeat(65)]) {
        assert.throws(() => parseConfiguration({ ...config, packages: [{ ...config.packages[0], id }] }), /package id/i);
    }
    const parsed = parseConfiguration({ ...config, packages: [{ ...config.packages[0], id: 'Standard_v2-1', name: '照片 <Family>' }] });
    assert.equal(parsed.packages[0].id, 'Standard_v2-1');
    assert.equal(parsed.packages[0].name, '照片 <Family>');
});

test('local override removal preserves local publication authority through dispatch receipt and retry', () => {
    const s = setup();
    try {
        s.publish();
        s.publish('loc', { ...config, currency: 'USD' }, 110);
        s.deny();
        const draft = s.store.saveDraft(actor, { locationId: 'loc', source: 'device', config, reason: 'inherit workspace', inherit: true });
        const published = s.store.publish(actor, draft.id, draft.revision, s.store.preview(actor, draft.id).expectedVersionId, 120);
        const deployment = published.deployments[0], device = { id: 'dev', workspaceId: 'ws' };
        assert.ok(s.store.forward(device, 'device', deployment.id, 121));
        assert.equal(s.store.receipt(device, { deploymentId: deployment.id, versionId: deployment.versionId, expectedVersionId: deployment.expectedVersionId, sequence: 1, status: 'failed', occurredAt: 122 }, 'device', 122), true);
        assert.ok(s.store.retry(actor, deployment.id, 123));
    } finally { s.db.close(); }
});

test('authorized empty locations retain drafts versions and original deployment history', () => {
    const s = setup();
    try {
        const published = s.publish('loc');
        const emptyDraft = s.draft('next');
        s.db.exec("UPDATE devices SET location_id='next',ownership_started_at=110 WHERE id='dev'");
        const local = s.store.report(actor, ['loc'], 'device');
        assert.equal(local.devices.length, 0);
        assert.ok(local.deployments.some(d => d.id === published.deployments[0].id));
        assert.ok(local.versions.some(v => v.id === published.version.id));
        s.db.exec("UPDATE devices SET deleted_at=120 WHERE id='dev'");
        assert.ok(s.store.report(actor, ['next'], 'device').drafts.some(d => d.id === emptyDraft.id));
        const denied = new ConfigurationStore(s.db, () => { throw Error('revoked'); }, () => {});
        assert.equal(denied.report(actor, ['loc'], 'device').deployments.length, 0);
    } finally { s.db.close(); }
});

test('ephemeral simulation requires current server lease authorization and rechecks revocation', () => {
    const s = setup();
    try {
        s.db.exec("UPDATE devices SET credential_status='not-issued',observation_source='simulation' WHERE id='dev'");
        const draft = s.store.saveDraft(actor, { locationId: null, source: 'simulation', config, reason: 'lease simulation' });
        const published = s.store.publish(actor, draft.id, draft.revision, null, 100);
        const dep = published.deployments[0], device = { id: 'dev', workspaceId: 'ws' };
        assert.equal(s.store.command(device, 'simulation', dep.id, 110), null);
        let authorized = true;
        s.store.setSimulationAuthorizer(id => id === device.id && authorized);
        assert.ok(s.store.command(device, 'simulation', dep.id, 110));
        assert.ok(s.store.forward(device, 'simulation', dep.id, 111));
        authorized = false;
        const event = { deploymentId: dep.id, versionId: dep.versionId, expectedVersionId: dep.expectedVersionId, sequence: 1, status: 'applied' as const, occurredAt: 112 };
        assert.equal(s.store.receipt(device, event, 'simulation', 112), false);
        authorized = true;
        assert.equal(s.store.receipt(device, event, 'simulation', 113), true);
        s.db.exec("UPDATE devices SET observation_source='device' WHERE id='dev'");
        const physical = s.publish(null, config, 120);
        assert.equal(s.store.command(device, 'device', physical.deployments[0].id, 121), null);
    } finally { s.db.close(); }
});

test('explicit retry rebases CAS on fresh same-source observed firmware without rewriting confirmed history', () => {
    const s = setup();
    try {
        const first = s.publish(), device = { id: 'dev', workspaceId: 'ws' }, firstDep = first.deployments[0];
        s.store.forward(device, 'device', firstDep.id, 101);
        assert.equal(s.store.receipt(device, { deploymentId: firstDep.id, versionId: first.version.id, expectedVersionId: null, sequence: 1, status: 'applied', occurredAt: 102 }, 'device', 105), true);
        s.db.exec("UPDATE devices SET config_version='reboot-default',last_seen_at=104 WHERE id='dev'");
        const stale = s.publish(null, { ...config, currency: 'USD' }, 110);
        assert.equal(stale.deployments[0].expectedVersionId, first.version.id);
        s.db.exec("UPDATE devices SET last_seen_at=115 WHERE id='dev'");
        assert.equal(s.store.forward(device, 'device', stale.deployments[0].id, 116), null);
        const retry = s.store.retry(actor, stale.deployments[0].id, 120);
        assert.equal(retry.expectedVersionId, 'reboot-default');
        assert.equal(s.store.report(actor, null, 'device').devices[0].confirmedVersionId, first.version.id);
        assert.ok(s.store.forward(device, 'device', retry.id, 121));
        assert.equal(s.store.receipt(device, { deploymentId: retry.id, versionId: retry.versionId, expectedVersionId: 'reboot-default', sequence: 1, status: 'applied', occurredAt: 122 }, 'device', 123), true);
        s.db.exec("UPDATE devices SET config_version='other-source',last_seen_at=130,observation_source='simulation' WHERE id='dev'");
        const after = s.publish(null, config, 140);
        assert.equal(after.deployments[0].expectedVersionId, retry.versionId);
    } finally { s.db.close(); }
});


test('deployment authority stores identity only, never credential-bearing actor extras',()=>{
 const s=setup();try{
  const draft=s.draft();const actorWithSecret={...actor,passwordHash:'DO-NOT-PERSIST-HASH'};
  s.store.publish(actorWithSecret,draft.id,draft.revision,null,100);
  const payload=String(s.db.prepare('SELECT payload FROM configuration_deployments LIMIT 1').get()!.payload);
  assert.equal(payload.includes('DO-NOT-PERSIST-HASH'),false);
 }finally{s.db.close();}
});
