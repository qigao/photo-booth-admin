import test from 'node:test';
import assert from 'node:assert/strict';
import {randomUUID} from 'node:crypto';
import {mkdtemp,rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {PlatformStore} from '../src/store.js';
import {spawn} from 'node:child_process';
import {once} from 'node:events';
test('two independent writers commit one manual stock operation',async()=>{
 const dir=await mkdtemp(join(tmpdir(),'supplies-writers-')),path=join(dir,'db.sqlite'),s=new PlatformStore(path);
 const children:ReturnType<typeof spawn>[]=[];
 try{
 const actor=s.createUser({email:'writer@test.com',passwordHash:'unused',workspaceId:s.createWorkspace('Writers').id,role:'admin'}),loc=s.devices.addLocation(actor,{name:'Shop'}),input={locationId:loc.id,model:'Mini',source:'device',paperDelta:100,ribbonDelta:80,reason:'Concurrent arrival',requestKey:randomUUID()};
 const form={...input,expectedState:s.supplies.manualState(actor,'stock',input)};
 const code=`import {PlatformStore} from ${JSON.stringify(new URL('../src/store.ts',import.meta.url).href)};const s=new PlatformStore(${JSON.stringify(path)});process.stdout.write('ready');process.stdin.once('data',()=>{try{s.supplies.applyManual(s.user(${JSON.stringify(actor.id)}),'stock',${JSON.stringify(form)});}finally{s.close();process.stdin.destroy();}});`;
 for(let i=0;i<2;i++){const child=spawn(process.execPath,['--import','tsx','--input-type=module','-e',code],{stdio:['pipe','pipe','pipe']});children.push(child);await once(child.stdout!,'data');}
 const exits=children.map(child=>once(child,'exit'));for(const child of children)child.stdin!.end('go');for(const exited of await Promise.all(exits))assert.equal(exited[0],0);
 const row=s.supplies.report(actor.workspaceId,{source:'device'},null).inventory[0]!;assert.deepEqual([row.paper,row.ribbon],[100,80]);assert.equal(s.audit(actor.workspaceId).filter(e=>e.action==='supplies.stock').length,1);
 }finally{for(const child of children)if(child.exitCode===null)child.kill();s.close();await rm(dir,{recursive:true,force:true});}
});
test('manual supplies replay is durable, scoped and rejects changed payload or obsolete state',async()=>{
 const dir=await mkdtemp(join(tmpdir(),'supplies-manual-')),path=join(dir,'db.sqlite');let s=new PlatformStore(path);
 try{
 const owner=s.createUser({email:'manual-owner@test.com',passwordHash:'unused',workspaceId:s.createWorkspace('Manual').id,role:'admin'}),actor=s.createUser({email:'manual@test.com',passwordHash:'unused',workspaceId:owner.workspaceId,role:'viewer'}),loc=s.devices.addLocation(owner,{name:'Shop'}),d=s.devices.register(owner,{name:'Booth',serial:'MANUAL-1',model:'Mini',locationId:loc.id});s.memberships.setMember(owner,actor.id,'operations',[loc.id]);
 s.supplies.configure(owner,{model:'Mini',source:'device',paperCapacity:100,ribbonCapacity:80,paperPerCopy:1,ribbonPerCopy:1,lowThresholdPercent:20});
 const form=(action:'stock'|'replace'|'inspect',values:Record<string,unknown>)=>({...values,source:'device',requestKey:randomUUID(),expectedState:s.supplies.manualState(actor,action,{...values,source:'device'})});
 const stock=form('stock',{locationId:loc.id,model:'Mini',paperDelta:200,ribbonDelta:160,reason:'Arrival'}),first=s.supplies.applyManual(actor,'stock',stock),audit=s.audit(owner.workspaceId).length;
 assert.deepEqual(s.supplies.applyManual(actor,'stock',stock),first);assert.equal(s.audit(owner.workspaceId).length,audit);
 assert.throws(()=>s.supplies.applyManual(actor,'stock',{...stock,paperDelta:201}),/key|payload/i);
 assert.throws(()=>s.supplies.applyManual(actor,'stock',{...stock,requestKey:randomUUID()}),/changed|refresh/i);
 const replacement=form('replace',{deviceId:d.id,paper:100,ribbon:80,reason:'Load'}),load=s.supplies.applyManual(actor,'replace',replacement);assert.deepEqual(s.supplies.applyManual(actor,'replace',replacement),load);
 const inspection=form('inspect',{deviceId:d.id,paper:30,ribbon:15,reason:'Count'});s.supplies.applyManual(actor,'inspect',inspection);const count=s.audit(owner.workspaceId).length;s.close();s=new PlatformStore(path);s.supplies.applyManual(actor,'inspect',inspection);assert.equal(s.audit(owner.workspaceId).length,count);
 assert.throws(()=>s.supplies.applyManual(actor,'replace',{...replacement,requestKey:randomUUID()}),/changed|refresh/i);
 const inventory=s.supplies.report(owner.workspaceId,{source:'device'},null).inventory[0]!;assert.deepEqual([inventory.paper,inventory.ribbon],[100,80]);assert.equal(s.supplies.detail(owner,d.id,'device').paperRemaining,30);
 const oldProfile=form('inspect',{deviceId:d.id,paper:20,ribbon:10,reason:'Old profile'});s.supplies.configure(owner,{model:'Mini',source:'device',paperCapacity:101,ribbonCapacity:80,paperPerCopy:1,ribbonPerCopy:1,lowThresholdPercent:20});assert.throws(()=>s.supplies.applyManual(actor,'inspect',oldProfile),/changed|refresh/i);
 const custody=form('inspect',{deviceId:d.id,paper:20,ribbon:10,reason:'Old custody'}),other=s.devices.addLocation(owner,{name:'Other'});s.memberships.setMember(owner,actor.id,'operations',[loc.id,other.id]);s.devices.update(owner,d.id,{name:d.name,locationId:other.id});assert.throws(()=>s.supplies.applyManual(actor,'inspect',custody),/changed|refresh/i);
 s.memberships.setMember(owner,actor.id,'operations',[other.id]);assert.throws(()=>s.supplies.applyManual(actor,'inspect',inspection),/Permission/);
 s.memberships.setMember(owner,actor.id,'viewer',[loc.id]);assert.throws(()=>s.supplies.applyManual(actor,'inspect',inspection),/Permission/);
 }finally{s.close();await rm(dir,{recursive:true,force:true});}
});
