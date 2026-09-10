import {test} from 'node:test';
import assert from 'node:assert/strict';
import {openDatabase} from '../src/database.js';
import {DeviceRegistry} from '../src/devices/store.js';
import {AnalyticsStore} from '../src/devices/analytics.js';
import {OrderStore} from '../src/orders.js';
import type {User} from '../src/types.js';

test('photo deletion admission and finalization authorize under the write transaction',()=>{
  const db=openDatabase(':memory:');
  try{
    db.exec("INSERT INTO workspaces VALUES ('w','Dealer'); INSERT INTO users(id,email,password_hash,workspace_id,role) VALUES ('u','photo@test.com','unused','w','admin');");
    const actor:User={id:'u',email:'photo@test.com',workspaceId:'w',workspaceName:'Dealer',role:'admin'};
    const registry=new DeviceRegistry(db,()=>{}),site=registry.addLocation(actor,{name:'Shop'});
    const device=registry.register(actor,{name:'Booth',serial:'TX-PHOTO',model:'Mini',locationId:site.id});
    let permitted=true;
    const orders=new OrderStore(db,new AnalyticsStore(db),()=>{},()=>{assert.equal(db.isTransaction,true);if(!permitted)throw new Error('revoked');});
    orders.ingest(device,{orderId:'o',transactionId:'p',amountMinor:100,currency:'CNY',paidAt:Date.now(),photoCount:1,photos:[`w/${device.id}/o/1.png`]},'device',Date.now());
    orders.beginCollectionDelete(actor,'o');orders.beginDelete(actor,'o',0);
    permitted=false;assert.throws(()=>orders.finishDelete(actor,'o',0),/revoked/);
    assert.equal(orders.get('w','o').photoStates[0],'pending');
    permitted=true;orders.finishDelete(actor,'o',0);orders.finishCollectionDelete(actor,'o');
    assert.equal(orders.get('w','o').collectionState,'deleted');
  }finally{db.close();}
});
