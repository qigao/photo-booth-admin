import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { Worker } from 'node:worker_threads';
import { fileURLToPath } from 'node:url';
import type { DatabaseSync } from 'node:sqlite';
import { PlatformStore } from '../src/store.js';

function fixture() {
 const dir=mkdtempSync(join(tmpdir(),'responsibility-')),file=join(dir,'test.sqlite'),store=new PlatformStore(file);
 const ws=store.createWorkspace('A'),other=store.createWorkspace('B');
 const make=(name:string,workspaceId=ws.id,role:'admin'|'viewer'='viewer')=>store.createUser({email:`${name}@test.io`,passwordHash:'x',workspaceId,role});
 const owner=make('owner',ws.id,'admin'),manager=make('manager'),reader=make('reader'),foreign=make('foreign',other.id,'admin');
 const location=store.devices.addLocation(owner,{name:'A1'}),second=store.devices.addLocation(owner,{name:'A2'}),destination=store.devices.addLocation(foreign,{name:'B1'});
 store.memberships.setMember(owner,manager.id,'manager',[location.id]);store.memberships.setMember(owner,reader.id,'clerk',[location.id]);
 const device=store.devices.register(owner,{name:'Booth',serial:randomUUID(),model:'Mini',locationId:location.id}),orderId=randomUUID();
 store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:1000,currency:'CNY',paidAt:Date.now(),photoCount:0,photos:[]},Date.now(),'simulation');
 const db=(store as unknown as {db:DatabaseSync}).db;
 const input=(assigneeId:string|null=reader.id,expectedRevision=0)=>({assigneeId,expectedRevision,requestKey:randomUUID(),reason:' Follow up '});
 return {store,owner,manager,reader,foreign,location,second,destination,device,orderId,db,file,input,close(){store.close();rmSync(dir,{recursive:true,force:true});}};
}
const status=(code:number)=>(e:unknown)=>!!e&&typeof e==='object'&&'status' in e&&e.status===code;

test('recorded actor labels resolve only through order workspace membership, including inactive history',()=>{
 const f=fixture();try {
  f.store.orderResponsibility.assign(f.manager,f.orderId,f.input());
  f.store.memberships.disable(f.owner,f.manager.id);
  const labels=f.store.orderResponsibility.actorLabels(f.reader,f.orderId,[f.manager.id,f.owner.id,f.foreign.id,'system:daemon']);
  assert.deepEqual(labels,{[f.manager.id]:f.manager.email,[f.owner.id]:f.owner.email});
  assert.equal(f.store.orderResponsibility.view(f.owner,f.orderId).assigneeId,f.reader.id);
  assert.throws(()=>f.store.orderResponsibility.actorLabels(f.foreign,f.orderId,[f.owner.id]),status(404));
  f.store.memberships.setMember(f.owner,f.reader.id,'clerk',[f.second.id]);
  assert.throws(()=>f.store.orderResponsibility.actorLabels(f.reader,f.orderId,[f.owner.id]),status(403));
 }finally{f.close();}
});

test('assignment, clearing and replacement retain exact immutable history; replay returns current view',()=>{
 const f=fixture();try {
  assert.ok(f.store.orderResponsibility,'PlatformStore must expose scoped responsibility');
  const r=f.store.orderResponsibility;
  assert.deepEqual(r.view(f.reader,f.orderId),{revision:0,assigneeId:null,assigneeLabel:null,assigneeAvailable:false,updatedAt:null,updatedBy:null,history:[]});
  const input=f.input(),first=r.assign(f.manager,f.orderId,input);
  assert.equal(first.revision,1);assert.equal(first.assigneeLabel,f.reader.email);assert.equal(first.assigneeAvailable,true);assert.equal(first.history[0].reason,'Follow up');
  assert.equal(first.history[0].previousAssigneeId,null);assert.equal(first.history[0].actorId,f.manager.id);
  assert.deepEqual(r.assign(f.manager,f.orderId,{...input,reason:'Follow up'}),first);
  for(const change of [{assigneeId:null},{expectedRevision:1},{reason:'Changed'}]) assert.throws(()=>r.assign(f.manager,f.orderId,{...input,...change}),status(409));
  assert.throws(()=>r.assign(f.owner,f.orderId,input),status(409));
  assert.throws(()=>r.assign(f.manager,f.orderId,f.input()),status(409));
  const cleared=r.assign(f.manager,f.orderId,f.input(null,1));assert.equal(cleared.assigneeId,null);assert.equal(cleared.history[0].previousAssigneeId,f.reader.id);
  const replaced=r.assign(f.manager,f.orderId,f.input(f.owner.id,2));assert.equal(replaced.revision,3);assert.equal(replaced.history.length,3);
  assert.deepEqual(r.assign(f.manager,f.orderId,input),replaced);
  assert.throws(()=>f.db.prepare('UPDATE order_responsibility_events SET reason=?').run('rewrite'),/immutable/i);
  assert.throws(()=>f.db.exec('DELETE FROM order_responsibility_events'),/immutable/i);
 }finally{f.close();}
});

