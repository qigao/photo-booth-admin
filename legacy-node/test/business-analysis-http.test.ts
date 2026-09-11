import { test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { randomUUID } from 'node:crypto';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import type { DealerHomeReport } from '../src/dealer-home.js';

const input = {from:'2026-09-08',to:'2026-09-09',timezone:'UTC',source:'simulation',currency:'CNY',period:'day'};
const query = new URLSearchParams(input).toString();
function chartData(html:string): {filters:{currency:string};finance?:Pick<NonNullable<DealerHomeReport['finance']>,'trend'|'locations'>} {
  const match=html.match(/<script\b[^>]*id="dealer-home-data"[^>]*>([\s\S]*?)<\/script>/);
  assert.ok(match,'aggregate chart payload is present');
  return JSON.parse(match[1]!);
}
async function fixture() {
  const store=new PlatformStore(':memory:');
  const workspace=store.createWorkspace('Business analysis');
  const owner=store.createUser({email:'business-owner@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const approver=store.createUser({email:'business-approver@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const finance=store.createUser({email:'business-finance@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'viewer'});
  const operations=store.createUser({email:'business-operations@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'viewer'});
  const a=store.devices.addLocation(owner,{name:'Finance </script> shop'});
  const b=store.devices.addLocation(owner,{name:'Device-only shop'});
  const c=store.devices.addLocation(owner,{name:'Unrelated private shop'});
  store.memberships.setMember(owner,finance.id,'finance',[a.id]);
  store.memberships.setMember(owner,operations.id,'operations',[a.id]);
  const foreignWorkspace=store.createWorkspace('Other tenant');
  const foreignOwner=store.createUser({email:'business-foreign@test.com',passwordHash:'unused',workspaceId:foreignWorkspace.id,role:'admin'});
  const foreign=store.devices.addLocation(foreignOwner,{name:'Foreign private shop'});
  const device=store.devices.register(owner,{name:'Finance booth',serial:randomUUID(),model:'Mini',locationId:a.id});
  const at=Date.parse('2026-09-08T12:00:00Z');
  const orderId=randomUUID(),channelOrderId=randomUUID();
  for(const [id,source] of [[orderId,'simulation'],[channelOrderId,'device']] as const) {
    store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId:id,transactionId:randomUUID(),amountMinor:990000,currency:'CNY',paidAt:at,photoCount:0,photos:[]},at,source);
  }
  store.workflows.simulatePayment(owner,orderId,{requestKey:'first',amountMinor:1200},at);
  store.workflows.simulatePayment(owner,orderId,{requestKey:'second',amountMinor:800},at+1000);
  const refund=store.workflows.requestRefund(owner,orderId,{requestKey:'partial',amountMinor:100,reason:'Fixture partial refund'},at+2000);
  store.workflows.approveRefund(approver,refund.id,true,'Fixture approval',at+3000);
  store.workflows.processSimulatedRefund(owner,refund.id,'success',at+4000);
  // No channel-confirmation API exists: seed physical confirmed evidence only in this isolated DB.
  store['db'].prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES (?,?,?,'physical',700,'CNY','confirmed','channel',?,?)").run(randomUUID(),workspace.id,channelOrderId,at,at);
  store['db'].prepare('UPDATE device_orders SET photos_json=? WHERE order_id=?').run(JSON.stringify(['private-photo-key']),orderId);
  const sessions={owner:store.createSession(owner.id).token,finance:store.createSession(finance.id).token,operations:store.createSession(operations.id).token};
  const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const get=(path:string,token=sessions.finance)=>fetch(base+path,{redirect:'manual',headers:{Cookie:`frame_session=${token}`}});
  const close=async()=>{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();};
  return {store,owner,finance,operations,a,b,c,foreign,workspace,sessions,get,close,orderId,channelOrderId};
}

test('business HTTP rejects missing or revoked analytics access, foreign locations and malformed filters',async()=>{
  const f=await fixture();try {
    assert.equal((await f.get('/analytics/business',f.sessions.operations)).status,403);
    assert.equal((await f.get('/analytics/business?locationId='+f.foreign.id)).status,404);
    for(const invalid of ['from=2026-02-30','period=day&period=week','currency=BAD','timezone=Europe/London','source=device','locationId=x&locationId=y']) {
      assert.equal((await f.get('/analytics/business?'+invalid)).status,422,invalid);
    }
    assert.equal((await f.get('/analytics/business?'+query)).status,200);
    f.store.memberships.setMember(f.owner,f.finance.id,'operations',[f.a.id]);
    assert.equal((await f.get('/analytics/business?'+query)).status,403,'permissions are resolved again on the next request');
  }finally{await f.close();}
});

test('business HTTP returns confirmed aggregates with distinct denominators, no raw evidence and no business writes',async()=>{
  const f=await fixture();try {
    const businessState=()=>JSON.stringify(Object.fromEntries(['audit','settlement_ledger','settlement_bills','channel_payments','refund_requests','device_orders','dealer_readiness_spans'].map(table=>[table,f.store['db'].prepare(`SELECT * FROM ${table} ORDER BY rowid`).all()])));
    const before=businessState();
    const response=await f.get('/analytics/business?'+query);assert.equal(response.status,200);
    assert.equal(response.headers.get('cache-control'),'no-store');
    const html=await response.text(),payload=chartData(html);
    assert.match(html,/Business performance/);
    assert.doesNotMatch(html,/private-photo-key|Foreign private shop|Unrelated private shop|Device-only shop/);
    assert.ok(!html.includes(f.orderId)&&!html.includes(f.channelOrderId),'raw order IDs stay on supporting records');
    assert.deepEqual(Object.keys(payload).sort(),['filters','finance']);
    assert.deepEqual(Object.keys(payload.filters),['currency']);
    assert.deepEqual(Object.keys(payload.finance!).sort(),['locations','trend']);
    assert.deepEqual(payload.finance!.trend,[{period:'2026-09-08',grossMinor:2000,refundMinor:100},{period:'2026-09-09',grossMinor:0,refundMinor:0}]);
    const aggregate=payload.finance!.locations[0]!;
    assert.equal(aggregate.locationId,f.a.id);
    assert.equal(aggregate.grossMinor,2000);assert.equal(aggregate.netMinor,1900);
    assert.equal(aggregate.paidOrders,1);assert.equal(aggregate.refundedOrders,1);
    assert.equal(aggregate.averageOrderMinor,2000);assert.equal(aggregate.refundRate,1);
    assert.equal(aggregate.earningDevices,1);assert.equal(aggregate.revenuePerEarningDeviceMinor,2000);
    const authoritative=f.store.dealerHome.report(f.finance,input);
    assert.deepEqual(payload.finance,{trend:authoritative.finance!.trend,locations:authoritative.finance!.locations});
    assert.doesNotMatch(html,/Historical serviceability/);
    const physical=chartData(await(await f.get('/analytics/business?'+query.replace('source=simulation','source=channel'))).text());
    assert.equal(physical.finance!.locations[0]!.grossMinor,700);
    assert.equal(physical.finance!.locations[0]!.refundMinor,0);
    assert.equal(businessState(),before);
  }finally{await f.close();}
});

test('business HTTP page-scope union excludes unrelated grants and permits device-only locations (isolated resolver boundary)',async()=>{
  const f=await fixture();try {
    // Fixed production roles share locations. This isolated override tests independent scopes;
    // actual-role navigation/revocation is covered separately by browser acceptance.
    const original=f.store.scope.bind(f.store);
    f.store.scope=(actor,permission)=>actor.id!==f.finance.id?original(actor,permission):permission==='analytics.read'?[f.a.id]:permission==='device.read'?[f.b.id]:['ticket.read','order.read'].includes(permission)?[f.c.id]:[];
    const response=await f.get('/analytics/business?'+query);assert.equal(response.status,200);
    const html=await response.text();assert.match(html,/Device-only shop/);assert.doesNotMatch(html,/Unrelated private shop/);
    assert.deepEqual(chartData(html).finance!.locations.map(l=>l.locationId),[f.a.id]);
    assert.equal((await f.get('/analytics/business?'+query+'&locationId='+f.c.id)).status,404);
    const deviceOnly=await f.get('/analytics/business?'+query+'&locationId='+f.b.id);assert.equal(deviceOnly.status,200);
    const deviceHtml=await deviceOnly.text();assert.equal(chartData(deviceHtml).finance,undefined);
    assert.match(deviceHtml,/Unknown/);
  }finally{await f.close();}
});

test('business HTTP defaults to configured evidence source and allows an explicit channel boundary',async()=>{
  const previous=process.env.FRAME_DATA_SOURCE;
  const f=await fixture();try {
    const path='/analytics/business?'+query.replace('&source=simulation','');
    delete process.env.FRAME_DATA_SOURCE;
    assert.equal(chartData(await(await f.get(path)).text()).finance!.locations[0]!.grossMinor,700);
    process.env.FRAME_DATA_SOURCE='simulation';
    assert.equal(chartData(await(await f.get(path)).text()).finance!.locations[0]!.grossMinor,2000);
    assert.equal(chartData(await(await f.get(path+'&source=channel')).text()).finance!.locations[0]!.grossMinor,700);
  }finally{if(previous===undefined)delete process.env.FRAME_DATA_SOURCE;else process.env.FRAME_DATA_SOURCE=previous;await f.close();}
});
