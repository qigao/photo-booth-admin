import { test } from 'node:test';
import assert from 'node:assert/strict';
import { DatabaseSync } from 'node:sqlite';
import { randomUUID } from 'node:crypto';
import { SimulatorConfiguration } from './fixtures/simulator-configuration.js';
const config={currency:'CNY',packages:[{id:'standard',name:'Standard',priceMinor:2500,copies:1}],timezone:'Asia/Shanghai',weeklyHours:Array(7).fill({start:0,end:1440}),captureCountdownSeconds:3,printEnabled:true};
test('simulator configuration persists CAS, duplicate receipts and rollback across reconnect',()=>{
 const db=new DatabaseSync(':memory:');const sim=new SimulatorConfiguration(db,'workspace','device');const now=Date.now();
 const command={v:1,id:randomUUID(),type:'configuration.apply',deploymentId:'',versionId:randomUUID(),expectedVersionId:'1',expiresAt:now+30000,config,rollback:false};command.deploymentId=command.id;
 try{
  const replies=sim.receive(command,'success',now)!;assert.equal(replies.length,2);assert.equal(JSON.parse(replies[1]).status,'applied');assert.equal(sim.version(),command.versionId);
  assert.deepEqual(sim.receive(command,'success',now+1),replies);
  const reopened=new SimulatorConfiguration(db,'workspace','device');assert.equal(reopened.version(),command.versionId);
  const conflict={...command,id:randomUUID(),deploymentId:randomUUID(),versionId:randomUUID()};conflict.deploymentId=conflict.id;
  assert.equal(JSON.parse(sim.receive(conflict,'success',now+2)![1]).status,'failed');assert.equal(sim.version(),command.versionId);
  const rollback={...conflict,id:randomUUID(),deploymentId:'',expectedVersionId:command.versionId,rollback:true};rollback.deploymentId=rollback.id;
  assert.equal(JSON.parse(sim.receive(rollback,'success',now+3)![1]).status,'applied');
  assert.equal(sim.receive({...rollback,id:randomUUID(),expiresAt:now-1},'success',now),null);
  assert.equal(sim.receive({...rollback,password:'secret'},'success',now),null);
  assert.equal(new SimulatorConfiguration(db,'different-workspace','device').version(),'1');
 }finally{db.close();}
});
