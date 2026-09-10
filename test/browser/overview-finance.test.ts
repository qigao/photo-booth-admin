import test from 'node:test';
import assert from 'node:assert/strict';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import {mkdtemp,rm} from 'node:fs/promises';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import {chromium} from 'playwright-core';
import {PlatformStore} from '../../src/store.js';
import {openDatabase} from '../../src/database.js';
import {createApp} from '../../src/app.js';
import {attachRuntime} from '../../src/devices/runtime.js';
test('overview updates recorded finance via WS, links refund evidence and removes revoked values',{timeout:30000},async()=>{
 const directory=await mkdtemp(join(tmpdir(),'overview-finance-')),path=join(directory,'test.sqlite'),store=new PlatformStore(path),db=openDatabase(path);
 const owner=store.createUser({email:'overview-owner@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Overview').id,role:'admin'}),staff=store.createUser({email:'overview-staff@test.com',passwordHash:'unused',workspaceId:owner.workspaceId,role:'viewer'}),location=store.devices.addLocation(owner,{name:'Shop'}),device=store.devices.register(owner,{name:'Booth',serial:'OV-1',model:'Mini',locationId:location.id});
 store.memberships.setMember(owner,staff.id,'finance',[location.id]);const ws=owner.workspaceId,now=Date.now();
 db.prepare("INSERT INTO reported_payments(workspace_id,transaction_id,device_id,amount_minor,currency,occurred_at,received_at,source,location_id) VALUES (?,'p',?,9900,'CNY',?,?,'device',?)").run(ws,device.id,now,now,location.id);
 db.prepare("INSERT INTO device_orders(workspace_id,order_id,device_id,transaction_id,photo_count,photos_json,received_at,updated_at,location_id) VALUES (?,'o',?,'p',0,'[]',?,?,?)").run(ws,device.id,now,now,location.id);
 db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES ('cp',?,'o','cp',2000,'CNY','confirmed','channel',?,?)").run(ws,now,now);
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,runtime=await attachRuntime(server,store,{tickMs:50});let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});const context=await browser.newContext({viewport:{width:1440,height:900}}),session=store.createSession(staff.id);await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);const page=await context.newPage();page.setDefaultTimeout(6000);const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message));
  await page.goto(base+'/');assert.match(await page.locator('[data-overview-money="grossMinor"]').innerText(),/20\.00/);assert.match(await page.locator('[data-overview-revenue]').innerText(),/99\.00/);
  db.prepare("INSERT INTO refund_requests(id,workspace_id,order_id,request_key,requester_id,amount_minor,currency,reason,status,processor_source,created_at,updated_at) VALUES ('r',?,'o','r',?,500,'CNY','reason','succeeded','channel',?,?)").run(ws,owner.id,Date.now(),Date.now());
  await page.waitForFunction("document.querySelector('[data-overview-money=netMinor]')?.textContent.includes('15.00')");
  await Promise.all([page.waitForNavigation(),page.getByRole('link',{name:'Successful refunds',exact:true}).click()]);assert.ok(await page.getByRole('heading',{name:'Today’s successful refund records'}).isVisible());assert.match(await page.locator('main').innerText(),/5\.00/);
  await page.goto(base+'/');store.memberships.setMember(owner,staff.id,'operations',[location.id]);await page.locator('[data-overview-finance]').waitFor({state:'hidden'});assert.equal(await page.locator('[data-overview-money="netMinor"]').textContent(),'—');
  store.memberships.setMember(owner,staff.id,'finance',[location.id]);await page.locator('[data-overview-finance]').waitFor({state:'visible'});await page.waitForFunction("document.querySelector('[data-overview-money=netMinor]')?.textContent.includes('15.00')");
  await page.setViewportSize({width:390,height:844});assert.ok(await page.evaluate<boolean>('document.documentElement.scrollWidth <= innerWidth'));assert.deepEqual(errors,[]);
  store.revokeSession(session.token);await page.locator('[data-overview-finance]').waitFor({state:'hidden'});assert.equal(await page.locator('[data-overview-money="netMinor"]').textContent(),'—');
 }finally{await browser?.close();await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));db.close();store.close();await rm(directory,{recursive:true,force:true});}
});
