import test from 'node:test';
import assert from 'node:assert/strict';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import {mkdtemp,rm} from 'node:fs/promises';
import {join} from 'node:path';
import {tmpdir} from 'node:os';
import {chromium} from 'playwright-core';
import {PlatformStore} from '../../src/store.js';
import {createApp} from '../../src/app.js';
import {attachRuntime} from '../../src/devices/runtime.js';

test('Overview map stays read-only and removes open location evidence on scope/session revocation',{timeout:40000},async()=>{
 const directory=await mkdtemp(join(tmpdir(),'overview-map-')),store=new PlatformStore(join(directory,'test.sqlite'));
 const owner=store.createUser({email:'map-owner@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Map acceptance').id,role:'admin'});
 const staff=store.createUser({email:'map-staff@test.com',passwordHash:'unused',workspaceId:owner.workspaceId,role:'viewer'});
 const shop=store.devices.addLocation(owner,{name:'Harbour shop',address:'123 Harbour Road',latitude:31.23,longitude:121.47});
 const unpositioned=store.devices.addLocation(owner,{name:'Unpositioned shop'});
 store.devices.register(owner,{name:'Harbour booth',serial:'MAP-1',model:'Mini',locationId:shop.id});
 store.memberships.setMember(owner,staff.id,'manager',[shop.id,unpositioned.id]);
 const before=store.devices.locations(owner.workspaceId);
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
 const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,runtime=await attachRuntime(server,store,{tickMs:50});
 let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
  const context=await browser.newContext({viewport:{width:1440,height:900}}),session=store.createSession(staff.id);
  await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);
  // External raster tiles are irrelevant to local marker/list authorization.
  await context.route('**/*',route=>new URL(route.request().url()).origin===base?route.continue():route.abort());
  const page=await context.newPage();page.setDefaultTimeout(6000);
  const errors:string[]=[],writes:string[]=[];
  page.on('pageerror',error=>errors.push(error.message));
  page.on('request',request=>{if(request.method()==='POST')writes.push(request.url());});
  await page.goto(base+'/');
  const map=page.locator('[data-location-map]'),marker=map.locator('.location-pin[title^="Harbour shop:"]'),popup=page.locator('.leaflet-popup-content');
  await marker.waitFor({state:'visible'});
  await page.waitForFunction("document.querySelector('[data-overview-online]')?.textContent==='0/1'");
  await map.click({position:{x:70,y:90}});
  assert.equal(await page.locator('dialog[open]').count(),0);
  assert.equal(await page.getByRole('button',{name:'Add location here',exact:true}).count(),0);
  await marker.click();await popup.waitFor({state:'visible'});
  assert.match(await popup.innerText(),/Harbour shop[\s\S]*123 Harbour Road[\s\S]*0\/1 online[\s\S]*Harbour booth[\s\S]*unknown/);
  assert.equal(await popup.locator('button,a,form,input').count(),0);
  assert.equal(await page.locator('[data-map-manager]').count(),0);
  await page.keyboard.press('Escape');await popup.waitFor({state:'detached'});
  assert.equal(await marker.locator(':scope:focus').count(),1);
  await page.keyboard.press('Enter');await popup.waitFor({state:'visible'});
  await page.locator('.leaflet-popup-close-button').click();await popup.waitFor({state:'detached'});
  assert.equal(await marker.locator(':scope:focus').count(),1);
  const launcher=page.locator('[data-event-kind=locations]');await launcher.click();
  const list=page.getByRole('dialog',{name:'Locations',exact:true});await list.waitFor({state:'visible'});
  const card=list.locator('[data-location-id]').filter({hasText:'Unpositioned shop'});
  await card.getByRole('button',{name:'View status',exact:true}).click();
  await list.waitFor({state:'hidden'});assert.match(await popup.innerText(),/Unpositioned shop[\s\S]*0\/0 online/);
  await page.keyboard.press('Escape');await popup.waitFor({state:'detached'});
  assert.equal(await launcher.locator(':scope:focus').count(),1);
  await page.setViewportSize({width:390,height:844});await launcher.click();await list.waitFor({state:'visible'});
  assert.ok(await page.evaluate<boolean>('document.documentElement.scrollWidth <= innerWidth'));
  await list.locator('[data-location-id]').filter({hasText:'Harbour shop'}).getByRole('button',{name:'Show on map',exact:true}).click();
  await popup.waitFor({state:'visible'});assert.match(await popup.innerText(),/Harbour booth/);
  await page.keyboard.press('Escape');await popup.waitFor({state:'detached'});
  assert.equal(await marker.locator(':scope:focus').count(),1);
  await page.keyboard.press('Enter');await popup.waitFor({state:'visible'});
  assert.deepEqual(writes,[]);assert.deepEqual(store.devices.locations(owner.workspaceId),before);

  // A map popup must not pin revoked location/device names while the live header changes scope.
  store.memberships.setMember(owner,staff.id,'manager',[unpositioned.id]);
  await page.waitForFunction("document.querySelector('[data-overview-online]')?.textContent==='0/0'");
  await marker.waitFor({state:'hidden'});await popup.waitFor({state:'detached'});
  assert.doesNotMatch(await map.innerText(),/Harbour shop|Harbour booth|123 Harbour Road/);
  await launcher.click();await list.waitFor({state:'visible'});
  assert.doesNotMatch(await list.innerText(),/Harbour shop|Harbour booth/);
  await list.getByRole('button',{name:'View status',exact:true}).click();await popup.waitFor({state:'visible'});
  store.revokeSession(session.token);
  await page.waitForFunction("document.querySelector('[data-overview-online]')?.textContent==='—'");
  await popup.waitFor({state:'detached'});
  assert.equal(await page.locator('[data-location-cards]').innerText(),'');
  assert.doesNotMatch(await page.locator('[data-fleet-summary]').innerText(),/2 locations|1 devices/);

  // Hold real HTTP data while access changes before the first WS snapshot arrives.
  const nextSession=store.createSession(staff.id);
  await context.addCookies([{name:'frame_session',value:nextSession.token,url:base,httpOnly:true,sameSite:'Lax'}]);
  let release!:()=>void,received!:()=>void,delivered!:()=>void,held=false;
  const barrier=new Promise<void>(resolve=>{release=resolve;}),captured=new Promise<void>(resolve=>{received=resolve;}),delivery=new Promise<void>(resolve=>{delivered=resolve;});
  let connect!:()=>void;
  const connectBarrier=new Promise<void>(resolve=>{connect=resolve;});
  await page.routeWebSocket('**/events',async socket=>{await connectBarrier;socket.connectToServer();});
  await page.route('**/locations/map',async route=>{
   if(held){await route.continue();return;}held=true;
   const response=await route.fetch();received();await barrier;await route.fulfill({response});delivered();
  });
  try{
   await page.goto(base+'/');await captured;
   store.memberships.setMember(owner,staff.id,'manager',[shop.id]);
   connect();
   await page.waitForFunction("document.querySelector('[data-overview-online]')?.textContent==='0/1'");
   await marker.waitFor({state:'visible'});
   release();await delivery;
   await page.evaluate('new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))');
   await launcher.click();await list.waitFor({state:'visible'});
   assert.doesNotMatch(await list.innerText(),/Unpositioned shop/);
   assert.match(await list.innerText(),/Harbour shop/);
   await page.keyboard.press('Escape');await list.waitFor({state:'hidden'});
   assert.ok(await launcher.locator(':scope:focus').count());
  }finally{release();connect();}
  const emptyOwner=store.createUser({email:'empty-map@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Empty map').id,role:'admin'});
  const emptySession=store.createSession(emptyOwner.id);
  await context.addCookies([{name:'frame_session',value:emptySession.token,url:base,httpOnly:true,sameSite:'Lax'}]);
  await page.goto(base+'/');await launcher.click();await list.waitFor({state:'visible'});
  await list.getByText('No locations yet. Add a venue to begin.',{exact:true}).waitFor({state:'visible'});
  assert.equal(await map.locator('.location-pin').count(),0);
  assert.ok(await page.evaluate<boolean>('document.documentElement.scrollWidth <= innerWidth'));

  // The shared map script must preserve the editable page's own modal keyboard behavior.
  const ownerSession=store.createSession(owner.id);
  await context.addCookies([{name:'frame_session',value:ownerSession.token,url:base,httpOnly:true,sameSite:'Lax'}]);
  await page.goto(base+'/locations');await marker.waitFor({state:'visible'});
  await map.click({position:{x:70,y:90}});await popup.waitFor({state:'visible'});
  assert.ok(await popup.getByRole('button',{name:'Add location here',exact:true}).isVisible());
  await page.keyboard.press('Escape');await popup.waitFor({state:'detached'});
  assert.equal(await map.locator(':scope:focus').count(),1);
  await marker.focus();await page.keyboard.press('Enter');await popup.waitFor({state:'visible'});
  await popup.getByRole('button',{name:'Edit address / status',exact:true}).click();
  const editor=page.getByRole('dialog',{name:'Edit Harbour shop',exact:true});await editor.waitFor({state:'visible'});
  for(let index=0;index<12;index++){
   await page.keyboard.press('Tab');
   assert.ok(await page.evaluate<boolean>('document.querySelector("[data-map-manager]").contains(document.activeElement)'));
  }
  await page.keyboard.press('Escape');await editor.waitFor({state:'hidden'});
  assert.equal(await marker.locator(':scope:focus').count(),1);
  assert.deepEqual(store.devices.locations(owner.workspaceId),before);
  assert.deepEqual(errors,[]);
 }finally{await browser?.close();await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();await rm(directory,{recursive:true,force:true});}
});
