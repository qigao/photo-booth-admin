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
  await t.test('all navigation entries can be reached on a short desktop viewport',async()=>{
   await page.goto(base+'/');await page.setViewportSize({width:1440,height:720});
   const audit=page.getByRole('navigation',{name:'Main navigation'}).getByRole('link',{name:'Audit history',exact:true});
   await audit.scrollIntoViewIfNeeded();
   const bounds=await audit.boundingBox();assert.ok(bounds);
   assert.ok(bounds.y>=0&&bounds.y+bounds.height<=720,'last navigation entry must scroll into the viewport');
   await audit.click();await page.waitForURL(base+'/audit');
  });
  await t.test('desktop filters use available width instead of one tall column',async()=>{
   await page.setViewportSize({width:1440,height:900});await page.goto(base+'/dealer');
   const first=await page.locator('.dealer-filters input[name="from"]').boundingBox();
   const second=await page.locator('.dealer-filters input[name="to"]').boundingBox();
   const panel=await page.locator('.dealer-filters').boundingBox();assert.ok(first&&second&&panel);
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
   await page.goto(base+'/dealer');
   assert.ok(await page.evaluate<boolean>('document.documentElement.scrollWidth <= window.innerWidth'));
   const filters=page.locator('.dealer-filters');
   for(const control of await filters.locator('input,select,button').all()){
    const rect=await control.boundingBox();assert.ok(rect);assert.ok(rect.x>=0&&rect.x+rect.width<=390);
   }
  });
  await t.test('day, week and month controls update the rendered chart filters',async()=>{
   await page.setViewportSize({width:1440,height:900});await page.goto(base+'/dealer');
   for(const period of ['week','month','day']){
    const label=period[0]!.toUpperCase()+period.slice(1);
    await page.getByRole('radio',{name:label,exact:true}).check();
    await Promise.all([page.waitForNavigation(),page.getByRole('button',{name:'Apply filters',exact:true}).click()]);
    assert.equal(new URL(page.url()).searchParams.get('period'),period);
    assert.ok(await page.getByRole('radio',{name:label,exact:true}).isChecked());
    await page.locator('[data-dealer-chart="trend"] canvas').first().waitFor({state:'visible'});
   }
  });
  assert.deepEqual(errors,[]);
 }finally{
  await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();
  const target=resolve(directory);assert.equal(dirname(target),resolve(tmpdir()));assert.ok(target.split(/[\\/]/).at(-1)?.startsWith('frame-browser-'));
  await rm(target,{recursive:true,force:true});
 }
});
