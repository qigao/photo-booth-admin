import test from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { chromium } from 'playwright-core';
import sharp from 'sharp';
import { PlatformStore } from '../../src/store.js';
import { createApp } from '../../src/app.js';

test('opening an album loads its photos without fetching background collection covers', {timeout:45000}, async()=>{
 const store=new PlatformStore(':memory:');
 const actor=store.createUser({email:'loading@test.com',passwordHash:'unused',role:'admin',workspaceId:store.createWorkspace('Loading').id});
 const site=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Booth',serial:'LOADING',model:'Mini',locationId:site.id});
 const reads:string[]=[];
 const png=await sharp({create:{width:24,height:16,channels:3,background:'red'}}).png().toBuffer();
 for(const id of ['selected','background'])store.orders.ingest(device,{orderId:id,transactionId:id,amountMinor:100,currency:'CNY',paidAt:Date.now(),photoCount:1,photos:[`${actor.workspaceId}/${device.id}/${id}/one.png`]},'device',Date.now());
 const server=createApp({store,photoReader:async key=>{reads.push(key);return {body:png,contentType:'image/png'};}}).listen(0,'127.0.0.1');
 await once(server,'listening');const address=server.address();assert.ok(address&&typeof address!=='string');const base=`http://127.0.0.1:${address.port}`;
 const browser=await chromium.launch(process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
 try{
  const context=await browser.newContext(),session=store.createSession(actor.id);
  await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);
  const page=await context.newPage();await page.goto(base+'/bookings/selected?origin=photos&source=device');
  await page.getByRole('dialog',{name:'Collection photos',exact:true}).waitFor({state:'visible'});
  await page.waitForFunction('document.querySelector("img.photo-preview")?.naturalWidth>0');
  assert.ok(reads.some(key=>key.includes('/selected/')));
  assert.equal(reads.some(key=>key.includes('/background/')),false);
  await page.getByRole('button',{name:'Close order details',exact:true}).click();
  await page.waitForFunction('Array.from(document.querySelectorAll(".photo-cover img")).every(i=>i.naturalWidth>0)&&document.querySelectorAll(".photo-cover img").length===2');
  assert.ok(reads.some(key=>key.includes('/background/')));
 }finally{await browser.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
