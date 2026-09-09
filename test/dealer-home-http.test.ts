import { test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { randomUUID } from 'node:crypto';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import type { DealerHomeReport } from '../src/dealer-home.js';

test('dealer HTTP validates filters, scopes JSON freshly and keeps GETs read-only', async () => {
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('Dealer');
  const owner = store.createUser({email:'dealer-owner@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const staff = store.createUser({email:'dealer-staff@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'viewer'});
  const location = store.devices.addLocation(owner,{name:'Shop </script><script>alert(1)</script>'});
  const secret = store.devices.addLocation(owner,{name:'Secret location'});
  store.memberships.setMember(owner,staff.id,'operations',[location.id]);
  const session = store.createSession(staff.id);
  const server = createApp({store}).listen(0,'127.0.0.1'); await once(server,'listening');
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const request = (path:string) => fetch(base+path,{redirect:'manual',headers:{Cookie:`frame_session=${session.token}`}});
  try {
    assert.equal((await fetch(base+'/dealer',{redirect:'manual'})).status,303);
    for (const query of ['currency=BAD','from=2026-02-30','period=day&period=week','timezone=Europe/London','source=device','page=0']) {
      const path=query.startsWith('page')?'/dealer/details/readiness?':'/dealer/data?';
      assert.equal((await request(path+query)).status,422,query);
    }
    const before = store.audit(workspace.id).length;
    const response = await request('/dealer/data?timezone=UTC'); assert.equal(response.status,200);
    const report = await response.json() as DealerHomeReport;
    assert.equal(report.filters.timezone,'UTC');
    assert.equal('finance' in report,false); assert.equal('settlements' in report,false); assert.equal('orders' in report,false);
    assert.equal(JSON.stringify(report).includes('Secret location'),false);
    assert.equal((await request('/dealer/data?locationId='+secret.id)).status,404);
    assert.equal((await request('/dealer/details/payments')).status,403);
    const htmlResponse = await request('/dealer?timezone=UTC'); assert.equal(htmlResponse.status,200);
    const html = await htmlResponse.text();
    assert.doesNotMatch(html,/<script>alert\(1\)<\/script>/);
    const script = html.match(/<script type="application\/json" id="dealer-home-data">([\s\S]*?)<\/script>/);
    assert.ok(script); assert.equal(JSON.parse(script[1]!).locations[0].name,location.name);
    assert.equal(store.audit(workspace.id).length,before);
    store.memberships.setMember(owner,staff.id,'finance',[location.id]);
    const scoped = await (await request('/dealer/data?timezone=UTC&source=simulation&from=2026-01-01&to=2026-01-02')).json() as DealerHomeReport;
    assert.ok(scoped.finance); assert.equal('devices' in scoped,false);
    const detail = await request('/dealer/details/payments?timezone=UTC&source=simulation&from=2026-01-01&to=2026-01-02');
    assert.equal(detail.status,200); assert.match(await detail.text(),/2026-01-01T00:00:00.000Z/);
  } finally { await new Promise<void>(resolve=>server.close(()=>resolve())); store.close(); }
});


test('dealer supporting payment pages preserve exact UTC filters and paginate real records', async () => {
  const store=new PlatformStore(':memory:');
  const workspace=store.createWorkspace('Filtered receipts');
  const owner=store.createUser({email:'dealer-filter@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const location=store.devices.addLocation(owner,{name:'Receipts </script> shop'});
  const device=store.devices.register(owner,{name:'Booth',serial:'DEALER-FILTER',model:'Mini',locationId:location.id});
  const at=Date.parse('2026-01-01T23:00:00Z');
  for(let index=0;index<51;index++) {
    const orderId=randomUUID();
    store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:100,currency:'CNY',paidAt:at,photoCount:0,photos:[]},at,'simulation');
    store.workflows.simulatePayment(owner,orderId,{requestKey:`dealer-payment-${index}`},at);
  }
  store.settlements.addRule(owner,{locationId:location.id,currency:'CNY',effectiveAt:0,feeBps:100,fixedFeeMinor:0,platformBps:0});
  store.settlements.sync(owner,location.id);
  const bill=store.settlements.createBill(owner,{locationId:location.id,currency:'CNY',source:'simulation',from:Date.parse('2026-01-01T00:00:00Z'),to:Date.parse('2026-01-02T00:00:00Z'),requestKey:'dealer-http-bill'});
  const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const session=store.createSession(owner.id),base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const request=(path:string)=>fetch(base+path,{headers:{Cookie:`frame_session=${session.token}`}});
  const query=`from=2026-01-01&to=2026-01-01&timezone=UTC&source=simulation&currency=CNY&period=week&locationId=${location.id}`;
  try {
    const report=await(await request('/dealer/data?'+query)).json() as DealerHomeReport;
    assert.equal(report.finance?.grossMinor,5100);
    assert.equal(report.finance?.paidOrders,51);
    const html=await(await request('/dealer?'+query)).text();
    const todayCard=html.slice(html.indexOf('Today’s receipts'),html.indexOf('Period receipts'));
    const todayLink=todayCard.match(/href="(\/dealer\/details\/today-payments\?[^"]+)"/);assert.ok(todayLink);
    const todayUrl=new URL(todayLink[1]!.replaceAll('&amp;','&'),base);
    assert.equal(todayUrl.searchParams.get('from'),new Date().toISOString().slice(0,10));
    assert.ok(todayUrl.searchParams.get('asOf'));
    assert.equal((await request(todayUrl.pathname+todayUrl.search)).status,200);
    const href=html.slice(html.indexOf('Period receipts')).match(/href="(\/dealer\/details\/payments\?[^"]+)"/);assert.ok(href);
    const detailPath=href[1]!.replaceAll('&amp;','&');
    const link=new URL(detailPath,base);
    assert.equal(link.searchParams.get('timezone'),'UTC');assert.equal(link.searchParams.get('period'),'week');
    assert.equal(link.searchParams.get('locationId'),location.id);
    const details=await(await request(detailPath)).text();
    assert.match(details,/51 records/);assert.match(details,/2026-01-02T00:00:00.000Z/);
    assert.equal((details.match(/class="card dealer-record"/g)||[]).length,50);
    const next=details.match(/rel="next" href="([^"]+)"/);assert.ok(next);
    const last=await(await request(next[1]!.replaceAll('&amp;','&'))).text();
    assert.equal((last.match(/class="card dealer-record"/g)||[]).length,1);
    assert.match(last,/\/bookings\/[a-f0-9-]+/);
    const shanghai=await(await request('/dealer/data?'+query.replace('timezone=UTC','timezone=Asia%2FShanghai'))).json() as DealerHomeReport;
    assert.equal(shanghai.finance?.grossMinor,0);
    const settlementHtml=await(await request('/dealer/details/settlements?'+query)).text();
    const billLink=settlementHtml.match(/href="(\/settlements\?[^"]+)"/);assert.ok(billLink,'pending location totals offer filtered bill navigation');
    const billUrl=new URL(billLink[1]!.replaceAll('&amp;','&'),base);
    assert.equal(billUrl.searchParams.get('from'),String(Date.parse('2026-01-01T00:00:00Z')));
    assert.equal(billUrl.searchParams.get('to'),String(Date.parse('2026-01-02T00:00:00Z')));
    assert.equal(billUrl.searchParams.get('source'),'simulation');
    const bills=await request(billUrl.pathname+billUrl.search);assert.equal(bills.status,200);
    const billsHtml=await bills.text();assert.ok(billsHtml.includes(bill.id));
    assert.match(billsHtml,/Exact UTC interval \(end exclusive\)/);
    assert.match(billsHtml,/type="hidden" name="from" value="1767225600000"/);
    assert.doesNotMatch(billsHtml,/type="date"[^>]*value="\d{13}"/);
  } finally {await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
