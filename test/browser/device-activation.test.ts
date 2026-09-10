import test from 'node:test';
import assert from 'node:assert/strict';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import {chromium} from 'playwright-core';
import {PlatformStore} from '../../src/store.js';
import {createApp} from '../../src/app.js';

test('delivery, activation, disable and resume modals require fresh authorized physical evidence',{timeout:45000},async()=>{
 const store=new PlatformStore(':memory:');
 const owner=store.createUser({email:'activation-owner@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Activation').id,role:'admin'});
 const manager=store.createUser({email:'activation-manager@test.com',passwordHash:'unused',workspaceId:owner.workspaceId,role:'viewer'});
 const location=store.devices.addLocation(owner,{name:'Activation shop'});
 const device=store.devices.register(owner,{name:'Activation booth',serial:'ACTIVATE-1',model:'Mini',locationId:location.id});
 store.memberships.setMember(owner,manager.id,'manager',[location.id]);
 const originalToken=store.devices.issueCredential(owner,device.id);
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
 const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try {
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
  const context=await browser.newContext({viewport:{width:1440,height:900}});
  await context.route('**/*',route=>new URL(route.request().url()).origin===base?route.continue():route.abort());
  const session=store.createSession(manager.id);await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);
  const page=await context.newPage();page.setDefaultTimeout(6000);const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message));
  const details=()=>store.lifecycle.details(owner,device.id);
  const open=async(action:string)=>{await page.locator(`#open-${action}`).click();const dialog=page.locator(`#lifecycle-${action}`);await dialog.waitFor({state:'visible'});return dialog;};
  const submit=async(action:string,reason:string)=>{const dialog=page.locator(`#lifecycle-${action}`);await dialog.getByLabel('Reason',{exact:true}).fill(reason);const [response]=await Promise.all([page.waitForNavigation(),dialog.getByRole('button',{name:/^(Record delivery|Activate physical device|Disable device|Resume device)$/}).click()]);return response?.status();};
  await page.goto(base+`/devices/${device.id}`);
  await Promise.all([page.waitForNavigation(),page.getByRole('link',{name:'Delivery and ownership',exact:true}).click()]);
  const lifecycleUrl=page.url();assert.equal(new URL(lifecycleUrl).pathname,`/devices/${device.id}/lifecycle`);
  const initial=details();
  for(const action of ['delivery','activate','disable','resume']) {
   const dialog=await open(action),reason=dialog.getByLabel('Reason',{exact:true});await reason.focus();
   await page.keyboard.press('Shift+Tab');await dialog.getByRole('button',{name:/^(Record delivery|Activate physical device|Disable device|Resume device)$/}).locator(':scope:focus').waitFor();
   await page.keyboard.press('Tab');await reason.locator(':scope:focus').waitFor();
   await page.keyboard.press('Escape');await page.locator(`#open-${action}:focus`).waitFor();
  }
  assert.deepEqual(details(),initial);
  await open('delivery');assert.equal(await submit('delivery','Delivered to shop'),200);
  assert.equal(details().lifecycleState,'delivered');assert.equal(store.devices.authenticate(device.id,originalToken),null);
  assert.equal(details().events.at(-1)!.actorId,manager.id);assert.match(await page.locator('main').innerText(),/Delivered to shop/);
  const delivered=details();
  await open('activate');assert.equal(await submit('activate','No heartbeat yet'),409);
  await page.locator('#lifecycle-activate').waitFor();assert.match(await page.locator('#lifecycle-activate').getByRole('alert').innerText(),/Fresh authenticated physical heartbeat/);assert.deepEqual(details(),delivered);
  const token=store.devices.issueCredential(owner,device.id);
  const heartbeat=(source:'device'|'simulation')=>{const current=store.devices.authenticate(device.id,token);assert.ok(current);store.telemetry.ingest(current,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'isolated-test',config:'1'},Date.now(),source);};
  heartbeat('simulation');assert.equal(await submit('activate','Simulation is insufficient'),409);assert.deepEqual(details(),delivered);
  heartbeat('device');assert.equal(await submit('activate','Physical-source test heartbeat'),200);assert.equal(details().lifecycleState,'active');
  await page.setViewportSize({width:390,height:844});const disable=await open('disable');assert.equal(await page.evaluate('document.documentElement.scrollWidth<=innerWidth'),true);assert.ok(await disable.isVisible());
  assert.equal(await submit('disable','Printer maintenance'),200);assert.equal(details().lifecycleState,'disabled');assert.equal(store.devices.authenticate(device.id,token),null);
  await open('resume');assert.equal(await submit('resume','Maintenance recorded'),200);assert.equal(details().lifecycleState,'delivered');
  const resumed=details();await open('activate');assert.equal(await submit('activate','Must reconnect first'),409);assert.deepEqual(details(),resumed);
  // Error rendering reopens the dialog on Alpine's next tick after navigation.
  await page.locator('#lifecycle-activate').waitFor({state:'visible'});
  await page.keyboard.press('Escape');await page.locator('#open-activate:focus').waitFor();
  await open('disable');store.memberships.setMember(owner,manager.id,'viewer',[location.id]);assert.equal(await submit('disable','Revoked form'),403);assert.deepEqual(details(),resumed);
  assert.equal((await page.goto(lifecycleUrl))?.status(),200);assert.equal(await page.locator('#open-disable').count(),0);assert.equal(await page.locator('dialog[id^="lifecycle-"]').count(),0);
  assert.deepEqual(details().events.map(e=>[e.action,e.reason,e.actorId]),[['delivered','Delivered to shop',manager.id],['activated','Physical-source test heartbeat',manager.id],['disabled','Printer maintenance',manager.id],['resumed','Maintenance recorded',manager.id]]);
  assert.deepEqual(errors,[]);
 } finally {await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
