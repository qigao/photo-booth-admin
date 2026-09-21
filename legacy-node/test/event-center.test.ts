import {test} from 'node:test';
import assert from 'node:assert/strict';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import WebSocket from 'ws';
import {PlatformStore} from '../src/store.js';
import {createApp} from '../src/app.js';
import {attachRuntime} from '../src/devices/runtime.js';
import {eventSnapshot} from '../src/event-center.js';

const until=async(check:()=>boolean)=>{const end=Date.now()+6000;while(!check()){if(Date.now()>end)throw new Error('State did not converge');await new Promise(r=>setTimeout(r,20));}};

test('readiness links use the current Shanghai day and source, and disappear when device access is revoked',()=>{
 const store=new PlatformStore(':memory:'),actor=store.createUser({email:'readiness-owner@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Readiness links').id,role:'admin'});
 const staff=store.createUser({email:'readiness-staff@test.com',passwordHash:'unused',workspaceId:actor.workspaceId,role:'viewer'}),site=store.devices.addLocation(actor,{name:'Readiness shop'});
 const previous=process.env.FRAME_DATA_SOURCE;
 try{
  store.memberships.setMember(actor,staff.id,'operations',[site.id]);
  for(const source of ['device','simulation']){
   process.env.FRAME_DATA_SOURCE=source;
   const snapshot=eventSnapshot(store,staff);
   assert.ok(snapshot.readinessLink);
   const link=new URL(snapshot.readinessLink,'https://example.test');
   assert.equal(link.pathname,'/dealer/details/readiness');assert.equal(link.searchParams.get('from'),snapshot.today);assert.equal(link.searchParams.get('to'),snapshot.today);
   assert.equal(link.searchParams.get('timezone'),'Asia/Shanghai');assert.equal(link.searchParams.get('source'),source==='device'?'channel':'simulation');
   assert.equal(link.searchParams.has('asOf'),false,'a volatile timestamp must not cause idle event broadcasts');
  }
  store.memberships.setMember(actor,staff.id,'finance',[site.id]);assert.equal(eventSnapshot(store,staff).readinessLink,null);
 }finally{if(previous===undefined)delete process.env.FRAME_DATA_SOURCE;else process.env.FRAME_DATA_SOURCE=previous;store.close();}
});
test('idle event snapshots suppress volatile timestamps but deliver changed metrics',async()=>{
 const store=new PlatformStore(':memory:'),actor=store.createUser({email:'idle@test.com',passwordHash:'test',workspaceId:store.createWorkspace('Idle').id,role:'admin'}),session=store.createSession(actor.id);
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,runtime=await attachRuntime(server,store,{tickMs:30}),socket=new WebSocket(base.replace('http:','ws:')+'/events',{origin:base,headers:{Cookie:`frame_session=${session.token}`}}),messages:ReturnType<typeof eventSnapshot>[]=[];
 socket.on('message',body=>messages.push(JSON.parse(body.toString())));
 try{await until(()=>messages.length>0);await new Promise(r=>setTimeout(r,200));assert.equal(messages.length,1);store.devices.addLocation(actor,{name:'New shop'});await until(()=>messages.some(m=>m.locations.length===1));assert.ok(messages.at(-1)!.updatedAt>messages[0]!.updatedAt);}
 finally{socket.terminate();await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});

test('event stream rejects foreign origins and removes revoked location and financial scope',{timeout:10000},async()=>{
 const store=new PlatformStore(':memory:');const owner=store.createUser({email:'owner@scope.test',passwordHash:'test',workspaceId:store.createWorkspace('Scoped').id,role:'admin'});
 const staff=store.createUser({email:'staff@scope.test',passwordHash:'test',workspaceId:owner.workspaceId,role:'viewer'});
 const location=store.devices.addLocation(owner,{name:'Allowed'}),hidden=store.devices.addLocation(owner,{name:'Hidden'});
 const device=store.devices.register(owner,{name:'Allowed booth',serial:'SCOPE-1',model:'Mini',locationId:location.id});store.devices.register(owner,{name:'Hidden booth',serial:'SCOPE-2',model:'Mini',locationId:hidden.id});
 store.memberships.setMember(owner,staff.id,'operations',[location.id]);
 store.telemetry.received(device,{v:1,id:'00000000-0000-4000-8000-000000000001',type:'payment',transactionId:'00000000-0000-4000-8000-000000000002',amountMinor:9900,currency:'CNY',occurredAt:Date.now()},true);
 assert.equal(eventSnapshot(store,staff).traffic.length,0);
 assert.equal(eventSnapshot(store,staff).finance,null);
 assert.deepEqual(eventSnapshot(store,staff).workload,{});
 assert.deepEqual(eventSnapshot(store,staff).workloadLinks,{exceptions:null,settlements:null});
 const session=store.createSession(staff.id),server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 const runtime=await attachRuntime(server,store,{tickMs:30});const url=base.replace('http:','ws:')+'/events';let socket:WebSocket|undefined;
 try{
  for(const options of [{origin:'https://foreign.test',headers:{Cookie:`frame_session=${session.token}`}},{origin:base}]){
   const denied=new WebSocket(url,options);denied.on('error',()=>{});const status=await new Promise<number>(resolve=>denied.once('unexpected-response',(_request,response)=>{response.resume();resolve(response.statusCode!);denied.terminate();}));assert.ok([401,403].includes(status));
  }
  socket=new WebSocket(url,{origin:base,headers:{Cookie:`frame_session=${session.token}`}});const messages:ReturnType<typeof eventSnapshot>[]=[];socket.on('message',body=>messages.push(JSON.parse(body.toString())));await until(()=>messages.length>0);assert.equal(messages[0]!.devices.length,1);assert.equal(messages[0]!.traffic.length,0);
  const revision=messages[0]!.accessRevision;store.memberships.setMember(owner,staff.id,'viewer',[hidden.id]);await until(()=>messages.some(m=>m.accessRevision!==revision));const current=messages.at(-1)!;assert.equal(current.devices[0]?.name,'Hidden booth');assert.equal(current.traffic.length,0);
 }finally{socket?.terminate();await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
