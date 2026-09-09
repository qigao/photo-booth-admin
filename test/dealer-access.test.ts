import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { once } from 'node:events';
import WebSocket from 'ws';
import { attachRuntime } from '../src/devices/runtime.js';
import { SimulationService } from '../src/devices/simulation.js';
import { hashPassword } from '../src/auth.js';

test('HTTP location grants restrict fleet, direct access, mutations and immediate revocation', async () => {
  const store = new PlatformStore(':memory:');
  const server = createApp({ store }).listen(0, '127.0.0.1');
  await new Promise<void>(resolve => server.once('listening', resolve));
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  try {
    assert.ok(store.memberships, 'membership authorization must be installed');
    const w = store.createWorkspace('Dealer');
    const owner = store.createUser({ email:'owner@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin' });
    const staff = store.createUser({ email:'ops@test.com',passwordHash:'unused',workspaceId:w.id,role:'viewer' });
    const a = store.devices.addLocation(owner,{name:'Allowed shop'});
    const b = store.devices.addLocation(owner,{name:'Secret shop'});
    const first = store.devices.register(owner,{name:'Allowed booth',serial:'ALLOW',model:'Mini',locationId:a.id});
    const hidden = store.devices.register(owner,{name:'Secret booth',serial:'SECRET',model:'Mini',locationId:b.id});
    store.memberships.setMember(owner,staff.id,'operations',[a.id]);
    const session=store.createSession(staff.id);
    const request=(path:string,body?:Record<string,string>)=>fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${session.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:session.csrf,...body}):undefined});
    const map=await request('/locations/map');assert.equal(map.status,200);
    const data=await map.json() as {devices:{id:string}[];locations:{id:string}[]};assert.deepEqual(data.devices.map((d:{id:string})=>d.id),[first.id]);
    assert.deepEqual(data.locations.map((l:{id:string})=>l.id),[a.id]);
    assert.equal((await request(`/devices/${hidden.id}`)).status,404);
    assert.equal((await request('/analytics/data')).status,403);
    assert.equal((await request('/photos')).status,403);
    assert.equal((await request(`/devices/${hidden.id}`,{name:'Attack',locationId:a.id})).status,404);
    store.memberships.addGrant(owner,staff.id,'finance',[b.id]);
    const mixed=await (await request('/locations/map')).json() as {locations:{id:string;total:number}[]};
    assert.equal(mixed.locations.find(l=>l.id===b.id)!.total,0,'location permission must not expose hidden device counts');
    store.memberships.setMember(owner,staff.id,'operations',[a.id,b.id]);
    assert.equal((await request(`/devices/${first.id}`,{name:'Move',locationId:b.id})).status,403,'device.update cannot substitute for device.transfer');
    assert.equal(store.devices.get(w.id,first.id)!.locationId,a.id);
    store.memberships.setMember(owner,staff.id,'operations',[a.id]);
    const fleet=await request('/devices');assert.equal(fleet.status,200);const html=await fleet.text();
    assert.doesNotMatch(html,/Secret booth|Secret shop|href="\/photos"|href="\/analytics"/);
    store.memberships.disable(owner,staff.id);
    assert.equal((await request('/locations/map')).status,303);
  } finally { await new Promise<void>(resolve=>server.close(()=>resolve()));store.close(); }
});

