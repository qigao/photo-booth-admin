import test from 'node:test';
import assert from 'node:assert/strict';
import {once} from 'node:events';
import {mkdtemp,rm} from 'node:fs/promises';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import type {AddressInfo} from 'node:net';
import {chromium} from 'playwright-core';
import {PlatformStore} from '../../src/store.js';
import {openDatabase} from '../../src/database.js';
import {createApp} from '../../src/app.js';

test('Analytics business view compares confirmed flows, scopes locations and preserves grouping filters',{timeout:30000},async()=>{
 const directory=await mkdtemp(join(tmpdir(),'business-analysis-')),path=join(directory,'test.sqlite'),store=new PlatformStore(path),db=openDatabase(path);
 const owner=store.createUser({email:'business-owner@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Business').id,role:'admin'}),staff=store.createUser({email:'business-finance@test.com',passwordHash:'unused',workspaceId:owner.workspaceId,role:'viewer'});
 const a=store.devices.addLocation(owner,{name:'Central'}),b=store.devices.addLocation(owner,{name:'East'}),hidden=store.devices.addLocation(owner,{name:'Private branch'});
 store.memberships.setMember(owner,staff.id,'finance',[a.id,b.id]);
 const seed=(id:string,locationId:string,source:'device'|'simulation'='device',currency='CNY')=>{
  const realNow=Date.now;let device:ReturnType<typeof store.devices.register>;
  try{Date.now=()=>id==='first-order'?Date.parse('2026-09-08T12:00:00Z'):realNow();device=store.devices.register(owner,{name:id,serial:id,model:'Mini',locationId});}finally{Date.now=realNow;}
  store.orders.ingest(device,{orderId:id,transactionId:id,amountMinor:9900,currency,paidAt:Date.parse('2026-09-08T23:00:00Z'),photoCount:1,photos:[`${owner.workspaceId}/${device.id}/${id}/private-photo-key`]},source,Date.now());return device;
 };
 const first=seed('first-order',a.id);seed('second-order',b.id);seed('foreign-order',hidden.id);seed('usd-order',a.id,'device','USD');seed('sim-order',a.id,'simulation');
 const payment=(id:string,order:string,amount:number,at:string,currency='CNY',source='channel')=>db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES (?,?,?,?,?,?,'confirmed',?,?,?)").run(id,owner.workspaceId,order,id,amount,currency,source,Date.parse(at),Date.parse(at));
 payment('p1','first-order',1000,'2026-09-08T23:00:00Z');payment('p2','first-order',500,'2026-09-09T01:00:00Z');payment('p3','second-order',2000,'2026-09-08T23:00:00Z');payment('hidden','foreign-order',9000,'2026-09-08T23:00:00Z');payment('usd','usd-order',777,'2026-09-08T23:00:00Z','USD');payment('sim','sim-order',888,'2026-09-08T23:00:00Z','CNY','simulation');
 db.prepare("INSERT INTO refund_requests(id,workspace_id,order_id,request_key,requester_id,amount_minor,currency,reason,status,processor_source,created_at,updated_at) VALUES ('refund',?,'first-order','refund',?,300,'CNY','partial fixture refund','succeeded','channel',?,?)").run(owner.workspaceId,owner.id,Date.parse('2026-09-09T02:00:00Z'),Date.parse('2026-09-09T02:00:00Z'));
 const observationAt=Date.parse('2026-09-08T12:00:00Z');
 db.prepare("UPDATE devices SET created_at=?,ownership_started_at=?,lifecycle_state='active',connection_state='online',availability='busy',components_json=? WHERE id=?").run(observationAt,observationAt,JSON.stringify({printer:'healthy',camera:'healthy',paper:'ready',upload:'healthy'}),first.id);
 const observe=(at:number)=>{db.prepare('UPDATE devices SET last_seen_at=?,components_seen_at=? WHERE id=?').run(at,at,first.id);store.operations.observeRuntime(true,at);store.dealerHome.observe(at);};
 observe(observationAt);observe(observationAt+1000);
 db.prepare('UPDATE devices SET components_json=? WHERE id=?').run(JSON.stringify({printer:'fault',camera:'healthy',paper:'ready',upload:'healthy'}),first.id);
 observe(observationAt+1000);observe(observationAt+2000);
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
  const context=await browser.newContext({viewport:{width:1440,height:1000},reducedMotion:'reduce'}),session=store.createSession(staff.id);
  await context.route('**/*',route=>new URL(route.request().url()).origin===base?route.continue():route.abort());
  await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);const page=await context.newPage();page.setDefaultTimeout(6000);const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message));
  const before=store.audit(owner.workspaceId).length;
  await page.goto(base+'/analytics');await Promise.all([page.waitForNavigation(),page.getByRole('link',{name:'Business performance',exact:true}).click()]);
  const filter=page.getByRole('button',{name:'Filter records',exact:true}),dialog=page.getByRole('dialog',{name:'Filter records',exact:true});
  await filter.click();const close=dialog.getByRole('button',{name:'Close filters',exact:true}),apply=dialog.getByRole('button',{name:'Apply filters',exact:true});
  await close.focus();await page.keyboard.press('Shift+Tab');await apply.locator(':scope:focus').waitFor();await page.keyboard.press('Tab');await close.locator(':scope:focus').waitFor();
  await page.keyboard.press('Escape');await dialog.waitFor({state:'hidden'});await filter.locator(':scope:focus').waitFor();
  await filter.click();await dialog.getByLabel('From',{exact:true}).fill('2026-09-08');await dialog.getByLabel('To',{exact:true}).fill('2026-09-09');await dialog.getByLabel('Timezone',{exact:true}).selectOption('UTC');
  assert.doesNotMatch(await dialog.innerText(),/Private branch/);
  await Promise.all([page.waitForNavigation(),dialog.getByRole('button',{name:'Apply filters',exact:true}).click()]);
  const kpi=page.getByRole('region',{name:'Business financial summary'});assert.match(await kpi.innerText(),/35\.00/);assert.match(await kpi.innerText(),/17\.50/);assert.match(await kpi.innerText(),/50\.0%/);assert.match(await kpi.innerText(),/2 distinct paid orders/);
  assert.doesNotMatch(await page.content(),/private-photo-key|foreign-order/);
  assert.equal(await page.getByRole('heading',{name:'Historical serviceability',exact:true}).count(),0,'finance receives no readiness section');
  const series=async()=>page.evaluate("echarts.getInstanceByDom(document.querySelector('[data-dealer-chart=trend]')).getOption().series.map(s=>({name:s.name,data:s.data}))");
  await page.waitForFunction("!!echarts.getInstanceByDom(document.querySelector('[data-dealer-chart=trend]'))");
  assert.deepEqual(await series(),[{name:'Receipts',data:[30,5]},{name:'Refunds',data:[0,3]}]);
  assert.deepEqual(await page.evaluate("echarts.getInstanceByDom(document.querySelector('[data-dealer-chart=locations]')).getOption().series.map(s=>({name:s.name,data:s.data}))"),[{name:'Receipts',data:[15,20]},{name:'Refunds',data:[3,0]}]);
  await filter.click();await dialog.getByLabel('Timezone',{exact:true}).selectOption('Asia/Shanghai');await Promise.all([page.waitForNavigation(),apply.click()]);
  await page.waitForFunction("!!echarts.getInstanceByDom(document.querySelector('[data-dealer-chart=trend]'))");
  assert.deepEqual(await series(),[{name:'Receipts',data:[0,35]},{name:'Refunds',data:[0,3]}]);
  await filter.click();await dialog.getByLabel('Timezone',{exact:true}).selectOption('UTC');await Promise.all([page.waitForNavigation(),apply.click()]);
  for(const [label,expected] of [['Week',[35]],['Month',[35]],['Day',[30,5]]] as const){
   await Promise.all([page.waitForNavigation(),page.getByRole('button',{name:label,exact:true}).click()]);
   const url=new URL(page.url());assert.equal(url.searchParams.get('period'),label.toLowerCase());assert.equal(url.searchParams.get('from'),'2026-09-08');assert.equal(url.searchParams.get('timezone'),'UTC');assert.equal(url.searchParams.get('currency'),'CNY');assert.equal(url.searchParams.get('source'),'channel');
   await page.waitForFunction("!!echarts.getInstanceByDom(document.querySelector('[data-dealer-chart=trend]'))");
   assert.equal(await page.getByRole('button',{name:label,exact:true}).getAttribute('aria-pressed'),'true');
   const value=await series() as {name:string;data:number[]}[];assert.deepEqual(value[0]!.data,expected);
  }
  if(process.env.FRAME_BUSINESS_SCREENSHOT)await page.screenshot({path:process.env.FRAME_BUSINESS_SCREENSHOT+'-desktop.png',fullPage:true,animations:'disabled'});
  await page.getByText('Location comparison data',{exact:true}).click();
  const comparison=page.getByRole('table',{name:'Location business comparison'});assert.match(await comparison.innerText(),/Central/);assert.match(await comparison.innerText(),/East/);assert.doesNotMatch(await comparison.innerText(),/Private branch/);
  await Promise.all([page.waitForNavigation(),comparison.getByRole('link',{name:'Central',exact:true}).click()]);assert.equal(new URL(page.url()).searchParams.get('locationId'),a.id);assert.equal(new URL(page.url()).searchParams.get('timezone'),'UTC');assert.match(await page.getByRole('region',{name:'Supporting records'}).innerText(),/first-order/);assert.doesNotMatch(await page.getByRole('region',{name:'Supporting records'}).innerText(),/second-order/);
  await page.goto(base+'/analytics/business?from=2026-09-08&to=2026-09-09&timezone=UTC&source=channel');await page.setViewportSize({width:390,height:844});assert.equal(await page.evaluate('document.documentElement.scrollWidth<=innerWidth'),true);
  await filter.click();await dialog.getByLabel('Location',{exact:true}).selectOption(a.id);await dialog.getByLabel('Currency',{exact:true}).selectOption('USD');await Promise.all([page.waitForNavigation(),dialog.getByRole('button',{name:'Apply filters',exact:true}).click()]);assert.match(await kpi.innerText(),/7\.77/);
  await Promise.all([page.waitForNavigation(),page.getByRole('button',{name:'Week',exact:true}).click()]);assert.equal(new URL(page.url()).searchParams.get('locationId'),a.id);assert.equal(new URL(page.url()).searchParams.get('currency'),'USD');
  if(process.env.FRAME_BUSINESS_SCREENSHOT)await page.screenshot({path:process.env.FRAME_BUSINESS_SCREENSHOT+'-mobile.png',fullPage:true,animations:'disabled'});
  assert.equal(store.audit(owner.workspaceId).length,before);assert.deepEqual(errors,[]);
  store.memberships.setMember(owner,staff.id,'operations',[a.id]);const response=await page.reload();assert.equal(response!.status(),403);
  const ownerSession=store.createSession(owner.id);await context.addCookies([{name:'frame_session',value:ownerSession.token,url:base,httpOnly:true,sameSite:'Lax'}]);
  await page.goto(base+'/analytics/business?from=2026-09-01&to=2026-09-01&source=channel');assert.match(await kpi.innerText(),/Unknown/);assert.match(await page.getByRole('region',{name:'Historical serviceability'}).innerText(),/Unknown/);
  assert.equal(await page.getByRole('link',{name:'Device data',exact:true}).count(),0);
  await page.goto(base+'/analytics/business?from=2026-09-08&to=2026-09-09&timezone=UTC&source=channel');
  const serviceability=page.getByRole('region',{name:'Historical serviceability'});assert.match(await serviceability.innerText(),/50\.0%/);assert.match(await serviceability.innerText(),/2 observed seconds/);
  assert.match(await serviceability.innerText(),/<0\.1%/,'nonzero observation coverage must not round to zero');
  await serviceability.getByText('Serviceability by location',{exact:true}).click();assert.match(await serviceability.getByRole('table').innerText(),/Central/);
  await serviceability.getByRole('region',{name:'Serviceability comparison table'}).focus();await page.keyboard.press('ArrowRight');
  await page.waitForFunction("document.querySelector('[aria-label=\"Serviceability comparison table\"]').scrollLeft>0");
  if(process.env.FRAME_BUSINESS_SCREENSHOT)await serviceability.screenshot({path:process.env.FRAME_BUSINESS_SCREENSHOT+'-readiness.png',animations:'disabled'});
  await Promise.all([page.waitForNavigation(),serviceability.getByRole('link',{name:'View readiness observations',exact:true}).click()]);
  const observations=page.getByRole('region',{name:'Supporting records'});assert.match(await observations.innerText(),/busy/);assert.match(await observations.innerText(),/blocked/);
 }finally{await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));db.close();store.close();await rm(directory,{recursive:true,force:true});}
});
