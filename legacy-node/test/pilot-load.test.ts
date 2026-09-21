import { spawnSync } from 'node:child_process';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { runPilotLoad } from './fixtures/pilot-load.js';

test('isolated MQTT rehearsal persists exact simulated orders after reconnect/replay and verified restore', {timeout:30000}, async () => {
  const root=await mkdtemp(join(tmpdir(),'frame-pilot-'));
  try {
    const directory=join(root,'run');
    const report=await runPilotLoad({directory,devices:4,orders:8,ratePerSecond:40});
    assert.equal(report.evidence,'simulation');
    assert.equal(report.acceptedOrders,9);
    assert.equal(report.revenueMinor,22500);
    assert.equal(report.duplicateReplayIgnored,true);
    assert.equal(report.crossDealerDenied,true);
    assert.equal(report.recoveryVerified,true);
    assert.equal(report.dealers,2);assert.equal(report.locations,4);
    assert.ok(report.achievedOrdersPerSecond>0);
    const restored=new DatabaseSync(join(directory,'restored.sqlite'),{readOnly:true});
    try {
      assert.equal(restored.prepare('SELECT COUNT(*) n FROM device_orders').get()?.n,9);
      assert.equal(restored.prepare("SELECT COUNT(*) n FROM reported_payments WHERE source != 'simulation'").get()?.n,0);
    }finally{restored.close();}
    const saved=JSON.parse(await readFile(join(directory,'report.json'),'utf8'));
    assert.equal(saved.acceptedOrders,9);
    assert.equal('password' in saved,false);
  }finally{await rm(root,{recursive:true,force:true});}
});

test('rehearsal refuses existing output and invalid workload before writing', async () => {
  const root=await mkdtemp(join(tmpdir(),'frame-pilot-existing-'));
  try {
    await writeFile(join(root,'marker'),'keep');
    await assert.rejects(runPilotLoad({directory:root,devices:4,orders:8,ratePerSecond:40}));
    assert.equal(await readFile(join(root,'marker'),'utf8'),'keep');
    for(const patch of [{devices:0},{devices:101},{orders:0},{orders:1.5},{ratePerSecond:0},{ratePerSecond:Infinity}]) {
      await assert.rejects(runPilotLoad({directory:join(root,'invalid'),devices:4,orders:8,ratePerSecond:40,...patch}),/workload/i);
    }
    await assert.rejects(readFile(join(root,'invalid','database.sqlite')));
  }finally{await rm(root,{recursive:true,force:true});}
});


test('pilot CLI requires explicit workload and writes a simulation report only on success', {timeout:30000}, async () => {
  const root=await mkdtemp(join(tmpdir(),'frame-pilot-cli-'));
  try {
    const directory=join(root,'run');
    const args=['--import','tsx','legacy-node/test/fixtures/pilot-load-cli.ts'];
    const invalid=spawnSync(process.execPath,[...args,directory,'4','8'],{encoding:'utf8',timeout:10000});
    assert.equal(invalid.status,1);
    await assert.rejects(readFile(join(directory,'report.json')));
    const result=spawnSync(process.execPath,[...args,directory,'4','8','40'],{encoding:'utf8',timeout:20000});
    assert.equal(result.status,0,result.stderr);
    const report=JSON.parse(result.stdout);
    assert.equal(report.acceptedOrders,9);assert.equal(report.evidence,'simulation');
  }finally{await rm(root,{recursive:true,force:true});}
});


test('shutdown persistence failure releases runtime and never publishes a success report', {timeout:15000}, async () => {
  const root=await mkdtemp(join(tmpdir(),'frame-pilot-shutdown-'));
  try {
    const script=`
      import {runPilotLoad} from './legacy-node/test/fixtures/pilot-load.ts';
      import {OperationsStore} from './legacy-node/src/operations.ts';
      import {existsSync} from 'node:fs';
      import {join} from 'node:path';
      let offline=0;
      const original=OperationsStore.prototype.observeRuntime;
      OperationsStore.prototype.observeRuntime=function(healthy,now){
        if(!healthy && ++offline===2)throw new Error('simulated shutdown persistence failure');
        return original.call(this,healthy,now);
      };
      let rejected=false;
      try { await runPilotLoad({directory:process.argv[1],devices:4,orders:8,ratePerSecond:40}); }
      catch { rejected=true; }
      if(!rejected || existsSync(join(process.argv[1],'report.json')))process.exitCode=1;
    `;
    const result=spawnSync(process.execPath,['--import','tsx','--input-type=module','-e',script,join(root,'run')],{encoding:'utf8',timeout:5000});
    assert.equal(result.status,0,result.error?.message??result.stderr);
  }finally{await rm(root,{recursive:true,force:true});}
});
