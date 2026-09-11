import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, readFile, rm, mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { HealthMonitor } from '../src/health.js';
import { HealthHistory } from '../src/health-history.js';

test('component transitions survive restart, deduplicate unchanged probes and never persist probe errors',async()=>{
  const root=await mkdtemp(join(tmpdir(),'frame-health-history-'));
  try{
    const file=join(root,'health.json'),history=new HealthHistory(file);
    let broken=true;
    const probes={database:()=> 'healthy' as const,broker:()=> 'healthy' as const,s3:()=>{if(broken)throw Error('PRIVATE-key-path-and-password');return 'healthy' as const;},payment:()=> 'unconfigured' as const};
    const monitor=new HealthMonitor(probes,{history,cacheMs:0});
    const first=await monitor.sample();assert.equal(first.history?.persistence,'healthy');
    assert.equal(first.history?.events.length,5);
    assert.ok(first.history?.events.some(row=>row.component==='s3'&&row.to==='unavailable'));
    const stored=await readFile(file,'utf8');assert.ok(!stored.includes('PRIVATE'));
    await monitor.sample();assert.equal(await readFile(file,'utf8'),stored);
    const reloaded=new HealthHistory(file),restarted=new HealthMonitor(probes,{history:reloaded,cacheMs:0});
    assert.equal((await restarted.sample()).history?.events.length,5);
    broken=false;const recovered=await restarted.sample();
    assert.equal(recovered.history?.events.length,6);
    assert.deepEqual(recovered.history?.events.at(-1)?.component,'s3');
    assert.equal(recovered.history?.events.at(-1)?.from,'unavailable');assert.equal(recovered.history?.events.at(-1)?.to,'healthy');
    assert.equal(new HealthHistory(file).report().events.length,6);
  }finally{await rm(root,{recursive:true,force:true});}
});

test('history write failure remains visible, retries without new transitions and bounds retained records',async()=>{
  const root=await mkdtemp(join(tmpdir(),'frame-health-write-'));
  try{
    const parent=join(root,'missing'),file=join(parent,'health.json'),history=new HealthHistory(file);
    let healthy=true;
    const monitor=new HealthMonitor({database:()=>healthy?'healthy':'unavailable',broker:()=> 'healthy'},{history,cacheMs:0});
    const first=await monitor.sample();assert.equal(first.coreReady,true);assert.equal(first.history?.persistence,'unavailable');
    const pendingCount=first.history!.events.length;
    await mkdir(parent);assert.equal((await monitor.sample()).history?.persistence,'healthy');
    assert.equal(new HealthHistory(file).report().events.length,pendingCount);
    for(let i=0;i<70;i++){healthy=!healthy;await monitor.sample();}
    assert.equal(history.report().events.length,64);
    assert.equal(new HealthHistory(file).report().events.length,64);
  }finally{await rm(root,{recursive:true,force:true});}
});

test('invalid or oversized history is rejected without overwriting existing evidence',async()=>{
  const root=await mkdtemp(join(tmpdir(),'frame-health-invalid-'));
  try{
    const file=join(root,'health.json');
    for(const content of ['not-json',JSON.stringify({format:1,events:[{component:'secret-path'}]}),'x'.repeat(262145)]){
      await writeFile(file,content);
      assert.throws(()=>new HealthHistory(file),/health history/i);
      assert.equal(await readFile(file,'utf8'),content);
    }
  }finally{await rm(root,{recursive:true,force:true});}
});


for(const restart of [false,true])test(`planned shutdown${restart?' and immediate restart':''} does not persist cancelled probes as incidents`,async()=>{
  const root=await mkdtemp(join(tmpdir(),'frame-health-stop-'));
  try{
    const file=join(root,'health.json'),history=new HealthHistory(file);
    let blocked=false,release:()=>void=()=>{},entered:()=>void=()=>{};
    const started=new Promise<void>(resolve=>entered=resolve);
    const monitor=new HealthMonitor({database:()=> 'healthy',broker:()=> 'healthy',s3:()=>blocked?new Promise<'healthy'>(resolve=>{release=()=>resolve('healthy');entered();}):'healthy'},{history,cacheMs:0});
    await monitor.sample();const before=await readFile(file,'utf8');
    blocked=true;const pending=monitor.sample();await started;monitor.stop();if(restart)monitor.start(10000);release();
    const final=await pending;monitor.stop();assert.equal(final.coreReady,false);
    assert.equal(await readFile(file,'utf8'),before);
    assert.equal(history.report().events.filter(row=>row.component==='s3').length,1);
  }finally{await rm(root,{recursive:true,force:true});}
});
