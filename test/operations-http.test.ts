import { test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { randomUUID } from 'node:crypto';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';

test('operations HTTP scopes tickets, escapes input, enforces CSRF and privately downloads attachments',async()=>{
  const store=new PlatformStore(':memory:'),workspace=store.createWorkspace('Operations');
  const owner=store.createUser({email:'ops-owner@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const staff=store.createUser({email:'ops-staff@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'viewer'});
  const a=store.devices.addLocation(owner,{name:'Public shop'}),b=store.devices.addLocation(owner,{name:'Hidden shop'});
  store.memberships.setMember(owner,staff.id,'operations',[a.id]);
  const devices=[a,b].map(location=>store.devices.register(owner,{name:location.name+' booth',serial:location.id,model:'Mini',locationId:location.id}));
  const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,session=store.createSession(staff.id),ownerSession=store.createSession(owner.id);
  const request=(path:string,body?:Record<string,string>,asOwner=false)=>{const s=asOwner?ownerSession:session;return fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${s.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:s.csrf,...body}):undefined});};
  try {
    assert.equal((await request('/operations')).status,200);
    assert.equal((await request('/operations/tickets',{deviceId:devices[0]!.id,title:'bad csrf',description:'x',source:'device',_csrf:'bad'})).status,403);
    const created=await request('/operations/tickets',{deviceId:devices[0]!.id,title:'<script>alert(1)</script>',description:'Investigate',source:'device'});
    assert.equal(created.status,303);const path=created.headers.get('location')!;
    const hidden=await request('/operations/tickets',{deviceId:devices[1]!.id,title:'Secret incident',description:'Hidden',source:'device'},true);
    assert.equal(hidden.status,303);assert.equal((await request(hidden.headers.get('location')!)).status,404);
    const page=await request(path);assert.equal(page.status,200);const html=await page.text();assert.match(html,/&lt;script&gt;/);assert.doesNotMatch(html,/<script>alert/);assert.match(html,/DEVICE REPORTED/);assert.doesNotMatch(html,/Hidden shop|Secret incident/);assert.match(html,/<dialog/);
    assert.equal((await request(path+'/notes',{text:'Inspection complete'})).status,303);
    assert.equal((await request(path+'/assign',{userId:staff.id,reason:'Available engineer'})).status,303);
    for(const status of ['in_progress','resolved','closed','reopen'])assert.equal((await request(path+'/status',{status,reason:'Verified workflow step'})).status,303);
    assert.equal((await request('/operations/settings',{locationId:a.id,delayMs:'1000',recoveryMs:'1000',escalateMs:'60000',repeatMs:'60000',silenceUntil:''})).status,303);
    const pdf=Buffer.from('%PDF-1.4\nprivate evidence\n%%EOF');
    assert.equal((await request(path+'/attachments',{name:'evidence.pdf',body:pdf.toString('base64')})).status,303);
    const detail=await (await request(path)).text(),downloadPath=detail.match(/href="(\/operations\/attachments\/[^\"]+)"/)?.[1];assert.ok(downloadPath);
    const download=await request(downloadPath);assert.equal(download.status,200);assert.match(download.headers.get('content-disposition')||'',/attachment/);assert.equal(download.headers.get('x-content-type-options'),'nosniff');assert.match(download.headers.get('cache-control')||'',/private/);assert.deepEqual(Buffer.from(await download.arrayBuffer()),pdf);
    assert.equal((await request(path+'/attachments',{name:'bad.svg',body:Buffer.from('<svg onload="alert(1)"/>').toString('base64')})).status,422);
    const maximum=Buffer.alloc(2*1024*1024,255);maximum.write('%PDF-1.4\n');
    assert.equal((await request(path+'/attachments',{name:'maximum.pdf',body:maximum.toString('base64')})).status,303);
    assert.equal((await request(path+'/attachments',{name:'oversize.pdf',body:Buffer.concat([maximum,Buffer.from('x')]).toString('base64')})).status,422);
    store.telemetry.ingest(devices[0]!,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim',config:'1'},Date.now(),'simulation');
    const simulated=await request('/operations/tickets',{deviceId:devices[0]!.id,title:'Simulated inspection',description:'Simulation only',source:'simulation'});assert.equal(simulated.status,303);
    assert.match(await (await request(simulated.headers.get('location')!)).text(),/Records/);
    const observed=Date.now();
    for(const at of [observed,observed+1000]){
      store.telemetry.ingest(devices[0]!,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'fault',firmware:'sim',config:'1',components:{printer:'fault',camera:'healthy',paper:'ready',upload:'healthy'}},at,'simulation');
      store.operations.observeRuntime(true,at);store.operations.evaluate(at);
    }
    const alert=store.operations.alerts(workspace.id,{},[a.id])[0];assert.ok(alert);
    const alertsHtml=await (await request('/operations')).text();assert.match(alertsHtml,/Acknowledge/);assert.doesNotMatch(alertsHtml,/<h2>Notifications<\/h2>|Mark notification read|Mark read/);assert.match(alertsHtml,/data-event-kind="notifications"/);
    assert.equal((await request(`/operations/alerts/${alert.id}/acknowledge`,{})).status,303);
    const until=new Date(Date.now()+8*3600000+3600000).toISOString().slice(0,16);
    assert.equal((await request(`/operations/alerts/${alert.id}/silence`,{until,reason:'Scheduled maintenance'})).status,303);
    const notification=store.operations.notifications(staff,[a.id])[0];assert.ok(notification);
    const notificationPanel=await(await request('/events/panel/notifications')).text();assert.match(notificationPanel,new RegExp('data-notification-id="'+notification.id+'"'));assert.match(notificationPanel,/data-message-href="\/operations\?id=/);
    assert.equal((await request(`/events/notifications/${notification.id}/read`,{_csrf:'invalid'})).status,403);
    const read=await request(`/events/notifications/${notification.id}/read`,{});assert.equal(read.status,200);assert.match(await read.text(),/Marked as read/);
    assert.equal(store.operations.notificationPage(staff,[a.id]).unread,0);
    assert.ok(store.operations.notificationPage(owner,[a.id]).unread>0);
    assert.equal((await request('/events/panel/notifications?page=-1')).status,422);
    assert.equal((await request(`/operations/notifications/${notification.id}/read`,{})).status,303);
    assert.ok(store.audit(workspace.id).some(entry=>entry.action==='ticket.attachment.read'));
    store.memberships.setMember(owner,staff.id,'operations',[b.id]);assert.equal((await request(downloadPath)).status,404);assert.equal((await request(path+'/notes',{text:'revoked'})).status,404);
    assert.equal((await request(`/events/notifications/${notification.id}/read`,{})).status,403);
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
