import test from 'node:test';
import assert from 'node:assert/strict';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import {chromium} from 'playwright-core';
import {PlatformStore} from '../../src/store.js';
import {createApp} from '../../src/app.js';

test('concurrent owner forms cannot remove the remaining owner after authority changes',{timeout:45000},async()=>{
 const store=new PlatformStore(':memory:'),workspace=store.createWorkspace('Owner protection');
 const first=store.createUser({email:'first-owner@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
 const second=store.createUser({email:'second-owner@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
 store.devices.addLocation(first,{name:'Owner shop'});
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
 const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;let browser:Awaited<ReturnType<typeof chromium.launch>>|undefined;
 try {
  browser=await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE?{executablePath:process.env.FRAME_BROWSER_EXECUTABLE,headless:true}:process.env.FRAME_BROWSER_CHANNEL==='chrome'?{channel:'chrome',headless:true}:{headless:true});
  const contexts=await Promise.all([browser.newContext(),browser.newContext({viewport:{width:390,height:844}})]);
  const actors=[first,second];
  for(let i=0;i<contexts.length;i++) {
   const context=contexts[i]!,session=store.createSession(actors[i]!.id);
   await context.route('**/*',route=>new URL(route.request().url()).origin===base?route.continue():route.abort());
   await context.addCookies([{name:'frame_session',value:session.token,url:base,httpOnly:true,sameSite:'Lax'}]);
  }
  const a=await contexts[0]!.newPage(),b=await contexts[1]!.newPage(),errors:string[]=[];
  for(const page of [a,b]){page.setDefaultTimeout(6000);page.on('pageerror',error=>errors.push(error.message));await page.goto(base+'/members');}
  for(const [page,actor] of [[a,first],[b,second]] as const){
   assert.equal(await page.getByRole('row').filter({hasText:actor.email}).getByRole('button',{name:'Manage',exact:true}).count(),0);
   assert.equal(await page.locator(`#member-${actor.id}`).count(),0);
  }
  const directoryBefore=store.memberDirectory(first),auditBeforeScope=store.audit(workspace.id);
  for(const operation of ['replace','add-grant']) {
   await a.getByRole('row').filter({hasText:second.email}).getByRole('button',{name:'Manage',exact:true}).click();
   const invalid=a.getByRole('dialog',{name:'Edit member',exact:true});
   await invalid.getByRole('combobox',{name:/^Role/}).selectOption('owner');await invalid.getByLabel('Owner shop',{exact:true}).check();
   await invalid.getByRole('combobox',{name:/^Apply change/}).selectOption(operation);
   const [rejected]=await Promise.all([a.waitForNavigation(),invalid.getByRole('button',{name:'Save access',exact:true}).click()]);
   assert.equal(rejected?.status(),422);assert.match(await a.getByRole('alert').innerText(),/Owner requires all locations/);
   assert.deepEqual(store.memberDirectory(first),directoryBefore);assert.deepEqual(store.audit(workspace.id),auditBeforeScope);
  }
  await a.getByRole('row').filter({hasText:second.email}).getByRole('button',{name:'Manage',exact:true}).click();
  const stale=a.getByRole('dialog',{name:'Edit member',exact:true});
  await stale.getByText('Deactivate member',{exact:true}).click();await stale.getByLabel("Revoke this dealer's access immediately",{exact:true}).check();
  const oldAccess=await contexts[0]!.newPage();oldAccess.setDefaultTimeout(6000);await oldAccess.goto(base+'/members');
  await oldAccess.getByRole('row').filter({hasText:second.email}).getByRole('button',{name:'Manage',exact:true}).click();
  const oldEditor=oldAccess.getByRole('dialog',{name:'Edit member',exact:true});
  await oldEditor.getByRole('combobox',{name:/^Role/}).selectOption('viewer');await oldEditor.getByRole('combobox',{name:/^Data scope/}).selectOption('workspace');
  const trigger=b.getByRole('row').filter({hasText:first.email}).getByRole('button',{name:'Manage',exact:true});await trigger.click();
  const editor=b.getByRole('dialog',{name:'Edit member',exact:true});await b.keyboard.press('Escape');await trigger.locator(':scope:focus').waitFor();await trigger.click();
  assert.equal(await b.evaluate('document.documentElement.scrollWidth<=innerWidth'),true);
  await editor.getByRole('combobox',{name:/^Role/}).selectOption('viewer');await editor.getByRole('combobox',{name:/^Data scope/}).selectOption('workspace');
  const [saved]=await Promise.all([b.waitForNavigation(),editor.getByRole('button',{name:'Save access',exact:true}).click()]);assert.equal(saved?.status(),200);
  const before=store.memberDirectory(second),auditBefore=store.audit(workspace.id);
  assert.equal(before.filter(member=>member.status==='active'&&member.grants.some(grant=>grant.role==='owner'&&grant.scope.locationIds===null)).length,1);
  const [denied]=await Promise.all([a.waitForNavigation(),stale.getByRole('button',{name:'Deactivate',exact:true}).click()]);assert.equal(denied?.status(),403);
  assert.deepEqual(store.memberDirectory(second),before);assert.deepEqual(store.audit(workspace.id),auditBefore);
  const [oldSave]=await Promise.all([oldAccess.waitForNavigation(),oldEditor.getByRole('button',{name:'Save access',exact:true}).click()]);assert.equal(oldSave?.status(),403);
  assert.deepEqual(store.memberDirectory(second),before);assert.deepEqual(store.audit(workspace.id),auditBefore);
  assert.equal((await a.goto(base+'/members'))?.status(),403);
  assert.equal((await b.reload())?.status(),200);
  assert.equal(await b.getByRole('row').filter({hasText:second.email}).getByRole('button',{name:'Manage',exact:true}).count(),0);
  assert.match(await b.getByRole('row').filter({hasText:second.email}).innerText(),/Dealer owner/);
  assert.deepEqual(errors,[]);
 } finally {await browser?.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
