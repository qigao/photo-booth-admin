import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { HealthHistory } from '../src/health-history.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { HealthMonitor, type HealthStatus, type HealthSnapshot } from '../src/health.js';

test('health HTTP keeps public output minimal and rechecks platform authority after probe await', async () => {
  const directory=await mkdtemp(join(tmpdir(),'frame-private-health-'));
  const store=new PlatformStore(':memory:'),workspace=store.createWorkspace('Health');
  const owner=store.createUser({email:'health-owner@example.test',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const other=store.createUser({email:'health-other@example.test',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  store.platform.provision(owner.id,'platform_admin');store.platform.provision(other.id,'platform_admin');
  let blocking=false,release:((status:HealthStatus)=>void)|undefined,entered:()=>void=()=>{};
  const started=new Promise<void>(resolve=>entered=resolve);
  const health=new HealthMonitor({database:()=>store.databaseHealth(),broker:()=> 'healthy',s3:()=>blocking?new Promise<HealthStatus>(resolve=>{release=resolve;entered();}):'healthy',payment:()=> 'unconfigured'},{cacheMs:0,history:new HealthHistory(join(directory,'history.json'))});
  const server=createApp({store,health}).listen(0,'127.0.0.1');await once(server,'listening');
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,session=store.createSession(owner.id);
  try {
    assert.deepEqual(await(await fetch(base+'/health/live')).json(),{status:'alive'});
    assert.deepEqual(await(await fetch(base+'/health/ready')).json(),{status:'ready'});
    const report=await(await fetch(base+'/platform/health',{headers:{Cookie:`frame_session=${session.token}`}})).json() as HealthSnapshot;
    assert.equal(report.components.payment.status,'unconfigured');
    assert.equal(report.history?.persistence,'healthy');assert.ok(report.history?.events.some(row=>row.component==='payment'&&row.to==='unconfigured'));
    assert.ok(!JSON.stringify(report).includes(directory));
    blocking=true;
    const pending=fetch(base+'/platform/health',{headers:{Cookie:`frame_session=${session.token}`}});
    await started;store.platform.provision(owner.id,null);release!('healthy');
    const denied=await pending;assert.equal(denied.status,403);assert.ok(!(await denied.text()).includes('components'));
    assert.equal((await fetch(base+'/platform/health',{redirect:'manual'})).status,303);
    health.stop();
    const draining=await fetch(base+'/health/ready');assert.equal(draining.status,503);assert.deepEqual(await draining.json(),{status:'unavailable'});
    assert.equal((await fetch(base+'/health/live')).status,200);
  }finally{release?.('unavailable');await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();await rm(directory,{recursive:true,force:true});}
});
