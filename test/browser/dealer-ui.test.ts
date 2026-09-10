import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve, dirname } from 'node:path';
import { once } from 'node:events';
import { randomUUID } from 'node:crypto';
import type { AddressInfo } from 'node:net';
import { chromium } from 'playwright-core';
import { PlatformStore } from '../../src/store.js';
import { createApp } from '../../src/app.js';
import { hashPassword } from '../../src/auth.js';

test('dealer browser navigation and responsive filter layout', {timeout:60000}, async t=>{
 const directory=await mkdtemp(join(tmpdir(),'frame-browser-'));
 const store=new PlatformStore(join(directory,'database.sqlite'));
 const password='Browser-'+randomUUID();
 const owner=store.createUser({email:'ui-owner@example.test',passwordHash:await hashPassword(password),workspaceId:store.createWorkspace('Browser acceptance').id,role:'admin'});
 store.devices.addLocation(owner,{name:'Central shop'});
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
 const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
  const page=await browser.newPage({viewport:{width:1440,height:900}});page.setDefaultTimeout(5000);
  const errors:string[]=[];page.on('pageerror',error=>errors.push(error.message));
  await page.goto(base+'/login');await page.getByLabel('Email',{exact:true}).fill(owner.email);await page.getByLabel('Password',{exact:true}).fill(password);
  await Promise.all([page.waitForURL(base+'/'),page.getByRole('button',{name:'Sign in',exact:true}).click()]);
  await t.test('direct account creation, modal keyboard behavior and first-password replacement',async()=>{
   await page.goto(base+'/members');const create=page.getByRole('button',{name:'Create account',exact:true});await create.click();
   const dialog=page.getByRole('dialog',{name:'Create account',exact:true});await dialog.waitFor({state:'visible'});
   for(let index=0;index<16;index++){
    await page.keyboard.press('Tab');
    // Native dialogs may yield focus to browser chrome; background page controls must stay inert.
    assert.ok(await page.evaluate<boolean>('document.activeElement === document.body || document.activeElement.closest("dialog[open]") !== null'),'Tab must not focus background page controls');
   }
   await page.keyboard.press('Escape');await dialog.waitFor({state:'hidden'});assert.ok(await page.getByRole('button',{name:'Create account',exact:true}).locator(':scope:focus').count());
   await create.click();await dialog.getByLabel('Email',{exact:true}).fill('ui-clerk@example.test');
   await dialog.getByLabel('Initial password',{exact:true}).fill('Initial-'+password);await dialog.getByLabel('Confirm initial password',{exact:true}).fill('Initial-'+password);
   await dialog.getByRole('combobox',{name:/^Role/}).selectOption('clerk');await dialog.getByLabel('Central shop',{exact:true}).check();
   await dialog.getByLabel('Confirm initial password',{exact:true}).fill('Mismatch-'+password);const [mismatch]=await Promise.all([page.waitForNavigation(),dialog.getByRole('button',{name:'Create account',exact:true}).click()]);assert.equal(mismatch?.status(),422);await dialog.waitFor({state:'visible'});assert.match(await dialog.getByRole('alert').innerText(),/Passwords do not match/);assert.equal(await dialog.getByLabel('Email',{exact:true}).inputValue(),'ui-clerk@example.test');assert.equal(await dialog.getByRole('combobox',{name:/^Role/}).inputValue(),'clerk');assert.equal(await dialog.getByLabel('Central shop',{exact:true}).isChecked(),true);assert.equal(await dialog.getByLabel('Initial password',{exact:true}).inputValue(),'');assert.equal(await dialog.getByLabel('Confirm initial password',{exact:true}).inputValue(),'');assert.equal(store.credential('ui-clerk@example.test'),null);await dialog.getByLabel('Initial password',{exact:true}).fill('Initial-'+password);await dialog.getByLabel('Confirm initial password',{exact:true}).fill('Initial-'+password);

   await Promise.all([page.waitForNavigation(),dialog.getByRole('button',{name:'Create account',exact:true}).click()]);
   assert.ok(await page.getByRole('cell',{name:'ui-clerk@example.test',exact:true}).isVisible());assert.ok(store.credential('ui-clerk@example.test')?.mustChangePassword);
   const context=await browser!.newContext();const memberPage=await context.newPage();memberPage.setDefaultTimeout(5000);
   try{
    await memberPage.goto(base+'/login');await memberPage.getByLabel('Email',{exact:true}).fill('ui-clerk@example.test');await memberPage.getByLabel('Password',{exact:true}).fill('Initial-'+password);
    await Promise.all([memberPage.waitForURL(base+'/password'),memberPage.getByRole('button',{name:'Sign in',exact:true}).click()]);
    await memberPage.getByLabel('New password',{exact:true}).fill('Changed-'+password);await memberPage.getByLabel('Confirm new password',{exact:true}).fill('Mismatch-'+password);
    await Promise.all([memberPage.waitForNavigation(),memberPage.getByRole('button',{name:'Save password'}).click()]);
    assert.equal(await memberPage.getByRole('alert').textContent(),'Passwords do not match');assert.ok(store.credential('ui-clerk@example.test')?.mustChangePassword);
    await memberPage.getByLabel('New password',{exact:true}).fill('Changed-'+password);await memberPage.getByLabel('Confirm new password',{exact:true}).fill('Changed-'+password);
    await Promise.all([memberPage.waitForURL(base+'/'),memberPage.getByRole('button',{name:'Save password'}).click()]);
    assert.equal(Boolean(store.credential('ui-clerk@example.test')?.mustChangePassword),false);
    assert.equal((await memberPage.goto(base+'/members'))?.status(),403);
   }finally{await context.close();}
  });
  await t.test('location modal saves refresh the table and discard leaves data unchanged',async()=>{
   await page.goto(base+'/locations');
   await page.getByRole('button',{name:'Add location',exact:true}).click();
   const modal=page.getByRole('dialog',{name:'Add location',exact:true});
   await modal.getByLabel('Location name',{exact:true}).fill('Browser venue');
   await modal.getByLabel('Address',{exact:true}).fill('123 Demo Street');
   await modal.getByRole('button',{name:'Save location',exact:true}).click();
   await modal.waitFor({state:'hidden'});
   const row=page.getByRole('row').filter({hasText:'Browser venue'});
   await row.waitFor({state:'visible'});
   await page.locator('[data-event-kind=locations]').click();
   await page.locator('[data-location-cards]').getByRole('link',{name:'Browser venue',exact:true}).click();
   const edit=page.getByRole('dialog',{name:'Edit Browser venue',exact:true});
   await edit.getByLabel('Address',{exact:true}).fill('Discard this address');
   page.once('dialog',dialog=>dialog.accept());
   const refreshed=page.waitForResponse(response=>response.url()===base+'/locations/map');
   await page.keyboard.press('Escape');await edit.waitFor({state:'hidden'});await (await refreshed).finished();
   await page.locator('[data-location-cards]').getByRole('link',{name:'Browser venue',exact:true}).waitFor({state:'visible'});
   assert.ok((await row.textContent())?.includes('123 Demo Street'));
   await page.locator('[data-location-cards]').getByRole('link',{name:'Browser venue',exact:true}).click();
   assert.equal(await edit.getByLabel('Address',{exact:true}).inputValue(),'123 Demo Street');
   await edit.getByLabel('Address',{exact:true}).fill('456 Updated Street');
   await edit.getByRole('combobox',{name:/^Operating status/}).selectOption('maintenance');
   await edit.getByRole('button',{name:'Save location',exact:true}).click();await edit.waitFor({state:'hidden'});
   await row.filter({hasText:'456 Updated Street'}).waitFor({state:'visible'});
   assert.ok((await row.textContent())?.includes('maintenance'));
   const card=page.locator('[data-location-cards] article').filter({hasText:'Browser venue'});
   await card.getByRole('button',{name:'Location actions',exact:true}).click();
   page.once('dialog',dialog=>dialog.accept());await page.getByRole('button',{name:'Delete location',exact:true}).click();
   await row.waitFor({state:'hidden'});
  });
  await t.test('register, discard edits, save and delete device through modals',async()=>{
   await page.goto(base+'/devices');await page.getByRole('button',{name:'Register device',exact:true}).click();
   const registration=page.getByRole('dialog',{name:'Register device',exact:true});
   await registration.getByLabel('Device name',{exact:true}).fill('Browser booth');
   await registration.getByLabel('Serial number',{exact:true}).fill('BROWSER-CRUD-01');
   await Promise.all([page.waitForURL(/\/devices\/[^/]+$/),registration.getByRole('button',{name:'Register device',exact:true}).click()]);
   const detailUrl=page.url();await page.getByRole('heading',{name:'Browser booth',exact:true}).waitFor();
   await page.getByRole('link',{name:'Edit device',exact:true}).click();
   const editor=page.getByRole('dialog',{name:'Edit device',exact:true});
   await editor.getByLabel('Device name',{exact:true}).fill('Discarded booth');
   page.once('dialog',dialog=>dialog.accept());await page.keyboard.press('Escape');await editor.waitFor({state:'hidden'});
   assert.equal(page.url(),detailUrl);
   await page.getByRole('link',{name:'Edit device',exact:true}).click();
   assert.equal(await editor.getByLabel('Device name',{exact:true}).inputValue(),'Browser booth');
   await editor.getByLabel('Device name',{exact:true}).fill('Updated browser booth');
   await Promise.all([page.waitForNavigation(),editor.getByRole('button',{name:'Save changes',exact:true}).click()]);
   await page.getByRole('heading',{name:'Updated browser booth',exact:true}).waitFor();
   await page.getByText('More options',{exact:true}).click();await page.getByRole('link',{name:'Delete device',exact:true}).click();
   await Promise.all([page.waitForURL(base+'/devices'),page.getByRole('dialog',{name:'Delete device',exact:true}).getByRole('button',{name:'Delete device',exact:true}).click()]);
   assert.equal(await page.getByRole('link',{name:'Updated browser booth',exact:true}).count(),0);
  });
  await t.test('member access changes and deactivation affect an already signed-in browser',async()=>{
   const context=await browser!.newContext();const memberPage=await context.newPage();memberPage.setDefaultTimeout(5000);
   try{
    await memberPage.goto(base+'/login');await memberPage.getByLabel('Email',{exact:true}).fill('ui-clerk@example.test');await memberPage.getByLabel('Password',{exact:true}).fill('Changed-'+password);
    await Promise.all([memberPage.waitForURL(base+'/'),memberPage.getByRole('button',{name:'Sign in',exact:true}).click()]);
    await page.goto(base+'/members');const row=page.getByRole('row').filter({hasText:'ui-clerk@example.test'});
    await row.getByRole('button',{name:'Manage',exact:true}).click();const editor=page.getByRole('dialog',{name:'Edit member',exact:true});
    await editor.getByRole('combobox',{name:/^Role/}).selectOption('viewer');await editor.getByLabel('Central shop',{exact:true}).check();
    await Promise.all([page.waitForNavigation(),editor.getByRole('button',{name:'Save access',exact:true}).click()]);
    assert.ok((await row.textContent())?.includes('Read only'));
    assert.equal((await memberPage.goto(base+'/devices'))?.status(),200);
    assert.equal(await memberPage.getByRole('button',{name:'Register device',exact:true}).count(),0);
    await row.getByRole('button',{name:'Manage',exact:true}).click();await editor.getByText('Deactivate member',{exact:true}).click();
    await editor.getByLabel("Revoke this dealer's access immediately",{exact:true}).check();
    await Promise.all([page.waitForNavigation(),editor.getByRole('button',{name:'Deactivate',exact:true}).click()]);
    const response=await memberPage.goto(base+'/devices');
    assert.ok(response?.status()===403||new URL(memberPage.url()).pathname==='/login','disabled member must lose access in the existing session');
   }finally{await context.close();}
  });
  await t.test('one overview and icon-only windows load with Alpine AJAX and show message details',async()=>{
   const location=store.devices.locations(owner.workspaceId)[0]!;
   const device=store.devices.register(owner,{name:'Event booth',serial:'EVENT-UI-01',model:'Mini',locationId:location.id});
   store.telemetry.received(device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'1',config:'1'},true);
   await page.goto(base+'/dealer');await page.waitForURL(base+'/');
   assert.equal(await page.getByRole('link',{name:'Dealer home',exact:true}).count(),0);
   assert.equal(await page.getByRole('heading',{name:'Orders and photos',exact:true}).count(),0);
   const trigger=page.locator('[data-event-kind=mqtt]');
   assert.equal((await trigger.innerText()).trim(),'');
   const response=page.waitForResponse(r=>new URL(r.url()).pathname==='/events/panel/mqtt');
   await trigger.click();assert.equal((await response).request().headers()['x-alpine-request'],'true');
   const modal=page.locator('#event-dialog');await modal.waitFor({state:'visible'});
   await modal.getByRole('button',{name:/RX.*heartbeat.*Event booth/}).click();
   const message=page.locator('#event-message');await message.waitFor({state:'visible'});
   assert.ok((await message.textContent())?.includes('available'));
   await page.keyboard.press('Escape');await message.waitFor({state:'hidden'});
   await page.keyboard.press('Escape');await modal.waitFor({state:'hidden'});
   let release!:()=>void;const gate=new Promise<void>(resolve=>{release=resolve;});
   await page.route('**/events/panel/mqtt?*',async route=>{const response=await route.fetch();await gate;try{await route.fulfill({response});}catch{}});
   await trigger.click();await modal.waitFor({state:'visible'});await page.keyboard.press('Escape');await modal.waitFor({state:'hidden'});release();
   await page.unrouteAll({behavior:'wait'});await page.waitForFunction('document.getElementById("event-content").textContent === ""');
   await page.getByRole('button',{name:'Hide activity windows',exact:true}).click();await trigger.waitFor({state:'hidden'});
   await page.getByRole('button',{name:'Show activity windows',exact:true}).click();await trigger.waitFor({state:'visible'});
   await page.locator('[data-event-kind=locations]').click();await page.locator('#locations-dialog').waitFor({state:'visible'});await page.keyboard.press('Escape');
   await page.goto(base+'/analytics');assert.equal(await page.getByRole('heading',{name:'Device data',exact:true}).count(),0);assert.equal(await page.locator('select[name=source]').count(),0);
  });
  await t.test('all navigation entries can be reached on a short desktop viewport',async()=>{
   await page.goto(base+'/');await page.setViewportSize({width:1440,height:720});
   const audit=page.getByRole('navigation',{name:'Main navigation'}).getByRole('link',{name:'Audit history',exact:true});
   await audit.scrollIntoViewIfNeeded();
   const bounds=await audit.boundingBox();assert.ok(bounds);
   assert.ok(bounds.y>=0&&bounds.y+bounds.height<=720,'last navigation entry must scroll into the viewport');
   await audit.click();await page.waitForURL(base+'/audit');
  });
  await t.test('desktop filters use available width instead of one tall column',async()=>{
   await page.setViewportSize({width:1440,height:900});await page.goto(base+'/analytics');
   const first=await page.locator('.analytics-filters input[name="from"]').boundingBox();
   const second=await page.locator('.analytics-filters input[name="to"]').boundingBox();
   const panel=await page.locator('.analytics-filters').boundingBox();assert.ok(first&&second&&panel);
   assert.ok(Math.abs(first.y-second.y)<2,'date filters must share a row on desktop');
   assert.ok(panel.height<320,'filter panel must not displace the financial summary below a full screen');
  });
  await t.test('mobile menu reaches bottom entries and closes with Escape',async()=>{
   await page.setViewportSize({width:390,height:844});await page.goto(base+'/members');
   const toggle=page.locator('.mobile-toggle');await toggle.click();
   const audit=page.getByRole('navigation',{name:'Main navigation'}).getByRole('link',{name:'Audit history',exact:true});
   await audit.scrollIntoViewIfNeeded();const bounds=await audit.boundingBox();assert.ok(bounds);
   assert.ok(bounds.y>=65&&bounds.y+bounds.height<=844,'mobile navigation must scroll within the screen');
   await page.keyboard.press('Escape');await page.locator('#main-navigation').waitFor({state:'hidden'});
  });
  await t.test('mobile filters remain within the viewport',async()=>{
   await page.goto(base+'/analytics');
   assert.ok(await page.evaluate<boolean>('document.documentElement.scrollWidth <= window.innerWidth'));
   const filters=page.locator('.analytics-filters');
   for(const control of await filters.locator('input:not([type=hidden]),select,button').all()){
    const rect=await control.boundingBox();assert.ok(rect);assert.ok(rect.x>=0&&rect.x+rect.width<=390);
   }
  });
  await t.test('day, week and month controls update the rendered chart filters',async()=>{
   await page.setViewportSize({width:1440,height:900});await page.goto(base+'/analytics');
   for(const period of ['week','month','day']){
    const label={day:'日',week:'周',month:'月'}[period as 'day'|'week'|'month'];
    await Promise.all([page.waitForResponse(response=>response.url().includes('/analytics/data?')),page.getByRole('radio',{name:label,exact:true}).check()]);
    await page.waitForFunction('new URL(location.href).searchParams.get("period") === '+JSON.stringify(period));
    assert.equal(new URL(page.url()).searchParams.get('period'),period);
    assert.ok(await page.getByRole('radio',{name:label,exact:true}).isChecked());
    await page.locator('[data-chart="revenue"] canvas').first().waitFor({state:'visible'});
   }
  });
  assert.deepEqual(errors,[]);
 }finally{
  await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();
  const target=resolve(directory);assert.equal(dirname(target),resolve(tmpdir()));assert.ok(target.split(/[\\/]/).at(-1)?.startsWith('frame-browser-'));
  await rm(target,{recursive:true,force:true});
 }
});
