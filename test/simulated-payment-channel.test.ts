import {test} from 'node:test';
import assert from 'node:assert/strict';
import {paymentProviders,simulatedPaymentChannel} from '../src/simulated-payment-channel.js';

test('backend selection covers three channels and merchant identity is stable and dealer-specific',()=>{
  const selected=new Set<string>();
  for(let i=0;i<100;i++)selected.add(simulatedPaymentChannel('dealer-a',`order-${i}`).provider);
  assert.deepEqual([...selected].sort(),[...paymentProviders].sort());
  for(const provider of paymentProviders){
    const first=simulatedPaymentChannel('dealer-a','one',provider);
    assert.deepEqual(first,simulatedPaymentChannel('dealer-a','two',provider));
    assert.notEqual(first.merchantId,simulatedPaymentChannel('dealer-b','one',provider).merchantId);
  }
  for(const invalid of [null,'',{},'ALIPAY','stripe'])assert.throws(()=>simulatedPaymentChannel('ws','order',invalid),/Invalid payment provider/);
});
