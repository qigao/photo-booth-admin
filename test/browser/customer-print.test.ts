import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { chromium } from 'playwright-core';
import sharp from 'sharp';
import { PlatformStore } from '../../src/store.js';
import { createApp } from '../../src/app.js';

test('customer mobile flow claims explicitly, selects payment and prints once; admin dialogs are keyboard accessible',{timeout:45000},async()=>{
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Customer browser'),actor=store.createUser({email:'customer-browser@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Main shop'}),device=store.devices.register(actor,{name:'Album booth',serial:randomUUID(),model:'Mini',locationId:location.id});
 store.customerPrint.saveSettings(actor,device.id,{mode:'deferred',copies:2,enabledPrinter:true,expectedRevision:store.customerPrint.settings(actor,device.id).revision});
 store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',printProtocol:1},Date.now(),'simulation');
 const orderId=randomUUID(),now=Date.now();store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2000,currency:'CNY',paidAt:now,photoCount:1,photos:[`${ws.id}/${device.id}/${orderId}/one.png`]},now,'simulation');
 const png=await sharp({create:{width:8,height:6,channels:3,background:'red'}}).png().toBuffer();
 const server=createApp({store,photoReader:async()=>({body:png,contentType:'image/png'})}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
  const admin=await browser.newContext(),guest=await browser.newContext({viewport:{width:390,height:844}}),stranger=await browser.newContext();
  const session=store.createSession(actor.id);await admin.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);
  const page=await admin.newPage(),customer=await guest.newPage(),errors:string[]=[];for(const p of [page,customer]){p.setDefaultTimeout(6000);p.on('pageerror',e=>errors.push(e.message));}
  await page.goto(`${base}/devices/${device.id}/print-settings`);const settings=page.getByRole('dialog',{name:'Print settings',exact:true});await settings.waitFor({state:'visible'});await page.keyboard.press('Escape');await settings.waitFor({state:'hidden'});await page.getByRole('button',{name:'Open print settings',exact:true}).click();await settings.waitFor({state:'visible'});assert.equal(await settings.getByLabel('Copies per order').inputValue(),'2');
  await page.goto(`${base}/orders/${orderId}/customer-claim`);const [issued]=await Promise.all([page.waitForNavigation(),page.getByRole('button',{name:'Create QR code',exact:true}).click()]);assert.equal(issued?.status(),200,await page.locator('body').innerText());const link=await page.getByRole('link',{name:'Open customer page',exact:true}).getAttribute('href');assert.ok(link?.startsWith('/customer/claim/'));assert.equal(await page.locator('svg').count(),1);
  await customer.goto(base+link);assert.equal((await guest.cookies()).some(c=>c.name==='customer_session'),false);await customer.getByRole('button',{name:'Start customer session',exact:true}).click();
  const customerToken=(await guest.cookies()).find(c=>c.name==='customer_session')!.value,identity=store.customerPrint.customer(customerToken)!;assert.equal(store.customerPrint.albums(identity.id).length,0);
  await customer.reload();assert.equal(store.customerPrint.albums(identity.id).length,0);await customer.getByRole('button',{name:'Add album to my session',exact:true}).click();assert.equal(store.customerPrint.albums(identity.id).length,1);
  await customer.waitForFunction('document.querySelector(".photos img")?.naturalWidth > 0');assert.equal((await stranger.request.get(`${base}/customer/albums/${orderId}/photos/0`)).status(),401);
  assert.equal((await guest.request.post(`${base}/customer/albums/${orderId}/payment`,{form:{provider:'alipay',requestKey:randomUUID(),_csrf:identity.csrf},headers:{Origin:'https://evil.example'}})).status(),403);
  assert.equal((await guest.request.post(`${base}/customer/albums/${orderId}/payment`,{form:{provider:'alipay',requestKey:randomUUID()}})).status(),403);
  await customer.getByRole('button',{name:'Choose payment channel',exact:true}).click();const payment=customer.getByRole('dialog',{name:'Choose payment channel',exact:true});await payment.waitFor({state:'visible'});await customer.keyboard.press('Escape');await payment.waitFor({state:'hidden'});await customer.getByRole('button',{name:'Choose payment channel',exact:true}).locator(':scope:focus').waitFor({state:'visible'});
  await customer.getByRole('button',{name:'Choose payment channel',exact:true}).click();await payment.getByLabel('PayPal',{exact:true}).check();await payment.getByRole('button',{name:'Request simulated payment',exact:true}).click();
  const queued=store.customerPrint.pendingPayments();assert.equal(queued.length,1);store.customerPrint.processPayment(queued[0]!.id);assert.equal(store.customerPrint.album(identity.id,orderId).paid,true);
  const printer=store.customerPrint.issuePrinterCode(actor,device.id);await customer.goto(`${base}/customer/printer/${printer.token}`);await customer.getByRole('button',{name:'Print this album',exact:true}).click();await customer.getByRole('button',{name:'Confirm print',exact:true}).click();
  assert.equal(store.printJobs.summary(ws.id,orderId)!.attempts.length,1);
  await customer.goto(`${base}/customer/printer/${printer.token}`);const again=customer.getByRole('button',{name:'Print this album',exact:true});if(await again.count()){await again.click();await customer.getByRole('button',{name:'Confirm print',exact:true}).click();}assert.equal(store.printJobs.summary(ws.id,orderId)!.attempts.length,1);
  assert.ok(await customer.evaluate<boolean>('document.documentElement.scrollWidth<=innerWidth'));assert.deepEqual(errors,[]);
 }finally{await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
