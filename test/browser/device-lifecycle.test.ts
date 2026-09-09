import test from 'node:test';
import assert from 'node:assert/strict';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import {chromium} from 'playwright-core';
import {PlatformStore} from '../../src/store.js';
import {createApp} from '../../src/app.js';

test('relocation modal selects only permitted destinations and rechecks revoked scope',{timeout:45000},async()=>{
 const store=new PlatformStore(':memory:'),owner=store.createUser({email:'move-owner@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Moves').id,role:'admin'}),staff=store.createUser({email:'move-manager@test.com',passwordHash:'unused',workspaceId:owner.workspaceId,role:'viewer'});
 const source=store.devices.addLocation(owner,{name:'Source shop'}),target=store.devices.addLocation(owner,{name:'Destination shop'}),hidden=store.devices.addLocation(owner,{name:'Hidden shop'}),device=store.devices.register(owner,{name:'Moving booth',serial:'MOVE-1',model:'Mini',locationId:source.id});
 store.memberships.setMember(owner,staff.id,'manager',[source.id,target.id]);
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:{channel:'chrome',headless:true});const context=await browser.newContext({viewport:{width:1440,height:900}}),session=store.createSession(staff.id);await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);const page=await context.newPage();page.setDefaultTimeout(6000);const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message));const path=base+`/devices/${device.id}/lifecycle`;await page.goto(path);
  const opener=page.locator('#open-relocate');await opener.click();const dialog=page.getByRole('dialog',{name:'Relocate within dealer',exact:true}),select=dialog.getByRole('combobox',{name:'Destination location',exact:true});await select.selectOption(target.id);assert.deepEqual(await select.locator('option').allTextContents(),['Choose a location','Destination shop']);assert.doesNotMatch(await dialog.innerText(),/Hidden shop|Source shop/);
  await page.keyboard.press('Escape');await opener.locator(':scope:focus').waitFor({state:'visible'});await opener.click();await select.selectOption(target.id);await dialog.getByLabel('Reason',{exact:true}).fill('Move to destination');await Promise.all([page.waitForNavigation(),dialog.getByRole('button',{name:'Relocate within dealer',exact:true}).click()]);const moved=store.lifecycle.details(owner,device.id);assert.equal(moved.locationId,target.id);assert.equal(moved.lifecycleState,'delivered');assert.ok(moved.events.some(event=>event.reason==='Move to destination'));
  await page.setViewportSize({width:390,height:844});await opener.click();assert.ok(await page.evaluate<boolean>('document.documentElement.scrollWidth<=innerWidth'));await select.selectOption(source.id);await dialog.getByLabel('Reason',{exact:true}).fill('Old permission');store.memberships.setMember(owner,staff.id,'manager',[target.id]);const [denied]=await Promise.all([page.waitForNavigation(),dialog.getByRole('button',{name:'Relocate within dealer',exact:true}).click()]);assert.equal(denied?.status(),403);assert.deepEqual(store.lifecycle.details(owner,device.id),moved);
  await page.goto(path);await opener.click();assert.match(await dialog.innerText(),/No other permitted locations/);assert.equal(await dialog.getByRole('button',{name:'Relocate within dealer',exact:true}).isDisabled(),true);assert.deepEqual(errors,[]);
 }finally{await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