test('candidate and actor access uses active scoped grants, with historic replay after candidate revocation',()=>{
 const f=fixture();try {
  const r=f.store.orderResponsibility;assert.ok(r);
  assert.ok(r.candidates(f.manager,f.orderId).some(c=>c.id===f.reader.id));assert.ok(!r.candidates(f.owner,f.orderId).some(c=>c.id===f.foreign.id));
  assert.throws(()=>r.candidates(f.reader,f.orderId),status(403));assert.throws(()=>r.assign(f.reader,f.orderId,f.input()),status(403));
  assert.throws(()=>r.view(f.foreign,f.orderId),status(404));assert.throws(()=>r.candidates(f.foreign,f.orderId),status(404));assert.throws(()=>r.assign(f.foreign,f.orderId,f.input()),status(404));
  assert.throws(()=>r.assign(f.manager,f.orderId,f.input(f.foreign.id)),status(422));
  const accepted=f.input();r.assign(f.manager,f.orderId,accepted);
  f.store.memberships.setMember(f.owner,f.reader.id,'clerk',[f.second.id]);
  assert.equal(r.view(f.owner,f.orderId).assigneeAvailable,false);assert.equal(r.assign(f.manager,f.orderId,accepted).history.length,1);
  assert.throws(()=>r.assign(f.manager,f.orderId,f.input(f.reader.id,1)),status(422));
  f.store.memberships.setMember(f.owner,f.reader.id,'clerk',[f.location.id]);f.store.memberships.disable(f.owner,f.reader.id);
  assert.ok(!r.candidates(f.owner,f.orderId).some(c=>c.id===f.reader.id));assert.equal(r.view(f.owner,f.orderId).assigneeId,f.reader.id);
  assert.throws(()=>r.assign(f.manager,f.orderId,f.input(f.reader.id,1)),status(422));
  f.store.memberships.setMember(f.owner,f.manager.id,'manager',[f.second.id]);
  assert.throws(()=>r.assign(f.manager,f.orderId,accepted),status(403));assert.throws(()=>r.view(f.manager,f.orderId),status(403));
  f.store.memberships.setMember(f.owner,f.manager.id,'manager',[f.location.id]);f.store.memberships.disable(f.owner,f.manager.id);
  assert.throws(()=>r.assign(f.manager,f.orderId,accepted),status(403));assert.equal(r.view(f.owner,f.orderId).history.length,1);
 }finally{f.close();}
});

test('two connections compare revisions atomically and history persists across restart and device transfer',()=>{
 const f=fixture();let other=new PlatformStore(f.file);try{
  const r=f.store.orderResponsibility;assert.ok(r);
  assert.equal(other.orderResponsibility.view(f.owner,f.orderId).revision,0);
  r.assign(f.manager,f.orderId,f.input());assert.throws(()=>other.orderResponsibility.assign(f.owner,f.orderId,f.input(null)),status(409));
  other.orderResponsibility.assign(f.owner,f.orderId,f.input(null,1));other.close();other=new PlatformStore(f.file);
  assert.equal(other.orderResponsibility.view(f.owner,f.orderId).revision,2);
  const transfer=f.store.lifecycle.request(f.owner,{deviceId:f.device.id,targetWorkspaceId:f.foreign.workspaceId,targetLocationId:f.destination.id,reason:'Sale'});
  f.store.lifecycle.accept(f.foreign,transfer.id,'Received');f.store.lifecycle.complete(f.owner,transfer.id,{reason:'Handover'});
  const result=r.assign(f.manager,f.orderId,f.input(f.reader.id,2));assert.equal(result.revision,3);
  assert.throws(()=>other.orderResponsibility.view(f.foreign,f.orderId),status(404));
  assert.equal(other.orderResponsibility.view(f.owner,f.orderId).history.length,3);
 }finally{other.close();f.close();}
});

