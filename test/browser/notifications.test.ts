import test from 'node:test';
import assert from 'node:assert/strict';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import {chromium} from 'playwright-core';
import {PlatformStore} from '../../src/store.js';
import {createApp} from '../../src/app.js';
import {attachRuntime} from '../../src/devices/runtime.js';
test('notification modal marks per-user read via Alpine AJAX and opens the specific alert',{timeout:45000},async()=>{
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Notification browser'),actor=store.createUser({email:'notify-browser@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'});
 const l=store.devices.addLocation(actor,{name:'Shop'}),d=store.devices.register(actor,{name:'Faulty printer',serial:randomUUID(),model:'Mini',locationId:l.id});
 const start=Date.now()-6500000;store.operations.configure(actor,{locationId:l.id,delayMs:1000,recoveryMs:1000,escalateMs:60000,repeatMs:60000,silenceUntil:0},start);
 const observe=(at:number)=>{store.telemetry.ingest(d,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'fault',firmware:'test',config:'1',components:{printer:'fault',camera:'healthy',paper:'ready',upload:'healthy'}},at,'simulation');store.operations.observeRuntime(true,at);store.operations.evaluate(at);};
 let lastAt=start;for(let i=0;i<6500;i++){lastAt=start+i*1000;observe(lastAt);if(store.operations.notificationPage(actor,null).unread===100)break;}
 let unread=store.operations.notificationPage(actor,null).unread;assert.equal(unread,100);
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,runtime=await attachRuntime(server,store,{tickMs:50});let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
  const context=await browser.newContext({viewport:{width:1440,height:900},reducedMotion:'reduce'}),session=store.createSession(actor.id);await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);const page=await context.newPage();page.setDefaultTimeout(5000);const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message));
  await page.goto(base+'/operations');await page.getByRole('link',{name:/^Operations notifications/}).click();const panel=page.getByRole('dialog',{name:'Operations notifications',exact:true});await panel.getByText('Page 1 of 1',{exact:true}).waitFor();
  await page.getByRole('link',{name:'Operations notifications, 100 unread',exact:true}).waitFor();
  await page.evaluate("(()=>{const form=document.createElement('form');document.body.append(form);form.dispatchEvent(new CustomEvent('ajax:error',{bubbles:true,composed:true,cancelable:true,detail:{}}));form.remove()})()");
  assert.equal((await panel.locator('[data-event-connection]').textContent())?.trim(),'Connected');
  for(let i=0;i<61;i++){lastAt+=1000;observe(lastAt);if(store.operations.notificationPage(actor,null).unread>100)break;}
  unread=store.operations.notificationPage(actor,null).unread;assert.ok(unread>100);
  await panel.getByText('Older notifications',{exact:true}).waitFor();
  await panel.getByText('Older notifications',{exact:true}).click();await panel.getByText('Page 2 of 2',{exact:true}).waitFor();
  assert.equal(await panel.getByRole('link',{name:'Operations notifications',exact:true}).count(),0);
  assert.equal(await panel.getByRole('link',{name:'Newer notifications',exact:true}).count(),1);
  const message=panel.locator('[data-notification-id]').first(),id=await message.getAttribute('data-notification-id');assert.ok(id);await message.click();const detail=page.locator('#event-message');await detail.getByRole('button',{name:'Mark as read',exact:true}).click();await detail.getByText('Marked as read.',{exact:true}).waitFor();
  assert.equal(store.operations.notificationPage(actor,null).unread,unread-1);assert.equal(new URL(page.url()).pathname,'/operations');
  const target=await detail.getByRole('link',{name:'Open alert',exact:true}).getAttribute('href');assert.ok(target?.startsWith('/operations?id='));
  await page.keyboard.press('Escape');await detail.waitFor({state:'hidden'});assert.ok(await panel.getByText('Page 2 of 2',{exact:true}).isVisible());
  await panel.getByText('Newer notifications',{exact:true}).click();await panel.getByText('Page 1 of 2',{exact:true}).waitFor();
  const first=panel.locator('[data-notification-id]').nth(0),second=panel.locator('[data-notification-id]').nth(1),firstId=await first.getAttribute('data-notification-id'),secondId=await second.getAttribute('data-notification-id');
  let release!:()=>void,started!:()=>void;const held=new Promise<void>(resolve=>{release=resolve;}),sent=new Promise<void>(resolve=>{started=resolve;});
  await page.route('**/events/notifications/'+firstId+'/read',async route=>{const response=await route.fetch();started();await held;await route.fulfill({response});});
  await page.evaluate("document.addEventListener('ajax:merge',event=>{if(event.target.id==='event-message-actions')window.notificationReadResponseSeen=true})");
  await first.click();await detail.getByRole('button',{name:'Mark as read',exact:true}).click();await sent;await page.keyboard.press('Escape');await detail.waitFor({state:'hidden'});await second.click();
  const returned=page.waitForResponse(response=>response.url().endsWith('/events/notifications/'+firstId+'/read'));release();await returned;
  await page.waitForFunction('window.notificationReadResponseSeen === true');
  assert.equal(await detail.getAttribute('data-notification'),secondId);assert.ok(await detail.getByRole('button',{name:'Mark as read',exact:true}).isVisible());assert.equal(await detail.getByText('Marked as read.',{exact:true}).count(),0);
  await Promise.all([page.waitForNavigation(),detail.getByRole('link',{name:'Open alert',exact:true}).click()]);assert.equal(new URL(page.url()).searchParams.get('id'),store.operations.notifications(actor,null).find(n=>n.id===id)!.alertId);
  assert.ok(await page.getByRole('button',{name:'Acknowledge',exact:true}).isVisible());const alertId=new URL(page.url()).searchParams.get('id')!;
  await page.getByRole('button',{name:'Acknowledge',exact:true}).click();const ack=page.getByRole('dialog',{name:'Acknowledge alert',exact:true});await Promise.all([page.waitForNavigation(),ack.getByRole('button',{name:'Confirm',exact:true}).click()]);let alert=store.operations.alerts(ws.id,{id:alertId})[0]!;assert.equal(alert.status,'acknowledged');assert.equal(alert.acknowledgedBy,actor.id);
  await page.goto(base+'/operations?id='+alertId);await page.getByRole('button',{name:'Silence',exact:true}).click();const silence=page.getByRole('dialog',{name:'Silence alert',exact:true}),until=new Date(Date.now()+3600000+28800000).toISOString().slice(0,16),untilMs=Date.parse(until+':00+08:00');await silence.getByLabel('Silence until (Shanghai time)',{exact:true}).fill(until);await silence.getByLabel('Reason',{exact:true}).fill('Engineer investigating');await Promise.all([page.waitForNavigation(),silence.getByRole('button',{name:'Confirm',exact:true}).click()]);alert=store.operations.alerts(ws.id,{id:alertId})[0]!;assert.equal(alert.silenceUntil,untilMs);assert.equal(alert.reason,'Engineer investigating');assert.match(await page.locator('main').innerText(),/Silenced until/);
  await page.getByRole('button',{name:'Edit alert settings',exact:true}).click();const settings=page.getByRole('dialog',{name:'Edit alert settings',exact:true});for(const [label,value] of [['Trigger delay','2000'],['Recovery hysteresis','3000'],['Escalation delay','120000'],['Repeat interval','180000']])await settings.getByLabel(label+' (milliseconds)',{exact:true}).fill(value!);await settings.getByLabel('Silence until (Shanghai time; blank clears silence)',{exact:true}).fill(until);await Promise.all([page.waitForNavigation(),settings.getByRole('button',{name:'Save settings',exact:true}).click()]);const saved=store.operations.settings(ws.id,null)[0]!;assert.equal(saved.delayMs,2000);assert.equal(saved.recoveryMs,3000);assert.equal(saved.escalateMs,120000);assert.equal(saved.repeatMs,180000);assert.equal(saved.silenceUntil,untilMs);assert.deepEqual(errors,[]);
 }finally{await browser?.close();await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
