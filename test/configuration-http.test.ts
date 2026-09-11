import { test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';

test('configuration HTTP scopes reads and validates typed modal actions, CSRF and revisions', async () => {
  const store = new PlatformStore(':memory:'), workspace = store.createWorkspace('Configuration');
  const owner = store.createUser({ email: 'config-owner@test.com', passwordHash: 'unused', workspaceId: workspace.id, role: 'admin' });
  const staff = store.createUser({ email: 'config-staff@test.com', passwordHash: 'unused', workspaceId: workspace.id, role: 'viewer' });
  const a = store.devices.addLocation(owner, { name: 'Accessible location' }), b = store.devices.addLocation(owner, { name: 'Hidden location' });
  store.memberships.setMember(owner, staff.id, 'operations', [a.id]);
  store.devices.register(owner, { name: '<script>alert(1)</script>', serial: 'config-a', model: 'Mini', locationId: a.id });
  store.devices.register(owner, { name: 'Hidden booth', serial: 'config-b', model: 'Mini', locationId: b.id });
  const server = createApp({ store }).listen(0, '127.0.0.1'); await once(server, 'listening');
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const sessions = { owner: store.createSession(owner.id), staff: store.createSession(staff.id) };
  const request = (path: string, body?: Record<string, string> | URLSearchParams, role: keyof typeof sessions = 'staff') => {
    const session = sessions[role], form = body instanceof URLSearchParams ? body : body ? new URLSearchParams({ _csrf: session.csrf, ...body }) : undefined;
    return fetch(base + path, { redirect: 'manual', method: body ? 'POST' : 'GET', headers: { Cookie: `frame_session=${session.token}`, ...(body ? { 'Content-Type': 'application/x-www-form-urlencoded' } : {}) }, body: form });
  };
  const form: Record<string,string> = { source:'device', locationId:a.id, reason:'Initial prices', currency:'CNY', timezone:'Asia/Shanghai', countdownSeconds:'3', printEnabled:'true', package0Id:'standard', package0Name:'<img src=x onerror=alert(1)>', package0PriceMinor:'2500', package0Copies:'2' };
  for(let i=0;i<7;i++) { form[`day${i}Start`]='09:00'; form[`day${i}End`]='18:00'; }
  try {
    assert.equal((await fetch(base+'/configuration',{redirect:'manual'})).status,303);
    assert.equal((await request('/configuration?deviceId=missing')).status,404);
    assert.equal((await request('/configuration?deviceId=a&deviceId=b')).status,422);
    const hidden=store.devices.list(workspace.id).find(d=>d.serial==='CONFIG-B')!;
    assert.equal((await request('/configuration?deviceId='+hidden.id)).status,404);
    const page = await (await request('/configuration')).text();
    assert.match(page, /<dialog/); assert.match(page,/Opening hours/); assert.doesNotMatch(page,/Hidden booth|Hidden location|passwordHash|mqttPassword/);
    assert.equal((await request('/configuration?source=device&source=simulation')).status,422);
    assert.equal((await request('/configuration/drafts',{...form,_csrf:'bad'})).status,403);
    assert.equal((await request('/configuration/drafts',{...form,locationId:''})).status,403);
    assert.equal((await request('/configuration/drafts',{...form,locationId:b.id})).status,403);
    const duplicate = new URLSearchParams({_csrf:sessions.staff.csrf,...form}); duplicate.append('currency','USD');
    assert.equal((await request('/configuration/drafts',duplicate)).status,422);
    assert.equal((await request('/configuration/drafts',{...form,package0PriceMinor:'2.5'})).status,422);
    const saved = await request('/configuration/drafts',form); assert.equal(saved.status,303);
    const draftUrl = saved.headers.get('location')!;
    const draftPage = await (await request(draftUrl)).text();
    assert.match(draftPage,/&lt;img/); assert.doesNotMatch(draftPage,/<img src=x/); assert.match(draftPage,/Affected devices/); assert.match(draftPage,/&lt;script&gt;/);
    const draftId = new URL(draftUrl,base).searchParams.get('draft')!;
    assert.ok(draftId);
    assert.equal((await request(`/configuration/drafts/${draftId}/publish`,{revision:'0',expectedVersionId:''})).status,409);
    assert.equal((await request(`/configuration/drafts/${draftId}/publish`,{revision:'1',expectedVersionId:''})).status,303);
    const published = await (await request('/configuration')).text(); assert.match(published,/failed|queued/); assert.match(published,/Published versions/); assert.match(published,/Retry/);
    assert.equal((await request(`/configuration/drafts/${draftId}/publish`,{revision:'1',expectedVersionId:''})).status,404);
    const report=store.configuration.report(staff,[a.id],'device'), deployment=report.deployments[0]!;
    assert.match(published,/required configuration capability/);
    assert.doesNotMatch(published,/>Rollback<\/button>/);assert.match(published,/Rollback unavailable/);assert.doesNotMatch(published,/id="rollback-0"/);
    assert.equal((await request(`/configuration/deployments/${deployment.id}/rollback`,{targetVersionId:deployment.versionId})).status,422);
    assert.equal((await request(`/configuration/deployments/${deployment.id}/retry`,{})).status,303);
    assert.equal((await request(`/configuration/deployments/${deployment.id}/retry`,{})).status,409);
    const next=await request('/configuration/drafts',{...form,reason:'Second draft'});
    const nextId=new URL(next.headers.get('location')!,base).searchParams.get('draft')!;
    assert.equal((await request('/configuration/drafts',{...form,id:nextId,revision:'0'})).status,409);
    assert.equal((await request(`/configuration/drafts/${nextId}/publish`,{revision:'1',expectedVersionId:''})).status,409);
    assert.doesNotMatch(await (await request('/configuration?source=simulation')).text(),/&lt;img|Initial prices/);
    store.memberships.setMember(owner,staff.id,'viewer',[a.id]);
    assert.equal((await request('/configuration')).status,200);
    assert.equal((await request('/configuration/drafts',form)).status,403);
  } finally { await new Promise<void>(resolve=>server.close(()=>resolve())); store.close(); }
});