test('invalid inputs and a failed event write leave no assignment or history',()=>{
 const f=fixture();try{
  const r=f.store.orderResponsibility;assert.ok(r);
  for(const change of [{reason:''},{reason:'x'.repeat(501)},{expectedRevision:-1},{expectedRevision:0.5},{requestKey:''},{assigneeId:''}]) assert.throws(()=>r.assign(f.owner,f.orderId,{...f.input(),...change}),status(422));
  f.db.exec("CREATE TRIGGER reject_assignment BEFORE INSERT ON order_responsibility_events BEGIN SELECT RAISE(ABORT,'test failure'); END;");
  assert.throws(()=>r.assign(f.owner,f.orderId,f.input()),/test failure/);assert.equal(r.view(f.owner,f.orderId).revision,0);
  f.db.exec('DROP TRIGGER reject_assignment');
  assert.equal(r.assign(f.owner,f.orderId,{...f.input(),reason:' '+ 'x'.repeat(500)+' '}).history[0].reason.length,500);
 }finally{f.close();}
});

test('simultaneous independent writers accept exactly one expected revision',async()=>{
 const f=fixture(),workers:Worker[]=[];
 try {
  const signal=new SharedArrayBuffer(4);
  const tasks=[f.manager,f.owner].map(actor=>new Promise<number>((resolve,reject)=>{
   const worker=new Worker(`
    require('tsx/cjs');
    const { parentPort, workerData }=require('node:worker_threads');
    const { PlatformStore }=require(workerData.module);
    const store=new PlatformStore(workerData.file);
    parentPort.postMessage('ready');
    Atomics.wait(new Int32Array(workerData.signal),0,0);
    try { store.orderResponsibility.assign(workerData.actor,workerData.orderId,workerData.input); parentPort.postMessage(200); }
    catch(e) { parentPort.postMessage(e.status || e.message); }
    finally { store.close(); }
   `,{eval:true,workerData:{module:fileURLToPath(new URL('../src/store.ts',import.meta.url)),file:f.file,signal,actor,orderId:f.orderId,input:f.input()}});
   workers.push(worker);
   worker.on('error',reject);worker.on('message',message=>{
    if(message==='ready'){ready++;if(ready===2){Atomics.store(new Int32Array(signal),0,1);Atomics.notify(new Int32Array(signal),0);}}
    else resolve(message);
   });
  }));
  let ready=0;
  assert.deepEqual((await Promise.all(tasks)).sort(),[200,409]);
  const result=f.store.orderResponsibility.view(f.owner,f.orderId);assert.equal(result.revision,1);assert.equal(result.history.length,1);
 }finally{await Promise.all(workers.map(worker=>worker.terminate()));f.close();}
});

test('latest 100 events are shown while old request keys remain replayable',()=>{
 const f=fixture();try {
  const input=f.input(),r=f.store.orderResponsibility;r.assign(f.owner,f.orderId,input);
  for(let revision=1;revision<=101;revision++)r.assign(f.owner,f.orderId,f.input(revision%2?null:f.reader.id,revision));
  const result=r.assign(f.owner,f.orderId,input);assert.equal(result.revision,102);assert.equal(result.history.length,100);
  assert.equal(result.history[0].revision,102);assert.equal(result.history[99].revision,3);
  assert.equal(f.db.prepare('SELECT count(*) AS n FROM order_responsibility_events').get()!.n,102);
 }finally{f.close();}
});
