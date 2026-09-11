import test from 'node:test';
import assert from 'node:assert/strict';
import { PlatformStore } from '../src/store.js';

function setup() {
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Supply workspace'),owner=store.createUser({email:'supply-workspace@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'}),staff=store.createUser({email:'supply-staff@test.com',passwordHash:'unused',workspaceId:ws.id,role:'viewer'});
 const location=store.devices.addLocation(owner,{name:'Visible shop'}),hidden=store.devices.addLocation(owner,{name:'Hidden shop'});store.memberships.setMember(owner,staff.id,'operations',[location.id]);
 const devices=Array.from({length:12},(_,i)=>store.devices.register(owner,{name:`Booth ${String(i).padStart(2,'0')}`,serial:`PAGE-${i}`,model:'Mini',locationId:location.id}));
 store.devices.register(owner,{name:'Hidden booth',serial:'HIDDEN',model:'Classic',locationId:hidden.id});
 store.supplies.configure(owner,{model:'Mini',source:'device',paperCapacity:100,ribbonCapacity:100,paperPerCopy:1,ribbonPerCopy:1,lowThresholdPercent:20});
 store.supplies.configure(owner,{model:'Classic',source:'device',paperCapacity:100,ribbonCapacity:100,paperPerCopy:1,ribbonPerCopy:1,lowThresholdPercent:20});
 const query={source:'device' as const,view:'devices' as const,locationId:'',model:'',q:'',status:'all' as const,historyAction:'',page:1,pageSize:10,detailPage:1};
 return {store,owner,staff,location,hidden,devices,query};
}

test('supplies workspace scopes counts before status/page and leaves inactive history unloaded',()=>{
 const f=setup();try{
  const now=Date.now();f.store.supplies.inspect(f.owner,{deviceId:f.devices[0].id,source:'device',paper:10,ribbon:10,reason:'Low count'},now);
  f.store.supplies.inspect(f.owner,{deviceId:f.devices[1].id,source:'device',paper:90,ribbon:90,reason:'Full count'},now);
  const result=f.store.supplies.workspace(f.staff,f.query,[f.location.id]);
  assert.deepEqual(result.summary,{total:12,low:1,uncertain:0,unknown:10});assert.equal(result.devices.total,12);assert.equal(result.devices.rows.length,10);
  assert.deepEqual(result.devices.rows.map(row=>row.deviceName),Array.from({length:10},(_,i)=>`Booth ${String(i).padStart(2,'0')}`));
  assert.equal(result.history.rows.length,0);assert.equal(result.history.page,1);assert.equal(result.profiles.rows.length,0);assert.deepEqual(result.models,['Classic','Mini']);
  const low=f.store.supplies.workspace(f.staff,{...f.query,status:'low'},[f.location.id]);assert.equal(low.devices.total,1);assert.equal(low.summary.total,12);assert.equal(low.devices.rows[0].availableCopies,10);
  assert.equal(f.store.supplies.workspace(f.staff,{...f.query,status:'healthy'},[f.location.id]).devices.total,1);
  f.store.supplies.configure(f.owner,{model:'Mini',source:'device',paperCapacity:100,ribbonCapacity:100,paperPerCopy:1,ribbonPerCopy:1,lowThresholdPercent:1});
  assert.equal(f.store.supplies.workspace(f.staff,{...f.query,status:'low'},[f.location.id]).devices.total,1,'existing load retains its own threshold');
  f.store.supplies.ingestPrint(f.devices[0],{id:'uncertain-print',operationId:'uncertain-operation',orderId:'order',status:'failed',occurredAt:now+10},'device',now+1,now+10);
  const uncertain=f.store.supplies.workspace(f.staff,{...f.query,status:'uncertain'},[f.location.id]);assert.equal(uncertain.devices.total,1);assert.equal(uncertain.devices.rows[0].availableCopies,null);assert.equal(uncertain.summary.low,0);
  assert.equal(f.store.supplies.workspace(f.staff,{...f.query,q:'PAGE-11'},[f.location.id]).devices.rows[0].deviceId,f.devices[11].id);
  assert.equal(f.store.supplies.workspace(f.staff,{...f.query,page:2},[f.location.id]).devices.rows.length,2);
  assert.equal(f.store.supplies.workspace(f.staff,{...f.query,source:'simulation'},[f.location.id]).summary.unknown,12);
  assert.throws(()=>f.store.supplies.workspace(f.staff,{...f.query,page:3},[f.location.id]),/page/i);
  assert.equal(f.store.supplies.workspace(f.staff,{...f.query,view:'stock',page:1,detailPage:999},[f.location.id]).devices.rows.length,0);
 }finally{f.store.close();}
});

test('history calendar bounds use Shanghai days and retain authorized evidence after device moves',()=>{
 const f=setup();try{
  const device=f.devices[0],start=Date.parse('2026-09-10T16:00:00Z');
  for(const [at,reason] of [[start-1,'Before'],[start,'Start'],[start+86400000-1,'End'],[start+86400000,'After']] as const)f.store.supplies.inspect(f.owner,{deviceId:device.id,source:'device',paper:10,ribbon:10,reason},at);
  const query={...f.query,view:'history' as const,historyAction:'inspect',from:'2026-09-11',to:'2026-09-11'};
  const page=f.store.supplies.workspace(f.staff,query,[f.location.id]);assert.deepEqual(page.history.rows.map(row=>row.reason),['End','Start']);
  f.store.devices.update(f.owner,device.id,{name:device.name,locationId:f.hidden.id});
  assert.equal(f.store.supplies.workspace(f.staff,query,[f.location.id]).history.total,2);
  assert.throws(()=>f.store.supplies.workspace(f.staff,query,[f.location.id],device.id),/not found/);
  for(const from of ['2026-02-30','2026-13-01','09-11-2026'])assert.throws(()=>f.store.supplies.workspace(f.staff,{...query,from},[f.location.id]),/date/i);
 }finally{f.store.close();}
});

test('supplies history exposes pages beyond200 with historical location scope and stable ordering',()=>{
 const f=setup();try{
  for(let i=0;i<211;i++)f.store.supplies.adjustStock(f.owner,{locationId:f.location.id,model:'Mini',source:'device',paperDelta:1,ribbonDelta:1,reason:`Arrival ${i}`});
  f.store.supplies.adjustStock(f.owner,{locationId:f.hidden.id,model:'Classic',source:'device',paperDelta:999,ribbonDelta:999,reason:'Hidden arrival'});
  const query={...f.query,view:'history' as const,historyAction:'stock',page:22};
  const last=f.store.supplies.workspace(f.staff,query,[f.location.id]);assert.equal(last.history.total,211);assert.equal(last.history.pages,22);assert.equal(last.history.rows.length,1);assert.equal(last.history.rows[0].reason,'Arrival 0');
  assert.deepEqual(last.devices.rows,[]);assert.equal(last.devices.page,1);
  const first=f.store.supplies.workspace(f.staff,{...query,page:1},[f.location.id]);assert.equal(first.history.rows[0].reason,'Arrival 210');
  const selected=f.store.supplies.workspace(f.staff,{...query,page:999,detailPage:1,q:'Hidden',model:'Classic',locationId:f.hidden.id},[f.location.id],f.devices[0].id);
  assert.equal(selected.history.total,0);assert.equal(selected.history.page,1);
  assert.equal(f.store.supplies.workspace(f.staff,{...query,page:1,historyAction:'configure'},[f.location.id]).history.total,0);
  assert.equal(f.store.supplies.workspace(f.staff,{...query,page:1,view:'models',historyAction:''},[f.location.id]).profiles.total,2);
 }finally{f.store.close();}
});