test('live subscriptions close when location access is revoked without waiting for telemetry', {timeout:5000}, async () => {
  const store=new PlatformStore(':memory:');
  const w=store.createWorkspace('Live dealer');
  const owner=store.createUser({email:'live-owner@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin'});
  const staff=store.createUser({email:'live-staff@test.com',passwordHash:'unused',workspaceId:w.id,role:'viewer'});
  const a=store.devices.addLocation(owner,{name:'A'}),b=store.devices.addLocation(owner,{name:'B'});
  const d=store.devices.register(owner,{name:'A booth',serial:'LIVE-SCOPED',model:'Mini',locationId:a.id});
  store.memberships.setMember(owner,staff.id,'operations',[a.id]);
  const session=store.createSession(staff.id);
  const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const runtime=await attachRuntime(server,store,{tickMs:20});
  const ws=new WebSocket(`${base.replace('http:','ws:')}/live?device=${d.id}`,{origin:base,headers:{Cookie:`frame_session=${session.token}`}});
  try {
    await once(ws,'open');
    const closed=once(ws,'close');
    store.memberships.setMember(owner,staff.id,'operations',[b.id]);
    const result=await Promise.race([closed,new Promise<null>(resolve=>setTimeout(()=>resolve(null),300))]);
    assert.ok(result,'location revocation must immediately close old subscription');
    assert.equal(result[0],1008);
  }finally{ws.terminate();await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});

test('session workspace switching requires an active membership and does not reuse home workspace privilege', () => {
  const store=new PlatformStore(':memory:');
  try {
    assert.equal(typeof store.switchWorkspace,'function');
    const a=store.createWorkspace('A'),b=store.createWorkspace('B'),c=store.createWorkspace('C');
    const user=store.createUser({email:'a@test.com',passwordHash:'unused',workspaceId:a.id,role:'admin'});
    const owner=store.createUser({email:'b@test.com',passwordHash:'unused',workspaceId:b.id,role:'admin'});
    store.memberships.setMember(owner,user.id,'viewer',null);
    const session=store.createSession(user.id);
    store.switchWorkspace(session.token,b.id);
    const active=store.session(session.token)!.user!;
    assert.equal(active.workspaceId,b.id);assert.equal(active.role,'viewer');
    assert.equal(store.can(active,'member.manage'),false);
    assert.throws(()=>store.switchWorkspace(session.token,c.id));
    assert.equal(store.session(session.token)!.user!.workspaceId,b.id);
    const secondOwner=store.createUser({email:'second-owner@test.com',passwordHash:'unused',workspaceId:a.id,role:'admin'});
    store.memberships.disable(secondOwner,user.id);
    assert.equal(store.session(store.createSession(user.id).token)!.user!.workspaceId,b.id,'new login selects an active membership when home is disabled');
  }finally{store.close();}
});

test('revoking simulation permission stops the backend lease immediately', {timeout:6000}, async()=>{
  const store=new PlatformStore(':memory:');const w=store.createWorkspace('Simulator dealer');
  const owner=store.createUser({email:'sim-owner@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin'});
  const staff=store.createUser({email:'sim-staff@test.com',passwordHash:'unused',workspaceId:w.id,role:'viewer'});
  const site=store.devices.addLocation(owner,{name:'Shop'});
  const device=store.devices.register(owner,{name:'Sim booth',serial:'LEASE-REVOKE',model:'Mini',locationId:site.id});
  store.memberships.setMember(owner,staff.id,'operations',[site.id]);
  const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const simulation=new SimulationService(store,()=>`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`);
  const runtime=await attachRuntime(server,store,{simulation,tickMs:20});
  try{
    await simulation.start(staff,device.id,'success');assert.equal(simulation.status(device.id).running,true);
    store.memberships.setMember(owner,staff.id,'viewer',[site.id]);
    assert.equal(simulation.status(device.id).running,false,'permission change stops simulation without waiting for lease expiry');
  }finally{await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});

test('member administration requires owner permission and CSRF, and edits roles in a modal', async () => {
  const store=new PlatformStore(':memory:');
  const w=store.createWorkspace('Members');
  const owner=store.createUser({email:'member-owner@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin'});
  const target=store.createUser({email:'member-staff@test.com',passwordHash:'unused',workspaceId:w.id,role:'viewer'});
  const session=store.createSession(owner.id),staffSession=store.createSession(target.id);
  const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const request=(path:string,token=session.token,body?:Record<string,string>)=>fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams(body):undefined});
  try {
    const page=await request('/members');assert.equal(page.status,200);
    assert.match(await page.text(),/<dialog[\s\S]*Edit member/);
    assert.equal((await request('/members',staffSession.token)).status,403);
    assert.equal((await request(`/members/${target.id}`,session.token,{role:'operations',scope:'workspace'})).status,403);
    assert.equal((await request(`/members/${target.id}`,session.token,{_csrf:session.csrf,role:'operations',scope:'workspace'})).status,303);
    assert.equal(store.can(store.session(staffSession.token)!.user!,'device.diagnose'),true);
    assert.equal(store.can(store.session(staffSession.token)!.user!,'photo.view'),false);
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});

test('invited signup validates matching passwords and grants only the selected role', async()=>{
  const store=new PlatformStore(':memory:');const w=store.createWorkspace('Signup dealer');
  const owner=store.createUser({email:'signup-owner@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin'});
  const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  try{
    assert.ok(store.invitations,'invitation persistence must be connected');
    const invite=store.invitations.create(owner,{email:'new@test.com',role:'viewer',locationIds:null});
    const url=`${base}/join/${invite.token}`;
    const page=await fetch(url,{redirect:'manual'});assert.equal(page.status,200);
    const cookie=page.headers.get('set-cookie')!.split(';')[0];
    const csrf=(await page.text()).match(/name="_csrf" value="([a-f0-9]+)"/)![1];
    const submit=(password:string,confirmation:string,withCsrf=true)=>fetch(url,{redirect:'manual',method:'POST',headers:{Cookie:cookie,'Content-Type':'application/x-www-form-urlencoded'},body:new URLSearchParams({password,confirmation,...(withCsrf?{_csrf:csrf}:{})})});
    assert.equal((await submit('Example-password-123','Example-password-123',false)).status,403);
    assert.equal((await submit('Example-password-123','wrong-confirmation')).status,422);
    assert.equal(store.credential('new@test.com'),null);
    const accepted=await submit('Example-password-123','Example-password-123');assert.equal(accepted.status,303);
    const token=accepted.headers.get('set-cookie')!.split(';')[0].split('=')[1];
    const user=store.session(token)!.user!;assert.equal(user.email,'new@test.com');
    assert.equal(store.can(user,'device.read'),true);assert.equal(store.can(user,'photo.view'),false);
    assert.equal((await fetch(url,{redirect:'manual'})).status,410);
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});

test('disabled existing account can accept a new invitation with its password', async()=>{
  const store=new PlatformStore(':memory:');const w=store.createWorkspace('Reactivation');
  const owner=store.createUser({email:'restore-owner@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin'});
  const member=store.createUser({email:'restore-member@test.com',passwordHash:await hashPassword('Existing-password-123'),workspaceId:w.id,role:'viewer'});
  store.memberships.disable(owner,member.id);
  const invite=store.invitations.create(owner,{email:member.email,role:'viewer',locationIds:null});
  const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const url=`http://127.0.0.1:${(server.address() as AddressInfo).port}/join/${invite.token}`;
  try{
    const page=await fetch(url);const cookie=page.headers.get('set-cookie')!.split(';')[0];
    const csrf=(await page.text()).match(/name="_csrf" value="([a-f0-9]+)"/)![1];
    const submit=(password:string)=>fetch(url,{redirect:'manual',method:'POST',headers:{Cookie:cookie,'Content-Type':'application/x-www-form-urlencoded'},body:new URLSearchParams({_csrf:csrf,password})});
    assert.equal((await submit('Incorrect-password-123')).status,422);
    assert.equal((await submit('Existing-password-123')).status,303);
    assert.equal(store.memberships.grants(member.id,w.id)[0].role,'viewer');
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});

test('platform-only administrator can sign in without gaining dealer business access',()=>{
  const store=new PlatformStore(':memory:');
  try{
    const w=store.createWorkspace('Platform context');
    const owner=store.createUser({email:'context-owner@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin'});
    const admin=store.createUser({email:'platform-only@test.com',passwordHash:'unused',workspaceId:w.id,role:'viewer'});
    store.platform.provision(admin.id,'platform_admin');store.memberships.disable(owner,admin.id);
    const session=store.session(store.createSession(admin.id).token);
    assert.ok(session?.user);assert.equal(store.platform.isAdmin(session.user.id),true);
    assert.equal(store.can(session.user,'photo.view'),false);assert.equal(store.can(session.user,'member.manage'),false);
  }finally{store.close();}
});

test('revoking photo scope during an in-flight preview prevents delivery',async()=>{
  const store=new PlatformStore(':memory:');const w=store.createWorkspace('Photo revocation');
  const owner=store.createUser({email:'photo-owner@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin'});
  const member=store.createUser({email:'photo-member@test.com',passwordHash:'unused',workspaceId:w.id,role:'viewer'});
  const location=store.devices.addLocation(owner,{name:'Shop'});
  const device=store.devices.register(owner,{name:'Booth',serial:'PHOTO-REVOKE',model:'Mini',locationId:location.id});
  store.orders.ingest(device,{orderId:'order',transactionId:'payment',amountMinor:100,currency:'CNY',paidAt:Date.now(),photoCount:1,photos:[`${w.id}/${device.id}/order/1.png`]},'device',Date.now());
  store.memberships.setMember(owner,member.id,'clerk',[location.id]);
  let entered!:()=>void,release!:()=>void;
  const reading=new Promise<void>(r=>{entered=r;}),resume=new Promise<void>(r=>{release=r;});
  const server=createApp({store,photoReader:async()=>{entered();await resume;return{contentType:'image/png',body:Buffer.from('private-photo')};}}).listen(0,'127.0.0.1');await once(server,'listening');
  try{
    const session=store.createSession(member.id);
    const response=fetch(`http://127.0.0.1:${(server.address() as AddressInfo).port}/bookings/order/photos/0/preview`,{headers:{Cookie:`frame_session=${session.token}`}});
    await reading;store.memberships.setMember(owner,member.id,'viewer',[location.id]);release();
    const result=await response;assert.equal(result.status,404);assert.doesNotMatch(await result.text(),/private-photo/);
  }finally{release();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
