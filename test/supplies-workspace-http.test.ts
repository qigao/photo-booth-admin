import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { createApp } from '../src/app.js';
import { PlatformStore } from '../src/store.js';

test('supplies route validates context, prepares one authorized stock pair and preserves durable retry after page shrink',async()=>{
 const store=new PlatformStore(':memory:'),workspace=store.createWorkspace('Supply HTTP'),owner=store.createUser({email:'sup-http-owner@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'}),actor=store.createUser({email:'sup-http-actor@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'viewer'});
 const location=store.devices.addLocation(owner,{name:'Empty authorized shop'}),hidden=store.devices.addLocation(owner,{name:'Hidden shop'});store.memberships.setMember(owner,actor.id,'operations',[location.id]);
 store.supplies.configure(owner,{model:'Fresh model',source:'simulation',paperCapacity:100,ribbonCapacity:100,paperPerCopy:1,ribbonPerCopy:1,lowThresholdPercent:20});
 const session=store.createSession(actor.id),app=createApp({store});
 // Exercise HTTP query/mutation handling independently from EJS layout; the UI suite renders the real template.
 app.engine('ejs',(_path,options,done)=>{const o=options as Record<string,any>;done(null,JSON.stringify({filters:o.filters,workspace:o.workspace,selected:o.selected,models:o.models,configModels:o.configModels,stockTarget:o.stockTarget,listUrl:o.listUrl,deviceUrl:o.workspace?.devices.rows[0]?o.deviceHref(o.workspace.devices.rows[0].deviceId):null}));});
 const server=app.listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 const request=(path:string,body?:Record<string,string>)=>fetch(base+path,{method:body?'POST':'GET',redirect:'manual',headers:{Cookie:`frame_session=${session.token}`},body:body?new URLSearchParams({_csrf:session.csrf,...body}):undefined});
 let preparations=0;const original=store.supplies.manualState.bind(store.supplies);store.supplies.manualState=(who,action,input)=>{if(action==='stock')preparations++;return original(who,action,input);};
 try{
  let response=await request('/supplies?source=simulation&view=stock');assert.equal(response.status,200);let body=await response.json() as any;
  assert.deepEqual(body.configModels,['Fresh model']);assert.equal(preparations,0);assert.equal(body.workspace.inventory.total,0);
  response=await request(`/supplies?source=simulation&view=stock&stockLocation=${location.id}&stockModel=Fresh+model`);assert.equal(response.status,200);body=await response.json() as any;assert.equal(preparations,1);assert.match(body.stockTarget.expectedState,/^[a-f0-9]{64}$/);
  const stock={source:'simulation',locationId:location.id,model:'Fresh model',paperDelta:'100',ribbonDelta:'100',reason:'First arrival',requestKey:randomUUID(),expectedState:body.stockTarget.expectedState};
  assert.equal((await request('/supplies/stock?view=stock&page=2&pageSize=10',stock)).status,422);assert.equal(store.supplies.report(workspace.id,{source:'simulation'},null).inventory.length,0);
  response=await request('/supplies/stock?view=stock&pageSize=10&q=Fresh&stockLocation='+location.id+'&stockModel=Fresh+model',stock);assert.equal(response.status,303);assert.match(response.headers.get('location')!,/source=simulation/);assert.match(response.headers.get('location')!,/q=Fresh/);assert.doesNotMatch(response.headers.get('location')!,/stockLocation|stockModel/);
  assert.equal(store.supplies.report(workspace.id,{source:'simulation'},null).inventory[0].paper,100);
  assert.equal((await request('/supplies/stock?view=stock&page=2&pageSize=10',stock)).status,303);
  assert.equal((await request('/supplies/stock?view=stock&page=2&pageSize=10',{...stock,paperDelta:'101'})).status,409);
  assert.equal((await request('/supplies/stock?view=stock&page=2&pageSize=10',{...stock,requestKey:randomUUID()})).status,422);
  assert.equal(store.supplies.report(workspace.id,{source:'simulation'},null).inventory[0].paper,100);
  assert.equal((await request(`/supplies?source=simulation&view=stock&stockLocation=${hidden.id}&stockModel=Fresh+model`)).status,403);
  assert.equal((await request('/supplies/profiles',{source:'simulation',model:'Fresh model',paperCapacity:'100',ribbonCapacity:'100',paperPerCopy:'1',ribbonPerCopy:'1',lowThresholdPercent:'20'})).status,403);
  for(const query of ['view=bad','page=0','pageSize=11','q[x]=bad','page=1&page=2','historyAction=erase','stockLocation=x','from=2026-02-30','from=2026-09-12&to=2026-09-11'])assert.equal((await request('/supplies?'+query)).status,422,query);
  assert.equal((await request('/supplies/stock?source=device',stock)).status,422);
  assert.equal((await request('/supplies/stock?page=bad',stock)).status,422);
  store.supplies.configure(owner,{model:'Mini',source:'device',paperCapacity:100,ribbonCapacity:100,paperPerCopy:1,ribbonPerCopy:1,lowThresholdPercent:20});
  const devices=Array.from({length:11},(_,i)=>store.devices.register(owner,{name:'Booth '+String(i).padStart(2,'0'),serial:'SUP-'+i,model:'Mini',locationId:location.id}));
  for(const device of devices)store.supplies.inspect(owner,{deviceId:device.id,source:'device',paper:1,ribbon:1,reason:'Low baseline'});
  const target=devices[10],input={deviceId:target.id,source:'device',paper:90,ribbon:90,reason:'New count'},inspection={source:'device',paper:'90',ribbon:'90',reason:'New count',requestKey:randomUUID(),expectedState:store.supplies.manualState(actor,'inspect',input)};
  const context='source=device&view=devices&listView=devices&status=low&q=Booth&page=2&pageSize=10&detailPage=1';
  response=await request(`/devices/${target.id}/supplies/inspect?${context}`,inspection);assert.equal(response.status,303);assert.match(response.headers.get('location')!,/page=1/);
  const count=store.audit(workspace.id).length;response=await request(`/devices/${target.id}/supplies/inspect?${context}`,inspection);assert.equal(response.status,303);assert.equal(store.audit(workspace.id).length,count);
  assert.equal((await request(`/devices/${target.id}/supplies/inspect?${context}`,{...inspection,paper:'91'})).status,409);
  assert.equal((await request(`/devices/${target.id}/supplies/inspect?${context}`,{...inspection,requestKey:randomUUID()})).status,409);
  assert.equal((await request(`/devices/${target.id}/supplies?view=models`)).status,422);
  response=await request(`/devices/${target.id}/supplies?${context}&model=Unrelated&locationId=${hidden.id}`);assert.equal(response.status,200);body=await response.json() as any;assert.equal(body.selected.deviceId,target.id);assert.deepEqual(body.workspace.history.rows,[]);
  response=await request(`/devices/${target.id}/supplies?source=device&view=history&listView=devices&page=2&pageSize=10&q=Unrelated&model=Unrelated&locationId=${hidden.id}`);assert.equal(response.status,200);body=await response.json() as any;assert.equal(body.workspace.history.total,2);assert.match(body.listUrl,/view=devices/);assert.match(body.listUrl,/page=2/);
 }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
