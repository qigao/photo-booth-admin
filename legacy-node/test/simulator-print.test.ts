import test from 'node:test';
import assert from 'node:assert/strict';
import { DatabaseSync } from 'node:sqlite';
import { randomUUID } from 'node:crypto';
import { SimulatorPrint } from './fixtures/simulator-print.js';

test('device caches one partial physical outcome and replays it for execute and query',()=>{
 const db=new DatabaseSync(':memory:');try{
  const printer=new SimulatorPrint(db),now=Date.now(),command={v:1 as const,type:'print.execute' as const,id:randomUUID(),jobId:randomUUID(),orderId:randomUUID(),copies:2,expiresAt:now+30000};
  const first=printer.receive(command,'partial',now)!;assert.equal(first.length,2);
  const result=JSON.parse(first[1]!);assert.equal(result.status,'failed');assert.equal(result.printedCopies,1);assert.equal(result.wastedCopies,1);
  assert.deepEqual(printer.receive(command,'success',now+1),first);
  const restarted=new SimulatorPrint(db);assert.deepEqual(restarted.receive({...command,type:'print.query',expiresAt:now+60000},'success',now+30001),first);
  assert.equal(restarted.receive({...command,copies:3},'success',now+2),null);
 }finally{db.close();}
});

test('query for a never-started attempt seals it as zero consumption before delayed execute',()=>{
 const db=new DatabaseSync(':memory:');try{
  const printer=new SimulatorPrint(db),now=Date.now(),command={v:1 as const,type:'print.query' as const,id:randomUUID(),jobId:randomUUID(),orderId:randomUUID(),copies:2,expiresAt:now+30000};
  const result=printer.receive(command,'success',now)!;assert.equal(JSON.parse(result[0]!).printedCopies,0);assert.equal(JSON.parse(result[0]!).wastedCopies,0);
  assert.deepEqual(printer.receive({...command,type:'print.execute'},'success',now+1),result);
 }finally{db.close();}
});
