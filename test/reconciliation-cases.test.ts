import test from 'node:test';
import assert from 'node:assert/strict';
import { openDatabase } from '../src/database.js';
import { SettlementStore } from '../src/settlements.js';
import type { User } from '../src/types.js';
const actor:User={id:'finance',email:'f@test.com',workspaceId:'w',workspaceName:'Shop',role:'admin'}, reviewer:User={...actor,id:'reviewer'};
const input={locationId:'l',orderId:'o',source:'simulation',currency:'CNY',type:'unconfirmed_payment'};
function setup(){
 const db=openDatabase(':memory:');db.exec("INSERT INTO workspaces VALUES ('w','Shop'); INSERT INTO locations(id,workspace_id,name,address) VALUES ('l','w','Shop',''); INSERT INTO devices(id,workspace_id,location_id,name,serial,model,created_at) VALUES ('d','w','l','Booth','S','Mini',1); INSERT INTO reported_payments(workspace_id,transaction_id,device_id,amount_minor,currency,occurred_at,received_at,source,location_id) VALUES ('w','t','d',1000,'CNY',100,100,'simulation','l'); INSERT INTO device_orders(workspace_id,order_id,device_id,transaction_id,photo_count,photos_json,received_at,updated_at,location_id) VALUES ('w','o','d','t',0,'[]',100,100,'l');");
 let authorized=true,auditOk=true;const store=new SettlementStore(db,()=>{assert.equal(db.isTransaction,true);if(!authorized)throw new Error('revoked');},()=>{if(!auditOk)throw new Error('audit unavailable');});
 store.addRule(actor,{locationId:'l',currency:'CNY',effectiveAt:0,feeBps:0,fixedFeeMinor:0,platformBps:0});
 const pay=()=>db.exec("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES ('p','w','o','p',1000,'CNY','confirmed','simulation',100,100)");
 return {db,store,pay,revoke:()=>{authorized=false;},failAudit:()=>{auditOk=false;}};
}
test('cases persist ownership and require live correction plus independent evidence-bound resolution',()=>{
 const {db,store,pay}=setup();try{
  const c=store.cases.open(actor,input);assert.equal(store.cases.open(actor,input).id,c.id);
  assert.throws(()=>store.cases.get('w',c.id,[]),/not found/);
  let current=store.cases.change(actor,c.id,'claim',{revision:c.revision});assert.equal(current.ownerId,actor.id);
  assert.throws(()=>store.cases.change(actor,c.id,'note',{revision:c.revision,reason:'stale'}),/changed/i);
  assert.throws(()=>store.cases.change(actor,c.id,'submit',{revision:current.revision,reference:'STATEMENT',reason:'Matched'}),/difference/i);
  pay();current=store.cases.change(actor,c.id,'submit',{revision:current.revision,reference:'STATEMENT',reason:'Matched'});
  assert.throws(()=>store.cases.change(actor,c.id,'approve',{revision:current.revision,reason:'Checked'}),/submitter/i);
  db.exec("UPDATE channel_payments SET updated_at=101 WHERE id='p'");
  assert.throws(()=>store.cases.change(reviewer,c.id,'approve',{revision:current.revision,reason:'Checked'}),/evidence/i);
  current=store.cases.change(reviewer,c.id,'return',{revision:current.revision,reason:'Refresh evidence'});
  current=store.cases.change(actor,c.id,'submit',{revision:current.revision,reference:'STATEMENT-2',reason:'Refreshed'});
  current=store.cases.change(reviewer,c.id,'approve',{revision:current.revision,reason:'Independently matched'});
  assert.equal(current.status,'resolved');assert.equal(current.history.at(-1)?.actorId,reviewer.id);
  store.sync(actor,'l');const bill=store.createBill(actor,{locationId:'l',source:'simulation',currency:'CNY',from:0,to:1000,requestKey:'resolved-bill'});store.reviewBill(reviewer,bill.id);
  assert.equal(store.makePayable(actor,bill.id).status,'payable');
  db.exec("UPDATE channel_payments SET amount_minor=999 WHERE id='p'");
  const changes=db.prepare('SELECT total_changes() n').get()!.n;
  assert.equal(store.cases.get('w',c.id,null).activeDifference,true);
  assert.equal(db.prepare('SELECT total_changes() n').get()!.n,changes);
  assert.throws(()=>store.recordPayment(actor,bill.id,{requestKey:'receipt',reference:'BANK',reason:'Matched',amountMinor:1000,currency:'CNY',receivedAt:101}),/reconciliation/);
 }finally{db.close();}
});
test('open cases block related bills after data correction until review; audit and authority are transactional',()=>{
 const {db,store,pay,revoke,failAudit}=setup();try{
  const c=store.cases.open(actor,input);pay();store.sync(actor,'l');const b=store.createBill(actor,{locationId:'l',source:'simulation',currency:'CNY',from:0,to:1000,requestKey:'bill'});store.reviewBill(reviewer,b.id);
  assert.throws(()=>store.makePayable(actor,b.id),/case/i);
  failAudit();assert.throws(()=>store.cases.change(actor,c.id,'claim',{revision:c.revision}),/audit/);
  assert.equal(store.cases.get('w',c.id,null).revision,c.revision);
  revoke();assert.throws(()=>store.cases.change(actor,c.id,'claim',{revision:c.revision}),/revoked/);
 }finally{db.close();}
});
