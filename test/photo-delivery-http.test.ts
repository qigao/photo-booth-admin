import {test} from 'node:test';
import assert from 'node:assert/strict';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import {PlatformStore} from '../src/store.js';
import {createApp} from '../src/app.js';

test('delivery admin scopes claims, validates forms, preserves secrets and confirms retention mutations',async()=>{
 const store=new PlatformStore(':memory:');
 const workspace=store.createWorkspace('Dealer');
 const owner=store.createUser({email:'delivery@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
 const staff=store.createUser({email:'delivery-staff@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'viewer'});
 const site=store.devices.addLocation(owner,{name:'Shop'}), hidden=store.devices.addLocation(owner,{name:'Hidden'});
 const device=store.devices.register(owner,{name:'<script>private-label</script>',serial:'DELIVERY',model:'Mini',locationId:site.id});
 const other=store.devices.register(owner,{name:'Hidden booth',serial:'DELIVERY-HIDDEN',model:'Mini',locationId:hidden.id});
 store.memberships.setMember(owner,staff.id,'clerk',[site.id]);
 for(const [id,d,source] of [['delivery-order',device,'device'],['hidden-order',other,'device'],['simulation-order',device,'simulation']] as const)
  store.orders.ingest(d,{orderId:id,transactionId:id,amountMinor:100,currency:'CNY',paidAt:Date.now(),photoCount:1,photos:[`${workspace.id}/${d.id}/${id}/1.png`]},source,Date.now()-3*86400000);
 const server=createApp({store,photoDeleter:async()=>{}}).listen(0,'127.0.0.1');await once(server,'listening');
 const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`, session=store.createSession(owner.id), limited=store.createSession(staff.id);
 const request=(path:string,body?:Record<string,string>|URLSearchParams,isStaff=false)=>{
  const auth=isStaff?limited:session;const form=body instanceof URLSearchParams?body:body?new URLSearchParams(body):undefined;
  if(form&&!form.has('_csrf'))form.set('_csrf',auth.csrf);
  return fetch(base+path,{redirect:'manual',method:form?'POST':'GET',headers:{Cookie:`frame_session=${auth.token}`,...(form?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:form});
 };
 try{
  let response=await request('/bookings/delivery-order/delivery');assert.equal(response.status,200);
  let html=await response.text();assert.match(html,/<dialog/);assert.match(html,/Create claim link/);assert.doesNotMatch(html,/<script>private-label/);
  assert.equal((await request('/bookings/hidden-order/delivery',undefined,true)).status,404);
  assert.equal((await request('/bookings/delivery-order/delivery/claims',{download:'false',_csrf:'bad'})).status,403);
  assert.equal((await request('/bookings/delivery-order/delivery/claims',new URLSearchParams([['download','true'],['download','false']]))).status,422);
  assert.equal((await request('/bookings/delivery-order/delivery/claims',{'download[x]':'true'})).status,422);
  assert.equal((await request('/bookings/delivery-order/delivery/claims',{'download':'false','download[x]':'true'})).status,422);
  response=await request('/bookings/delivery-order/delivery/claims',{download:'false'});assert.equal(response.status,200);assert.equal(response.headers.get('cache-control'),'no-store');
  html=await response.text();const token=html.match(/\/claim\/([A-Za-z0-9_-]{43})/)?.[1];assert.ok(token);assert.match(html,/shown only once/);
  html=await (await request('/bookings/delivery-order/delivery')).text();assert.ok(!html.includes(token));assert.match(html,/View only/);
  assert.equal((await request('/photo-delivery/policy',{revision:'0',claimTTLSeconds:'86400',signedTTLSeconds:'60',retentionDays:'1'},true)).status,403);
  assert.equal((await request('/photo-delivery/policy',{revision:'0',claimTTLSeconds:'86400',signedTTLSeconds:'60',retentionDays:'1'})).status,303);
  assert.equal((await request('/photo-delivery/policy',{revision:'0',claimTTLSeconds:'86400',signedTTLSeconds:'60',retentionDays:'1'})).status,409);
  html=await (await request('/photo-delivery?source=device')).text();assert.ok(!html.includes('simulation-order'));assert.match(html,/Collections/);
  html=await (await request('/photo-delivery?q=delivery-order',undefined,true)).text();assert.match(html,/delivery-order/);assert.doesNotMatch(html,/hidden-order|Review cleanup|Edit policy/);
  for(const query of ['pageSize=11','status=invalid','q[x]=x','q=a&q=b','claimPage=0'])assert.equal((await request('/photo-delivery?'+query)).status,422,query);
  assert.equal((await request('/bookings/delivery-order/delivery/hold',{held:'true',reason:''})).status,422);
  assert.equal((await request('/bookings/delivery-order/delivery/hold',{held:'true',reason:'Customer request'})).status,303);
  assert.equal((await request('/bookings/delivery-order/delivery/cleanup',{revision:'1',confirm:'cleanup'})).status,409);
  assert.equal((await request('/bookings/delivery-order/delivery/hold',{held:'false',reason:'Resolved'})).status,303);
  assert.equal((await request('/bookings/delivery-order/delivery/cleanup',{revision:'0',confirm:'cleanup'})).status,409);
  assert.equal(store.orders.get(workspace.id,'delivery-order').collectionState,undefined);
  const claim=store.photoDelivery.list(owner,'delivery-order')[0]!;
  assert.equal((await request(`/bookings/hidden-order/delivery/claims/${claim.id}/revoke`,{confirm:'revoke'})).status,404);
  assert.equal((await request(`/bookings/delivery-order/delivery/claims/${claim.id}/revoke`,{confirm:'revoke'})).status,303);
  for(const query of ['page=0','page=-1','page=1.5','page=abc','page=1&page=2','page[x]=1','page=999'])assert.equal((await request('/photo-delivery?'+query)).status,422,query);
  for(let i=0;i<51;i++){
   const id=`page-order-${String(i).padStart(2,'0')}`;
   store.orders.ingest(device,{orderId:id,transactionId:id,amountMinor:100,currency:'CNY',paidAt:Date.now(),photoCount:1,photos:[`${workspace.id}/${device.id}/${id}/1.png`]},'simulation',Date.now());
  }
  html=await (await request('/photo-delivery?source=simulation')).text();
  assert.match(html,/page=2/);assert.ok(!html.includes('page-order-00'));assert.match(html,/page-order-50/);
  response=await request('/photo-delivery?source=simulation&page=3');assert.equal(response.status,200);html=await response.text();
  assert.match(html,/page-order-00/);assert.match(html,/Page 3 of 3/);assert.ok(!html.includes('hidden-order'));
  assert.equal((await request('/bookings/page-order-50/delivery/hold',{held:'true',reason:'Last page hold'})).status,303);
  html=await (await request('/bookings/page-order-50/delivery')).text();assert.match(html,/Last page hold/);assert.match(html,/Current retention hold: Held/);
  const context='source=simulation&q=page-order&status=held&page=1&pageSize=10';
  html=await (await request('/photo-delivery?'+context)).text();assert.match(html,/delivery\?source=simulation&amp;q=page-order&amp;status=held&amp;page=1&amp;pageSize=10/);
  response=await request('/bookings/page-order-50/delivery/hold?'+context,{held:'false',reason:'Released'});
  assert.equal(response.status,303);assert.match(response.headers.get('location')!,/source=simulation&q=page-order&status=held&page=1&pageSize=10/);
  assert.equal((await request(response.headers.get('location')!)).status,200);
  // A status mutation removes the only row from the last filtered page; preserve context and clamp page.
  for(let i=0;i<11;i++)store.photoDelivery.hold(owner,`page-order-${String(i).padStart(2,'0')}`,true,'Preserve');
  response=await request('/bookings/page-order-00/delivery/hold?source=simulation&q=page-order&status=held&page=2&pageSize=10',{held:'false',reason:'Released'});
  assert.equal(response.status,303);assert.match(response.headers.get('location')!,/page=1/);assert.equal((await request(response.headers.get('location')!)).status,200);
  const history=[];for(let i=0;i<56;i++)history.push(store.photoDelivery.issue(owner,'page-order-50',{download:false,ttlSeconds:60},Date.now()-60*86400000+i*61000));
  const claimContext='source=simulation&q=page-order&status=all&page=2&pageSize=10&claimPage=6';
  html=await (await request('/bookings/page-order-50/delivery?'+claimContext)).text();assert.match(html,/Page 6 of 6/);assert.match(html,/Revoke claim 56/);
  response=await request(`/bookings/page-order-50/delivery/claims/${history[0].claim.id}/revoke?${claimContext}`,{confirm:'revoke'});
  assert.equal(response.status,303);assert.match(response.headers.get('location')!,/page=2&pageSize=10&claimPage=6/);
  response=await request('/bookings/page-order-50/delivery/claims?'+claimContext,{download:'false'});assert.equal(response.status,200);html=await response.text();assert.match(html,/shown only once/);assert.match(html,/page=2&amp;pageSize=10&amp;claimPage=6/);
 }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
