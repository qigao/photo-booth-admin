import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { chromium } from 'playwright-core';
import { PlatformStore } from '../../src/store.js';
import { createApp } from '../../src/app.js';

test('order print modals show partial progress and submit only remaining copies',{timeout:30000},async()=>{
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Print browser'),actor=store.createUser({email:'print-browser@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Booth',serial:randomUUID(),model:'Mini',locationId:location.id});
 const orderId=randomUUID(),now=Date.now();store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2000,currency:'CNY',paidAt:now,photoCount:0,photos:[]},now,'simulation');
 store.workflows.simulatePayment(actor,orderId,{requestKey:randomUUID()});const session=store.createSession(actor.id);
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
  const context=await browser.newContext({viewport:{width:1440,height:900}});await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);const page=await context.newPage();page.setDefaultTimeout(5000);
  const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message));
  await page.goto(base+'/orders/operations/'+orderId);
  await page.getByRole('button',{name:'Set print quantity',exact:true}).click();
  const plan=page.getByRole('dialog',{name:'Set print quantity',exact:true});await plan.getByLabel('Requested print copies').fill('2');await plan.getByLabel('Reason',{exact:true}).fill('Two-copy package');
  await Promise.all([page.waitForNavigation(),plan.getByRole('button',{name:'Confirm',exact:true}).click()]);
  const attempt=store.printJobs.summary(ws.id,orderId)!.attempts[0]!;
  store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'fulfillment',orderId,operationId:attempt.id,stage:'print',status:'failed',sequence:1,occurredAt:Date.now(),message:'Paper jam',printedCopies:1,wastedCopies:1},Date.now(),'simulation');
  await page.reload();const review=page.getByRole('dialog',{name:'Order review',exact:true});assert.ok(await review.getByText('Partially printed',{exact:true}).isVisible());
  assert.equal(await review.getByRole('button',{name:'Print remaining copies',exact:true}).count(),0);
  assert.match(await review.innerText(),/does not support the managed print protocol/);
  store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',printProtocol:1},Date.now(),'simulation');
  await page.reload();
  await review.getByRole('button',{name:'Print remaining copies',exact:true}).click();const remaining=page.getByRole('dialog',{name:'Print remaining copies',exact:true});assert.match(await remaining.textContent()??'',/Print 1 remaining copies/);
  await page.keyboard.press('Escape');await remaining.waitFor({state:'hidden'});await review.waitFor({state:'visible'});await review.getByRole('button',{name:'Print remaining copies',exact:true}).locator(':scope:focus').waitFor({state:'visible'});
  await review.getByRole('button',{name:'Print remaining copies',exact:true}).click();await remaining.getByLabel('Reason',{exact:true}).fill('Complete missing copy');
  await Promise.all([page.waitForNavigation(),remaining.getByRole('button',{name:'Confirm',exact:true}).click()]);
  assert.equal(store.printJobs.summary(ws.id,orderId)!.attempts.length,2);assert.equal(store.printJobs.summary(ws.id,orderId)!.attempts[1]!.copies,1);
  await page.getByText('Print attempts and consumables',{exact:true}).click();
  if(process.env.FRAME_BROWSER_SCREENSHOTS)await page.screenshot({path:process.env.FRAME_BROWSER_SCREENSHOTS+'/print-desktop.png'});
  await page.setViewportSize({width:390,height:844});assert.ok(await page.evaluate<boolean>('document.documentElement.scrollWidth <= innerWidth'));
  if(process.env.FRAME_BROWSER_SCREENSHOTS)await page.screenshot({path:process.env.FRAME_BROWSER_SCREENSHOTS+'/print-mobile.png'});
  assert.deepEqual(errors,[]);
 }finally{await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
