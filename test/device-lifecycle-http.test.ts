import { test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';

test('device lifecycle renders scoped native dialogs and enforces CSRF and required reasons', async () => {
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('Dealer');
  const owner = store.createUser({ email:'lifecycle-owner@test.com', passwordHash:'unused', workspaceId:workspace.id, role:'admin' });
  const staff = store.createUser({ email:'lifecycle-staff@test.com', passwordHash:'unused', workspaceId:workspace.id, role:'viewer' });
  const a = store.devices.addLocation(owner,{name:'Allowed shop'}), b = store.devices.addLocation(owner,{name:'Hidden shop'});
  const device = store.devices.register(owner,{name:'Allowed booth',serial:'LIFECYCLE-A',model:'Mini',locationId:a.id});
  const hidden = store.devices.register(owner,{name:'Secret booth',serial:'LIFECYCLE-B',model:'Mini',locationId:b.id});
  store.memberships.setMember(owner,staff.id,'viewer',[a.id]);
  const server = createApp({store}).listen(0,'127.0.0.1'); await once(server,'listening');
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const session = store.createSession(owner.id), staffSession = store.createSession(staff.id);
  const request = (path:string,body?:Record<string,string>,asStaff=false) => {
    const auth = asStaff ? staffSession : session;
    return fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${auth.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:auth.csrf,...body}):undefined});
  };
  try {
    const response = await request(`/devices/${device.id}/lifecycle`);
    assert.equal(response.status,200);
    const html = await response.text();
    assert.match(html,/<dialog id="lifecycle-delivery"/);
    assert.match(html,/name="reason" required/);
    assert.match(html,/Simulation cannot activate/);
    assert.doesNotMatch(html,/name="platformOverride"/);
    assert.equal((await request(`/devices/${hidden.id}/lifecycle`,undefined,true)).status,403);
    assert.equal((await request(`/devices/${device.id}/lifecycle/delivery`,{reason:'Received',_csrf:'invalid'})).status,403);
    assert.equal((await request(`/devices/${device.id}/lifecycle/delivery`,{reason:''})).status,422);
    assert.equal((await request(`/devices/${device.id}/lifecycle/delivery`,{reason:'Received'},true)).status,403);
    assert.equal((await request(`/devices/${device.id}/lifecycle/delivery`,{reason:'Received'})).status,303);
    assert.equal((await request('/device-transfers')).status,404);
    assert.equal((await request('/device-transfers/')).status,404);
    assert.doesNotMatch(html,/href="\/device-transfers"|Transfer inbox/);
  } finally { await new Promise<void>(resolve=>server.close(()=>resolve())); store.close(); }
});

test('transfer HTTP keeps participant history after cutover and requires an explicit fresh platform override', async () => {
  const store = new PlatformStore(':memory:');
  const source = store.createWorkspace('Source'), target = store.createWorkspace('Destination'), outsider = store.createWorkspace('Unrelated');
  const owner = store.createUser({email:'transfer-source@test.com',passwordHash:'unused',workspaceId:source.id,role:'admin'});
  const receiver = store.createUser({email:'transfer-target@test.com',passwordHash:'unused',workspaceId:target.id,role:'admin'});
  const other = store.createUser({email:'transfer-other@test.com',passwordHash:'unused',workspaceId:outsider.id,role:'admin'});
  const a = store.devices.addLocation(owner,{name:'Source shop'}), b = store.devices.addLocation(receiver,{name:'Target shop'});
  const device = store.devices.register(owner,{name:'Transfer booth',serial:'TRANSFER-HTTP',model:'Mini',locationId:a.id});
  const server = createApp({store}).listen(0,'127.0.0.1'); await once(server,'listening');
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const sessions = [owner,receiver,other].map(actor=>store.createSession(actor.id));
  const request = (who:number,path:string,body?:Record<string,string>) => {
    const auth = sessions[who]!;
    return fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${auth.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:auth.csrf,...body}):undefined});
  };
  try {
    let response = await request(0,`/devices/${device.id}/lifecycle/request`,{targetWorkspaceId:target.id,targetLocationId:b.id,reason:'Dealer handover'});
    assert.equal(response.status,303);
    const path = response.headers.get('location')!;
    assert.equal((await request(2,path)).status,404);
    response = await request(2,'/device-transfers'); assert.equal(response.status,404); assert.doesNotMatch(await response.text(),/Transfer booth/);
    response = await request(1,path); assert.equal(response.status,200); assert.match(await response.text(),/<dialog id="lifecycle-accept"/);
    assert.equal((await request(0,path+'/complete',{reason:'Forged override',platformOverride:'yes'})).status,403);
    assert.equal((await request(1,path+'/accept',{reason:'Accepted'})).status,303);
    assert.equal((await request(0,path+'/complete',{reason:'Physical handover complete'})).status,303);
    assert.equal((await request(0,path)).status,200);
    assert.equal((await request(0,`/devices/${device.id}/lifecycle`)).status,404);
    assert.equal((await request(1,`/devices/${device.id}/lifecycle`)).status,200);
    const second = store.devices.register(owner,{name:'Override booth',serial:'OVERRIDE-HTTP',model:'Mini',locationId:a.id});
    response = await request(0,`/devices/${second.id}/lifecycle/request`,{targetWorkspaceId:target.id,targetLocationId:b.id,reason:'Recovery handover'});
    const overridePath = response.headers.get('location')!;
    store.platform.provision(other.id,'platform_admin');
    response = await request(2,overridePath); assert.equal(response.status,200);
    assert.match(await response.text(),/name="platformOverride" value="yes"/);
    assert.equal((await request(2,overridePath+'/complete',{reason:'No explicit override'})).status,404);
    store.platform.provision(owner.id,'platform_admin');
    store.platform.setRole(owner,other.id,false);
    assert.equal((await request(2,overridePath+'/complete',{reason:'Revoked administrator',platformOverride:'yes'})).status,403);
    store.platform.setRole(owner,other.id,true);
    assert.equal((await request(2,overridePath+'/complete',{reason:'Approved recovery',platformOverride:'yes'})).status,303);
  } finally { await new Promise<void>(resolve=>server.close(()=>resolve())); store.close(); }
});
