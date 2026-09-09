import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { chromium } from 'playwright-core';
import { PlatformStore } from '../../src/store.js';
import { createApp } from '../../src/app.js';

test('settlement receipt modals preserve pending balance until an independent user verifies',{timeout:30000},async()=>{
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Finance browser');
 const owner=store.createUser({email:'finance-owner@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'});
 const reviewer=store.createUser({email:'finance-reviewer@test.com',passwordHash:'unused',workspaceId:ws.id,role:'viewer'});
 const location=store.devices.addLocation(owner,{name:'Shop'});store.memberships.setMember(owner,reviewer.id,'finance',[location.id]);
 const device=store.devices.register(owner,{name:'Booth',serial:randomUUID(),model:'Mini',locationId:location.id});
 const at=Date.now()-60000,orderId=randomUUID();store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2000,currency:'CNY',paidAt:at,photoCount:0,photos:[]},at,'simulation');
 store.workflows.simulatePayment(owner,orderId,{requestKey:randomUUID()},at);
 store.settlements.addRule(owner,{locationId:location.id,currency:'CNY',effectiveAt:0,feeBps:0,fixedFeeMinor:0,platformBps:0});store.settlements.sync(owner,location.id);
 const bill=store.settlements.createBill(owner,{locationId:location.id,source:'simulation',currency:'CNY',from:at-1000,to:at+1000,requestKey:randomUUID()});
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
  const context=await browser.newContext({viewport:{width:1440,height:900},reducedMotion:'reduce'}),session=store.createSession(owner.id);
  await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);const page=await context.newPage();page.setDefaultTimeout(5000);
  const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message));await page.goto(base+'/settlements/'+bill.id);
  assert.equal(await page.getByRole('button',{name:'Review & freeze'}).count(),0);
  store.settlements.reviewBill(reviewer,bill.id);store.settlements.makePayable(owner,bill.id);await page.reload();
  await page.getByRole('button',{name:'Record receipt',exact:true}).click();const receipt=page.getByRole('dialog',{name:'Record receipt',exact:true});
  await receipt.getByLabel('Received at · Shanghai').fill(new Date(at+28800000).toISOString().slice(0,16));await receipt.getByLabel('Receipt reference').fill('BANK-BROWSER');await receipt.getByLabel('Reason',{exact:true}).fill('Statement receipt');
  await Promise.all([page.waitForNavigation(),receipt.getByRole('button',{name:'Confirm',exact:true}).click()]);
  assert.equal(store.settlements.bill(ws.id,bill.id,null).totals.pendingMinor,2000);
  assert.equal(await page.getByRole('button',{name:'Verify receipt',exact:true}).count(),0);
  const reviewSession=store.createSession(reviewer.id);await context.addCookies([{name:'frame_session',value:reviewSession.token,url:base,httpOnly:true,sameSite:'Lax'}]);await page.reload();
  await page.getByRole('button',{name:'Verify receipt',exact:true}).click();const verify=page.getByRole('dialog',{name:'Verify receipt',exact:true});
  await page.keyboard.press('Escape');await verify.waitFor({state:'hidden'});assert.ok(await page.getByRole('dialog',{name:'Settlement bill',exact:true}).isVisible());
  await page.getByRole('button',{name:'Verify receipt',exact:true}).click();await verify.getByLabel('Reason',{exact:true}).fill('Independently matched statement');
  await Promise.all([page.waitForNavigation(),verify.getByRole('button',{name:'Confirm',exact:true}).click()]);
  assert.equal(store.settlements.bill(ws.id,bill.id,null).totals.pendingMinor,0);
  assert.ok(await page.getByText('Independently verified',{exact:true}).isVisible());
  if(process.env.FRAME_BROWSER_SCREENSHOTS)await page.screenshot({path:process.env.FRAME_BROWSER_SCREENSHOTS+'/settlement-desktop.png'});
  await page.setViewportSize({width:390,height:844});assert.ok(await page.evaluate<boolean>('document.documentElement.scrollWidth <= innerWidth'));
  if(process.env.FRAME_BROWSER_SCREENSHOTS)await page.screenshot({path:process.env.FRAME_BROWSER_SCREENSHOTS+'/settlement-mobile.png'});
  assert.deepEqual(errors,[]);
 }finally{await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
