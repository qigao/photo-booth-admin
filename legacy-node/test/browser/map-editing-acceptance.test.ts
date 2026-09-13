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

test('Locations map accepts address failure, keyboard coordinates and pin dragging',{timeout:30000},async()=>{
 const directory=await mkdtemp(join(tmpdir(),'map-editing-')),store=new PlatformStore(join(directory,'test.sqlite'));
 const owner=store.createUser({email:'map-edit-owner@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Map editing acceptance').id,role:'admin'});
 store.devices.addLocation(owner,{name:'Existing shop',address:'1 Main Street',latitude:31.2,longitude:121.5});
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
 const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
  const context=await browser.newContext({viewport:{width:1440,height:900}});
  const blankTile=Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=','base64');
  await context.route('**/*',route=>new URL(route.request().url()).origin===base?route.continue():route.fulfill({status:200,contentType:'image/png',body:blankTile}));
  const page=await context.newPage();page.setDefaultTimeout(6000);
  const errors:string[]=[];page.on('pageerror',error=>errors.push(error.message));
  let searchMode:'error'|'success'='error';
  await page.route('**/locations/search',route=>route.fulfill({status:searchMode==='error'?503:200,contentType:'application/json',body:JSON.stringify(searchMode==='error'?{error:'Address service unavailable'}:{results:[{label:'Shanghai Main Street',latitude:31.21,longitude:121.51}]})}));
  const session=store.createSession(owner.id);await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);
  await page.goto(base+'/locations');
  const dialog=page.getByRole('dialog',{name:'Add location',exact:true});
  await page.getByRole('button',{name:'Add location',exact:true}).click();await dialog.waitFor({state:'visible'});
  const address=dialog.getByLabel('Address',{exact:true}),search=dialog.getByRole('button',{name:'Search address',exact:true}),results=dialog.locator('[data-address-results]');
  await address.fill('Unavailable address');await search.click();await assert.doesNotReject(async()=>results.getByText('Address service unavailable',{exact:true}).waitFor({state:'visible'}));
  searchMode='success';await address.fill('Shanghai Main Street');await search.click();await dialog.getByRole('button',{name:'Shanghai Main Street',exact:true}).click();
  assert.equal(await dialog.getByLabel('Latitude (WGS84)',{exact:true}).inputValue(),'31.210000');
  assert.equal(await dialog.getByLabel('Longitude (WGS84)',{exact:true}).inputValue(),'121.510000');
  const picker=dialog.locator('[data-location-picker]'),pin=picker.locator('.leaflet-marker-icon');await pin.waitFor({state:'visible'});
  const beforeDrag=await dialog.getByLabel('Latitude (WGS84)',{exact:true}).inputValue(),box=await pin.boundingBox();assert.ok(box);
  await page.mouse.move(box!.x+box!.width/2,box!.y+box!.height/2);await page.mouse.down();await page.mouse.move(box!.x+box!.width/2+35,box!.y+box!.height/2+25,{steps:5});await page.mouse.up();
  assert.notEqual(await dialog.getByLabel('Latitude (WGS84)',{exact:true}).inputValue(),beforeDrag);
  await dialog.locator('summary').click();const latitude=dialog.getByLabel('Latitude (WGS84)',{exact:true}),longitude=dialog.getByLabel('Longitude (WGS84)',{exact:true});
  await latitude.fill('31.220000');await latitude.press('Tab');await longitude.fill('121.520000');await longitude.press('Tab');
  assert.equal(await latitude.inputValue(),'31.220000');assert.equal(await longitude.inputValue(),'121.520000');
  const positionButton=dialog.getByRole('button',{name:'My position',exact:true});assert.equal(await positionButton.count(),1);assert.equal(await positionButton.isEnabled(),true);await positionButton.click();await page.waitForTimeout(200);assert.match(await dialog.locator('[data-map-error]').textContent()??'',/Position unavailable|Position is unavailable/);
  page.once('dialog',browserDialog=>void browserDialog.accept());await dialog.getByRole('button',{name:'Close editor',exact:true}).click();await dialog.waitFor({state:'hidden'});assert.deepEqual(errors,[]);
 }finally{await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();await rm(directory,{recursive:true,force:true});}
});
