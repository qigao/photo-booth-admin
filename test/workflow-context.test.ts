import test from 'node:test';
import assert from 'node:assert/strict';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import {PlatformStore} from '../src/store.js';
import {createApp} from '../src/app.js';

test('resolving the last exception page retains filters and returns to a valid first page',async()=>{
 const store=new PlatformStore(':memory:');
 const owner=store.createUser({email:'queue-context@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Context').id,role:'admin'});
 const site=store.devices.addLocation(owner,{name:'Queue shop'}),device=store.devices.register(owner,{name:'Queue booth',serial:'QUEUE-1',model:'Mini',locationId:site.id});
 const at=Date.parse('2026-09-09T12:00:00+08:00');
 for(let n=0;n<51;n++){
  const id=`order-${String(n).padStart(2,'0')}`;
  store.orders.ingest(device,{orderId:id,transactionId:id,amountMinor:1000,currency:'CNY',paidAt:at,photoCount:0,photos:[]},'simulation',Date.now());
  store.workflows.simulatePayment(owner,id,{requestKey:'payment-'+id});
 }
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
 const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,session=store.createSession(owner.id);
 const query=new URLSearchParams({type:'print_plan',source:'simulation',locationId:site.id,deviceId:device.id,from:'2026-09-09',to:'2026-09-09',page:'2'});
 const post=(copies:string)=>fetch(`${base}/orders/operations/order-50/print-plan?${query}`,{method:'POST',redirect:'manual',headers:{Cookie:`frame_session=${session.token}`,'Content-Type':'application/x-www-form-urlencoded'},body:new URLSearchParams({_csrf:session.csrf,copies,reason:'Purchased print quantity'})});
 try{
  const invalid=await post('0');assert.equal(invalid.status,422);
  const html=await invalid.text();assert.match(html,/Page 2 of 2/);assert.match(html,/name="from" value="2026-09-09"/);
  assert.equal(store.workflows.summary(owner.workspaceId,'order-50').print?.state,'awaiting_plan');
  const response=await post('2');assert.equal(response.status,303);
  query.delete('page');assert.equal(response.headers.get('location'),`/orders/operations/order-50?${query}`);
  const page=await fetch(base+response.headers.get('location'),{headers:{Cookie:`frame_session=${session.token}`}});
  assert.equal(page.status,200);assert.match(await page.text(),/Page 1 of 1/);
  assert.equal(store.workflows.summary(owner.workspaceId,'order-50').print?.expectedCopies,2);
  query.set('page','2');
  const stale=await post('0');assert.equal(stale.status,422);
  const staleHtml=await stale.text();assert.match(staleHtml,/Page 1 of 1/);assert.match(staleHtml,/name="from" value="2026-09-09"/);
  query.set('type','invalid-filter');
  const invalidQuery=await post('0');assert.equal(invalidQuery.status,422);assert.match(await invalidQuery.text(),/Invalid exception type/);
 }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
