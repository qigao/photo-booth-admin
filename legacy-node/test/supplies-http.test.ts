import { test } from 'node:test';
import {randomUUID} from 'node:crypto';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';

test('supplies HTTP isolates scope/source, requires CSRF, escapes evidence and manages stock through dialogs', async () => {
  const store = new PlatformStore(':memory:'), workspace = store.createWorkspace('Supplies');
  const owner = store.createUser({ email: 'supplies-owner@test.com', passwordHash: 'unused', workspaceId: workspace.id, role: 'admin' });
  const staff = store.createUser({ email: 'supplies-staff@test.com', passwordHash: 'unused', workspaceId: workspace.id, role: 'viewer' });
  const viewer = store.createUser({ email: 'supplies-viewer@test.com', passwordHash: 'unused', workspaceId: workspace.id, role: 'viewer' });
  const a = store.devices.addLocation(owner, { name: 'Accessible location' }), b = store.devices.addLocation(owner, { name: 'Hidden location' });
  store.memberships.setMember(owner, staff.id, 'operations', [a.id]);
  const device = store.devices.register(owner, { name: '<script>alert(1)</script>', serial: 'supplies-a', model: 'Mini', locationId: a.id });
  const hidden = store.devices.register(owner, { name: 'Hidden booth', serial: 'supplies-b', model: 'Mini', locationId: b.id });
  const server = createApp({ store }).listen(0, '127.0.0.1'); await once(server, 'listening');
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const sessions = { owner: store.createSession(owner.id), staff: store.createSession(staff.id), viewer: store.createSession(viewer.id) };
  const request = (path: string, body?: Record<string, string>, role: keyof typeof sessions = 'staff') => {
    const session = sessions[role];
    if(body&&(path==='/supplies/stock'||/\/supplies\/(replace|inspect)$/.test(path))){
      const action=path==='/supplies/stock'?'stock':path.endsWith('/replace')?'replace':'inspect',actor=role==='owner'?owner:role==='viewer'?viewer:staff;
      try{body={...body,requestKey:randomUUID(),expectedState:store.supplies.manualState(actor,action,{...body,deviceId:path.split('/')[2]})};}catch{body={...body,requestKey:randomUUID(),expectedState:''};}
    }
    return fetch(base + path, { redirect: 'manual', method: body ? 'POST' : 'GET', headers: { Cookie: `frame_session=${session.token}`, ...(body ? { 'Content-Type': 'application/x-www-form-urlencoded' } : {}) }, body: body ? new URLSearchParams({ _csrf: session.csrf, ...body }) : undefined });
  };
  const profile = { model: 'Mini', source: 'device', paperCapacity: '100', ribbonCapacity: '80', paperPerCopy: '1', ribbonPerCopy: '1', lowThresholdPercent: '20' };
  const stock = { locationId: a.id, model: 'Mini', source: 'device', paperDelta: '200', ribbonDelta: '160', reason: '<img src=x onerror=alert(1)>' };
  const path = `/devices/${device.id}/supplies`;
  try {
    assert.equal((await request('/supplies')).status, 200);
    const initial = await (await request(path)).text();
    assert.match(initial, /Unknown/); assert.match(initial, /PHYSICAL/); assert.match(initial, /&lt;script&gt;/); assert.doesNotMatch(initial, /<script>alert/);
    assert.match(initial, /<dialog/); assert.match(initial, /paper sheets/i); assert.match(initial, /ribbon print cycles/i);
    assert.doesNotMatch(await (await request('/supplies')).text(), /Hidden location|Hidden booth/);
    assert.equal((await request(`/devices/${hidden.id}/supplies`)).status, 404);
    assert.equal((await request('/supplies', undefined, 'viewer')).status, 403);
    assert.equal((await request('/supplies/stock', stock, 'viewer')).status, 403);
    assert.equal((await request('/supplies?source=invalid')).status, 422);
    assert.equal((await request('/supplies?source=device&source=simulation')).status, 422);
    assert.match(await (await request('/supplies?model=NoMatchingModel')).text(), /No devices match these filters/);
    assert.doesNotMatch(await (await request('/supplies?locationId='+b.id)).text(), /Hidden location|Hidden booth/);
    assert.equal((await request('/supplies/profiles', profile)).status, 403);
    assert.equal((await request('/supplies/profiles', { ...profile, _csrf: 'bad' }, 'owner')).status, 403);
    assert.equal((await request('/supplies/profiles', { ...profile, source: 'invalid' }, 'owner')).status, 422);
    assert.equal((await request('/supplies/profiles', profile, 'owner')).status, 303);
    assert.equal((await request('/supplies/stock', { ...stock, locationId: b.id })).status, 403);
    assert.equal((await request('/supplies/stock', stock)).status, 303);
    assert.equal((await request('/supplies/stock', { ...stock, paperDelta: '-201' })).status, 422);
    const stockAfterRejected = store.supplies.report(workspace.id, { source: 'device' }, [a.id]).inventory[0]!;
    assert.equal(stockAfterRejected.paper, 200); assert.equal(stockAfterRejected.ribbon, 160);
    assert.equal((await request(path + '/replace', { source: 'device', paper: '100', ribbon: '80', reason: 'Fresh load' })).status, 303);
    const firstLoad = store.supplies.detail(owner, device.id, 'device').loadId;
    let page = await (await request(path)).text(); assert.match(page, /80/); assert.match(page, /manual/i);
    assert.equal((await request(path + '/inspect', { source: 'device', paper: '30', ribbon: '15', reason: 'Counted inventory' })).status, 303);
    page = await (await request(path)).text(); assert.match(page, /Low supplies/); assert.match(await (await request(path+'?view=history')).text(), /Counted inventory/);
    const dashboard = await (await request('/supplies?view=history')).text(); assert.match(dashboard, /&lt;img/); assert.doesNotMatch(dashboard, /<img src=x/);
    const simulated = await (await request(path + '?source=simulation')).text(); assert.match(simulated, /Records/); assert.match(simulated, /Unknown/); assert.doesNotMatch(simulated, /Counted inventory/);
    assert.doesNotMatch(page, /mqttPassword|credentialHash|passwordHash/);
    assert.equal((await request(path + '/replace', { source: 'device', paper: '', ribbon: '10', reason: 'Missing number' })).status, 422);
    assert.equal((await request(path + '/inspect', { source: 'PHYSICAL', paper: '1', ribbon: '1', reason: 'Invalid source' })).status, 422);
    assert.equal((await request(path + '/replace', { source: 'device', paper: '100', ribbon: '80', reason: 'Second generation' })).status, 303);
    const current = store.supplies.detail(owner, device.id, 'device'); assert.notEqual(current.loadId, firstLoad);
    assert.ok(current.loadId); assert.ok(current.observedAt);
    store.supplies.ingestReport(device, { id: 'ui-counted', loadId: current.loadId, sequence: 1, paperRemaining: 90, ribbonRemaining: 70, printCounter: 10, occurredAt: current.observedAt + 1 }, 'device');
    store.supplies.ingestReport(device, { id: 'ui-reset', loadId: current.loadId, sequence: 2, paperRemaining: 95, ribbonRemaining: 75, printCounter: 1, occurredAt: current.observedAt + 2 }, 'device');
    const uncertain = await (await request(path)).text(); assert.match(uncertain, /Uncertain — inspect supplies/); assert.match(await (await request(path+'?view=history')).text(), /counter reset/);
    assert.match(uncertain, /<td>Unknown<\/td><td>Unknown<\/td><td>Unknown/);
    store.supplies.ingestReport(device, { id: 'ui-old-load', loadId: firstLoad!, sequence: 3, paperRemaining: 100, ribbonRemaining: 80, printCounter: 11, occurredAt: current.observedAt + 3 }, 'device');
    assert.match(await (await request(path+'?view=history')).text(), /load mismatch/);
    store.memberships.setMember(owner, staff.id, 'operations', [b.id]);
    assert.equal((await request(path)).status, 404);
    assert.ok([403, 404].includes((await request(path + '/inspect', { source: 'device', paper: '1', ribbon: '1', reason: 'Revoked' })).status));
  } finally { await new Promise<void>(resolve => server.close(() => resolve())); store.close(); }
});
