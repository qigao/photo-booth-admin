import test from 'node:test';
import assert from 'node:assert/strict';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import {chromium} from 'playwright-core';
import {PlatformStore} from '../../src/store.js';
import {createApp} from '../../src/app.js';

test('service modals retain warranty and repair history, receive stock once and enforce revoked access',{timeout:60000},async()=>{
 const store=new PlatformStore(':memory:'),owner=store.createUser({email:'service-browser-owner@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Service browser').id,role:'admin'}),staff=store.createUser({email:'service-browser-staff@test.com',passwordHash:'unused',workspaceId:owner.workspaceId,role:'viewer'});
 const location=store.devices.addLocation(owner,{name:'Receiving shop'}),hidden=store.devices.addLocation(owner,{name:'Hidden shop'}),device=store.devices.register(owner,{name:'Service booth',serial:'SERVICE-BROWSER',model:'Mini',locationId:location.id});
 const hiddenDevice=store.devices.register(owner,{name:'Hidden booth',serial:'SERVICE-HIDDEN',model:'Mini',locationId:hidden.id});store.memberships.setMember(owner,staff.id,'operations',[location.id]);
 const ticket=store.operations.createTicket(owner,{deviceId:device.id,source:'device',title:'Inspect camera',description:'Camera repair'});
 store.operations.createTicket(owner,{deviceId:hiddenDevice.id,source:'device',title:'Private shop repair',description:'Hidden ticket'});
 store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'test',config:'1'},Date.now(),'simulation');
 store.operations.createTicket(owner,{deviceId:device.id,source:'simulation',title:'Other source repair',description:'Simulation ticket'});
 store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'test',config:'1'},Date.now(),'device');
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,url=base+`/devices/${device.id}/service?source=device`;let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});const context=await browser.newContext({viewport:{width:1440,height:900}}),session=store.createSession(staff.id);await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);const page=await context.newPage();page.setDefaultTimeout(6000);const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message));
  await page.goto(url);const opener=page.getByRole('button',{name:'Update warranty and contact',exact:true});await opener.click();const warranty=page.getByRole('dialog',{name:'Update warranty and service contact',exact:true});await warranty.waitFor({state:'visible'});
  for(let i=0;i<15;i++){await page.keyboard.press('Tab');assert.ok(await page.evaluate<boolean>('document.activeElement===document.body || !!document.activeElement.closest("dialog[open]")'));}
  await page.keyboard.press('Escape');await warranty.waitFor({state:'hidden'});assert.equal(await opener.locator(':scope:focus').count(),1);await opener.click();
  await warranty.getByLabel('Warranty start date').fill('2026-01-01');await warranty.getByLabel('Warranty end date').fill('2027-01-01');await warranty.getByLabel('Service contact name').fill('Repair desk');await warranty.getByLabel('Service contact email').fill('repair@test.com');await warranty.getByLabel('Reason for this revision').fill('Initial warranty');await Promise.all([page.waitForNavigation(),warranty.getByRole('button',{name:'Save revision',exact:true}).click()]);
  await opener.click();await warranty.getByLabel('Service contact name').fill('Updated repair desk');await warranty.getByLabel('Reason for this revision').fill('Contact changed');await Promise.all([page.waitForNavigation(),warranty.getByRole('button',{name:'Save revision',exact:true}).click()]);
  const history=store.serviceCenter.device(owner,device.id,{source:'device'}).warrantyHistory;
  assert.deepEqual(history.map(w=>({revision:w.revision,start:w.startDate,end:w.endDate,name:w.contactName,email:w.contactEmail})).sort((a,b)=>a.revision-b.revision),[
   {revision:1,start:'2026-01-01',end:'2027-01-01',name:'Repair desk',email:'repair@test.com'},
   {revision:2,start:'2026-01-01',end:'2027-01-01',name:'Updated repair desk',email:'repair@test.com'}
  ]);
  const currentCard=page.locator('section[aria-labelledby="service-devices"]');assert.match(await currentCard.innerText(),/2026-01-01 – 2027-01-01/);assert.match(await currentCard.innerText(),/Updated repair desk/);assert.match(await currentCard.innerText(),/repair@test.com/);
  const historySection=page.locator('section').filter({has:page.getByRole('heading',{name:'Warranty change history',exact:true})});for(const summary of await historySection.locator('summary').all())await summary.click();assert.match(await historySection.innerText(),/Repair desk · repair@test.com/);assert.match(await historySection.innerText(),/Updated repair desk · repair@test.com/);
  await page.getByRole('button',{name:'Link repair ticket',exact:true}).click();const linking=page.getByRole('dialog',{name:'Link an existing repair ticket',exact:true});await linking.getByLabel('Existing ticket').selectOption(ticket.id);await linking.getByLabel('Reason for association').fill('Warranty inspection');await Promise.all([page.waitForNavigation(),linking.getByRole('button',{name:'Link ticket',exact:true}).click()]);assert.match(await page.locator('main').innerText(),/Warranty revision 2/);
  const create=async(reason:string)=>{await page.getByRole('button',{name:'New replenishment request',exact:true}).click();const dialog=page.getByRole('dialog',{name:'New replenishment request',exact:true});await dialog.getByLabel('Paper sheets',{exact:true}).fill('100');await dialog.getByLabel('Ribbon print cycles',{exact:true}).fill('30');await dialog.getByLabel('Reason',{exact:true}).fill(reason);await Promise.all([page.waitForNavigation(),dialog.getByRole('button',{name:'Submit request',exact:true}).click()]);};
  const transition=async(name:string,reference?:string)=>{await page.getByRole('button',{name,exact:true}).click();const dialog=page.getByRole('dialog',{name,exact:true});await dialog.getByLabel('Reason / evidence',{exact:true}).fill('Checked delivery');if(reference)await dialog.locator('input[name=reference]').fill(reference);if(name==='Confirm full receipt')await dialog.getByRole('checkbox').check();await Promise.all([page.waitForNavigation(),dialog.getByRole('button',{name,exact:true}).click()]);};
  await create('Initial stock');
  const requestBefore=store.serviceCenter.report(owner,{source:'device'}).requests[0]!;
  const ticketsBefore=store.operations.tickets(owner.workspaceId,{},null);
  const requestCard=page.locator('section[aria-labelledby="requests-heading"] article').filter({hasText:'Initial stock'});
  await requestCard.getByRole('button',{name:'Link repair ticket',exact:true}).click();
  const requestLink=page.locator('dialog[open]').filter({has:page.getByRole('heading',{name:'Link an existing repair ticket',exact:true})});
  assert.deepEqual(await requestLink.getByLabel('Existing ticket').locator('option').allTextContents(),['Inspect camera · open']);
  await requestLink.getByLabel('Existing ticket').selectOption(ticket.id);await requestLink.getByLabel('Reason for association').fill('Stock required by original repair');
  await Promise.all([page.waitForNavigation(),requestLink.getByRole('button',{name:'Link ticket',exact:true}).click()]);
  const requestAfter=store.serviceCenter.report(owner,{source:'device'}).requests.find(r=>r.id===requestBefore.id)!;
  assert.equal(requestAfter.revision,requestBefore.revision);assert.deepEqual(requestAfter.history,requestBefore.history);
  assert.deepEqual(requestAfter.ticketLinks?.map(link=>({ticketId:link.ticketId,warrantyRevision:link.warrantyRevision})),[{ticketId:ticket.id,warrantyRevision:2}]);
  assert.deepEqual(store.operations.tickets(owner.workspaceId,{},null),ticketsBefore);
  const serviceUrl=page.url();await Promise.all([page.waitForNavigation(),requestCard.getByRole('link',{name:'Inspect camera',exact:true}).click()]);
  assert.equal(new URL(page.url()).pathname,`/operations/tickets/${ticket.id}`);
  const linkedTicket=page.getByRole('dialog',{name:'Inspect camera',exact:true});await linkedTicket.waitFor({state:'visible'});assert.match(await linkedTicket.innerText(),/Camera repair/);
  assert.deepEqual(store.operations.tickets(owner.workspaceId,{},null),ticketsBefore);await page.goto(serviceUrl);
  await transition('Confirm request');await transition('Record shipment','Carrier 123');
  const stale=await context.newPage();await stale.goto(page.url());await stale.getByRole('button',{name:'Confirm full receipt',exact:true}).click();const staleDialog=stale.getByRole('dialog',{name:'Confirm full receipt',exact:true});await staleDialog.getByLabel('Receipt reference').fill('Duplicate receipt');await staleDialog.getByLabel('Reason / evidence').fill('Duplicate submission');await staleDialog.getByRole('checkbox').check();
  await transition('Confirm full receipt','Receipt 123');const stock=()=>store.supplies.report(owner.workspaceId,{source:'device'},null).inventory[0]!;assert.equal(stock().paper,100);assert.equal(stock().ribbon,30);
  const [rejected]=await Promise.all([stale.waitForNavigation(),staleDialog.getByRole('button',{name:'Confirm full receipt',exact:true}).click()]);assert.equal(rejected?.status(),409);assert.equal(stock().paper,100);assert.equal(stock().ribbon,30);await stale.close();
  await create('Cancelled stock');await transition('Cancel request');assert.equal(stock().paper,100);assert.equal(stock().ribbon,30);const records=store.serviceCenter.report(owner,{source:'device'}).requests;assert.deepEqual(records.map(r=>r.status).sort(),['cancelled','received']);assert.deepEqual(records.find(r=>r.status==='received')!.history.map(h=>h.status),['submitted','confirmed','shipped','received']);
  await page.setViewportSize({width:390,height:844});await page.getByRole('button',{name:'New replenishment request',exact:true}).click();assert.ok(await page.evaluate<boolean>('document.documentElement.scrollWidth<=innerWidth'));await page.keyboard.press('Escape');
  await page.getByRole('link',{name:'All service records',exact:true}).click();assert.doesNotMatch(await page.locator('main').innerText(),/Hidden shop|Hidden booth/);await page.getByRole('link',{name:'Service instructions',exact:true}).click();assert.equal(new URL(page.url()).pathname,'/service/help');
  store.memberships.setMember(owner,staff.id,'viewer',[location.id]);const denied=await page.goto(url);assert.equal(denied?.status(),403);assert.deepEqual(errors,[]);
 }finally{await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
