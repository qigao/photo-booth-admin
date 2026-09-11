import test from 'node:test';
import assert from 'node:assert/strict';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import {chromium} from 'playwright-core';
import {PlatformStore} from '../../src/store.js';
import {createApp} from '../../src/app.js';
test('audit filters reach older records and export the chosen snapshot from a modal',{timeout:30000},async()=>{
 const store=new PlatformStore(':memory:'),actor=store.createUser({email:'audit-browser@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Audit browser').id,role:'admin'});for(let i=0;i<205;i++)store.recordAudit(actor,'browser.audit','record-'+i,'ok');
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try{
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
  const context=await browser.newContext({viewport:{width:1440,height:900},reducedMotion:'reduce'}),session=store.createSession(actor.id);await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);const page=await context.newPage();page.setDefaultTimeout(5000);const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message));
  await page.goto(base+'/audit');await page.getByLabel('Action',{exact:true}).fill('browser.audit');await Promise.all([page.waitForNavigation(),page.getByRole('button',{name:'Apply filters',exact:true}).click()]);
  store.recordAudit(actor,'browser.audit','new-after-search','ok');
  for(let i=0;i<2;i++)await Promise.all([page.waitForNavigation(),page.getByRole('link',{name:'Next events',exact:true}).click()]);
  assert.ok(await page.getByRole('cell',{name:'record-0',exact:true}).isVisible());assert.ok(await page.getByText('Page 3 of 3',{exact:true}).isVisible());
  await page.getByRole('button',{name:'Export audit',exact:true}).click();const dialog=page.getByRole('dialog',{name:'Export audit',exact:true});await page.keyboard.press('Escape');await dialog.waitFor({state:'hidden'});
  assert.equal(await page.evaluate<boolean>("document.activeElement?.textContent === 'Export audit'"),true);
  await page.getByRole('button',{name:'Export audit',exact:true}).click();const [download]=await Promise.all([page.waitForEvent('download'),dialog.getByRole('button',{name:'Download CSV',exact:true}).click()]);const stream=await download.createReadStream();assert.ok(stream);let csv='';for await(const chunk of stream)csv+=chunk.toString();assert.match(csv,/record-0/);assert.match(csv,/record-204/);assert.doesNotMatch(csv,/new-after-search/);
  await page.keyboard.press('Escape');await page.setViewportSize({width:390,height:844});assert.ok(await page.evaluate<boolean>('document.documentElement.scrollWidth <= innerWidth'));assert.deepEqual(errors,[]);
 }finally{await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
