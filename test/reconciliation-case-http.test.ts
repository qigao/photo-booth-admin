import test from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { randomUUID } from 'node:crypto';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
test('finance case dialogs isolate scopes, enforce CSRF and bind actions to current revision',async()=>{
 const store=new PlatformStore(':memory:'),w=store.createWorkspace('Cases'),actor=store.createUser({email:'cases@test.com',passwordHash:'unused',workspaceId:w.id,role:'admin'});
 const l=store.devices.addLocation(actor,{name:'Shop'}),d=store.devices.register(actor,{name:'Booth',serial:randomUUID(),model:'Mini',locationId:l.id}),orderId=randomUUID(),at=Date.now()-1000;
 store.telemetry.ingest(d,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:1000,currency:'CNY',paidAt:at,photoCount:0,photos:[]},at,'simulation');
 const session=store.createSession(actor.id),server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 const request=(path:string,body?:Record<string,string>)=>fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${session.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:session.csrf,...body}):undefined});
 try{
  const body={locationId:l.id,orderId,source:'simulation',currency:'CNY',type:'unconfirmed_payment'};
  assert.equal((await request('/settlement-cases',{...body,_csrf:'bad'})).status,403);
  const response=await request('/settlement-cases',body);assert.equal(response.status,303);
  const url=response.headers.get('location')!,id=new URL(url,base).searchParams.get('case')!;
  const html=await(await request(url)).text();assert.match(html,/Reconciliation case/);assert.match(html,/Claim case/);
  assert.equal((await request(`/settlement-cases/${id}/claim`,{revision:'1'})).status,303);
  assert.equal((await request(`/settlement-cases/${id}/note`,{revision:'1',reason:'Stale edit'})).status,409);
  assert.equal((await request(`/settlement-cases/${id}/note`,{revision:'2',reason:'<script>alert(1)</script>'})).status,303);
  assert.match(await(await request(url)).text(),/&lt;script&gt;/);
  const other=store.createWorkspace('Other'),otherActor=store.createUser({email:'other-case@test.com',passwordHash:'unused',workspaceId:other.id,role:'admin'}),otherSession=store.createSession(otherActor.id);
  assert.equal((await fetch(base+url,{headers:{Cookie:`frame_session=${otherSession.token}`}})).status,404);
  assert.equal((await request('/settlements?case=absent')).status,404);
 }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
