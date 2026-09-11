import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { parseEvent } from '../src/devices/telemetry.js';

test('configuration protocol requires explicit capability and bounded CAS receipts',()=>{
 const heartbeat={v:1,id:randomUUID(),type:'heartbeat',firmware:'test',config:'1',availability:'available',health:'healthy',configCapabilities:['config-apply','config-rollback']};
 assert.equal(parseEvent(heartbeat).type,'heartbeat');
 assert.throws(()=>parseEvent({...heartbeat,configCapabilities:['config-apply','config-apply']}));
 assert.throws(()=>parseEvent({...heartbeat,configCapabilities:['secret']}));
 const receipt={v:1,id:randomUUID(),type:'configuration',deploymentId:randomUUID(),versionId:randomUUID(),expectedVersionId:'1',sequence:1,status:'applied',occurredAt:Date.now(),message:'Applied'};
 assert.equal(parseEvent(receipt).type,'configuration');
 for(const update of [{expectedVersionId:undefined},{sequence:-1},{status:'sent'},{versionId:'x'},{message:'x'.repeat(501)},{password:'secret'}])assert.throws(()=>parseEvent({...receipt,...update}));
 const order={v:1,id:randomUUID(),type:'order',orderId:randomUUID(),transactionId:randomUUID(),amountMinor:2500,currency:'CNY',paidAt:Date.now(),photoCount:0,photos:[],pricing:{versionId:randomUUID(),packageId:'standard'}};
 assert.equal(parseEvent(order).type,'order');
 assert.throws(()=>parseEvent({...order,pricing:{...order.pricing,priceMinor:1}}));
 assert.throws(()=>parseEvent({...order,pricing:{...order.pricing,versionId:'bad'}}));
});
