import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { chromium } from 'playwright-core';
import { PlatformStore } from '../../src/store.js';
import { createApp } from '../../src/app.js';
test('finance case modal tracks assignment and independent corrected-evidence resolution',{timeout:30000},async()=>{
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Case browser'),actor=store.createUser({email:'case-browser@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'}),reviewer=store.createUser({email:'case-reviewer@test.com',passwordHash:'unused',workspaceId:ws.id,role:'viewer'});
 const l=store.devices.addLocation(actor,{name:'Shop'});store.memberships.setMember(actor,reviewer.id,'finance',[l.id]);const d=store.devices.register(actor,{name:'Booth',serial:randomUUID(),model:'Mini',locationId:l.id});
 const at=Date.now()-1000,orderId=randomUUID();store.telemetry.ingest(d,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:1000,currency:'CNY',paidAt:at,photoCount:0,photos:[]},at,'simulation');
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
  const context=await browser.newContext({viewport:{width:1440,height:900},reducedMotion:'reduce'}),session=store.createSession(actor.id);await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);const page=await context.newPage();page.setDefaultTimeout(5000);const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message));
  await page.goto(base+'/settlements?source=simulation&view=reconciliation&pageSize=10');
  const track=page.getByRole('button',{name:'Track difference',exact:true});await track.click();const creation=page.getByRole('dialog',{name:'Track reconciliation difference',exact:true});await creation.waitFor({state:'visible'});assert.equal(store.settlements.cases.list(ws.id,null).length,0);await page.keyboard.press('Escape');await creation.waitFor({state:'hidden'});assert.equal(store.settlements.cases.list(ws.id,null).length,0);await track.click();await Promise.all([page.waitForNavigation(),creation.getByRole('button',{name:'Confirm case creation',exact:true}).click()]);assert.equal(new URL(page.url()).searchParams.get('view'),'reconciliation');assert.equal(new URL(page.url()).searchParams.get('pageSize'),'10');
  const id=new URL(page.url()).searchParams.get('case')!;
  await page.getByRole('button',{name:'Claim case',exact:true}).click();const claim=page.getByRole('dialog',{name:'Claim case',exact:true});await claim.waitFor({state:'visible'});await page.keyboard.press('Escape');await claim.waitFor({state:'hidden'});await page.getByRole('dialog',{name:'Reconciliation case',exact:true}).waitFor({state:'visible'});
  await page.getByRole('button',{name:'Claim case',exact:true}).click();await Promise.all([page.waitForNavigation(),claim.getByRole('button',{name:'Confirm',exact:true}).click()]);
  assert.equal(store.settlements.cases.get(ws.id,id,null).ownerId,actor.id);
  store.workflows.simulatePayment(actor,orderId,{requestKey:'case-payment'});store.settlements.addRule(actor,{locationId:l.id,currency:'CNY',effectiveAt:0,feeBps:0,fixedFeeMinor:0,platformBps:0});await page.reload();
  await page.getByRole('button',{name:'Submit resolution',exact:true}).click();const submit=page.getByRole('dialog',{name:'Submit resolution',exact:true});await submit.getByLabel('Evidence reference').fill('BANK-CASE-1000');await submit.getByLabel('Reason',{exact:true}).fill('Payment confirmed and contract rule recorded');await Promise.all([page.waitForNavigation(),submit.getByRole('button',{name:'Confirm',exact:true}).click()]);
  assert.equal(await page.getByRole('button',{name:'Approve resolution',exact:true}).count(),0);
  const reviewSession=store.createSession(reviewer.id);await context.addCookies([{name:'frame_session',value:reviewSession.token,url:base,httpOnly:true,sameSite:'Lax'}]);await page.reload();
  await page.getByRole('button',{name:'Approve resolution',exact:true}).click();const approve=page.getByRole('dialog',{name:'Approve resolution',exact:true});await approve.getByLabel('Reason',{exact:true}).fill('Independently checked statement');await Promise.all([page.waitForNavigation(),approve.getByRole('button',{name:'Confirm',exact:true}).click()]);
  assert.equal(store.settlements.cases.get(ws.id,id,null).status,'resolved');await page.getByText('Investigation history (4)',{exact:true}).click();
  if(process.env.FRAME_BROWSER_SCREENSHOTS)await page.screenshot({path:process.env.FRAME_BROWSER_SCREENSHOTS+'/case-desktop.png'});
  await page.setViewportSize({width:390,height:844});assert.ok(await page.evaluate<boolean>('document.documentElement.scrollWidth <= innerWidth'));
  if(process.env.FRAME_BROWSER_SCREENSHOTS)await page.screenshot({path:process.env.FRAME_BROWSER_SCREENSHOTS+'/case-mobile.png'});
  assert.deepEqual(errors,[]);
 }finally{await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
