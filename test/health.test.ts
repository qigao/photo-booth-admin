import { test } from 'node:test';
import assert from 'node:assert/strict';
import { HealthMonitor } from '../src/health.js';

test('health probes share work, isolate component failures and never expose raw exceptions', async () => {
  let calls=0,broken=true;
  const monitor=new HealthMonitor({database:()=>{calls++;return 'healthy';},broker:()=> 'healthy',s3:()=>{if(broken)throw Error('secret credential in upstream error');return 'healthy';},payment:()=> 'unconfigured'},{cacheMs:10000});
  const [a,b]=await Promise.all([monitor.sample(),monitor.sample()]);
  assert.deepEqual(a,b);assert.equal(calls,1);assert.equal(a.coreReady,true);assert.equal(a.components.s3.status,'unavailable');assert.equal(a.components.payment.status,'unconfigured');assert.ok(!JSON.stringify(a).includes('secret'));
  broken=false;await monitor.sample();assert.equal(calls,1);
  const recovered=await monitor.sample(true);assert.equal(recovered.components.s3.status,'healthy');assert.ok(recovered.events.some(e=>e.component==='s3'&&e.from==='unavailable'&&e.to==='healthy'));
});

test('stalled checks time out, core readiness fails, and transition history is bounded', async () => {
  let healthy=true,calls=0;
  const monitor=new HealthMonitor({database:()=>healthy?'healthy':'unavailable',broker:()=>{calls++;return new Promise(()=>{});},s3:()=> 'unknown',payment:()=> 'unconfigured'},{timeoutMs:5,cacheMs:0});
  for(let i=0;i<70;i++){healthy=!healthy;await monitor.sample(true);}
  const report=await monitor.sample(true);assert.equal(report.coreReady,false);assert.equal(report.components.broker.status,'unavailable');assert.equal(report.components.broker.reason,'timeout');assert.ok(report.events.length<=64);
  assert.equal(calls,1,'an uncooperative probe must not accumulate concurrent operations after each timeout');
});

test('late success from a timed-out attempt cannot restore readiness without a fresh probe',async()=>{
  let release:(status:'healthy')=>void=()=>{};let calls=0;
  const monitor=new HealthMonitor({database:()=> 'healthy',broker:()=>{calls++;return calls===1?new Promise<'healthy'>(resolve=>release=resolve):'healthy';}},{cacheMs:0,timeoutMs:5});
  assert.equal((await monitor.sample()).coreReady,false);
  const pending=monitor.sample(true);release('healthy');
  assert.equal((await pending).coreReady,false);
  assert.equal((await monitor.sample(true)).coreReady,true);assert.equal(calls,2);
});
