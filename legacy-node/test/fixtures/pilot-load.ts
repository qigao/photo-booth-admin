import { randomUUID } from 'node:crypto';
import { mkdirSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { join, resolve } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { setTimeout as delay } from 'node:timers/promises';
import { connectAsync, type MqttClient } from 'mqtt';
import { PlatformStore } from '../../src/store.js';
import { attachRuntime } from '../../src/devices/runtime.js';
import { RegistryError } from '../../src/devices/types.js';
import { backupDatabase, restoreDatabase } from '../../src/recovery.js';

export interface PilotLoadOptions { directory:string; devices:number; orders:number; ratePerSecond:number }
export interface PilotLoadReport {
  evidence:'simulation'; dealers:number; locations:number; workload:Omit<PilotLoadOptions,'directory'>;
  acceptedOrders:number; revenueMinor:number; duplicateReplayIgnored:boolean; crossDealerDenied:boolean; recoveryVerified:boolean;
  achievedOrdersPerSecond:number; loadDurationMs:number; acknowledgementP95Ms:number; schedulingLagP95Ms:number;
  backupMs:number; restoreMs:number; schema:number;
}
const percentile95=(values:number[])=>[...values].sort((a,b)=>a-b)[Math.max(0,Math.ceil(values.length*0.95)-1)]??0;
const event=()=>({v:1,id:randomUUID(),type:'order',orderId:randomUUID(),transactionId:randomUUID(),amountMinor:2500,currency:'CNY',paidAt:Date.now(),photoCount:2,photos:[] as string[]});

/** Owns only a newly created directory and an ephemeral loopback broker. No external endpoint option. */
export async function runPilotLoad(options:PilotLoadOptions):Promise<PilotLoadReport> {
  const {devices,orders,ratePerSecond}=options;
  if(!Number.isSafeInteger(devices)||devices<4||devices>100||!Number.isSafeInteger(orders)||orders<devices||orders>100000
      ||!Number.isFinite(ratePerSecond)||ratePerSecond<1||ratePerSecond>10000||orders/ratePerSecond>3600)throw new Error('Invalid workload: devices 4..100, orders devices..100000, rate 1..10000, duration at most one hour');
  const directory=resolve(options.directory);mkdirSync(directory,{mode:0o700});
  const file=join(directory,'database.sqlite');
  const store=new PlatformStore(file),server=createServer();
  let runtime:Awaited<ReturnType<typeof attachRuntime>>|undefined;
  const clients:MqttClient[]=[];
  let report:PilotLoadReport;
  try {
    const actors=[0,1].map(index=>store.createUser({workspaceId:store.createWorkspace(`Pilot dealer ${index+1}`).id,email:`pilot-${index}@example.test`,passwordHash:'disabled-pilot-login',role:'admin'}));
    const locations=actors.map(actor=>[0,1].map(index=>store.devices.addLocation(actor,{name:`Pilot store ${index+1}`})));
    const fleet=Array.from({length:devices},(_,index)=>{
      const dealer=index%2,actor=actors[dealer];
      const device=store.devices.register(actor,{name:`Pilot ${index+1}`,serial:`PILOT-${index+1}`,model:'Mini',locationId:locations[dealer][Math.floor(index/2)%2].id});
      return {device,dealer,credential:store.devices.issueCredential(actor,device.id)};
    });
    runtime=await attachRuntime(server,store);
    await new Promise<void>((resolve,reject)=>{server.once('error',reject);server.listen(0,'127.0.0.1',()=>{server.off('error',reject);resolve();});});
    const endpoint=`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`;
    const open=async(index:number)=>{
      const entry=fleet[index];
      const client=await connectAsync(endpoint,{username:entry.device.id,password:entry.credential,clientId:entry.device.id,protocolVersion:4,connectTimeout:5000,reconnectPeriod:0,keepalive:10});
      client.on('error',()=>{});clients.push(client);return client;
    };
    const publish=async(client:MqttClient,index:number,value:object)=>{
      let timer:ReturnType<typeof setTimeout>|undefined;
      try {
        await Promise.race([client.publishAsync(`v1/${fleet[index].device.workspaceId}/devices/${fleet[index].device.id}/events`,JSON.stringify(value),{qos:1}),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{void client.endAsync(true);reject(new Error('MQTT acknowledgement timed out'));},10000);})]);
      }finally{if(timer)clearTimeout(timer);}
    };
    // Sequential connection ramp stays within the broker's real admission policy.
    const connected:MqttClient[]=[];
    for(let index=0;index<devices;index++){
      const client=await open(index);connected.push(client);
      await publish(client,index,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-pilot',config:'1'});
    }
    const latency:number[]=[],lag:number[]=[],expected=[0,0];
    let first:ReturnType<typeof event>|undefined;
    const started=performance.now();
    const workers=connected.map(async(client,index)=>{
      for(let sequence=index;sequence<orders;sequence+=devices){
        const scheduled=started+sequence*1000/ratePerSecond;
        if(scheduled>performance.now())await delay(scheduled-performance.now());
        const value=event();if(sequence===0)first=value;
        const sent=performance.now();lag.push(Math.max(0,sent-scheduled));
        await publish(client,index,value);latency.push(performance.now()-sent);expected[fleet[index].dealer]++;
      }
    });
    // Wait for every worker before closing shared resources if any one fails.
    const outcomes=await Promise.allSettled(workers);
    if(outcomes.some(result=>result.status==='rejected'))throw new Error('MQTT load failed');
    const loadDurationMs=performance.now()-started;
    await connected[0].endAsync(true);
    const buffered=event();await delay(20);
    const reconnected=await open(0);
    await publish(reconnected,0,first!); // Same event after reconnect must not duplicate revenue.
    await publish(reconnected,0,buffered);expected[0]++;
    let crossDealerDenied=false;
    try { store.orders.get(actors[1].workspaceId,first!.orderId); }
    catch(error){if(error instanceof RegistryError&&error.status===404)crossDealerDenied=true;else throw error;}
    const db=new DatabaseSync(file,{readOnly:true});
    let acceptedOrders=0,revenueMinor=0;
    try {
      for(let dealer=0;dealer<2;dealer++){
        const row=db.prepare(`SELECT COUNT(*) n,COALESCE(SUM(p.amount_minor),0) amount FROM device_orders o JOIN reported_payments p ON p.workspace_id=o.workspace_id AND p.transaction_id=o.transaction_id WHERE o.workspace_id=? AND p.source='simulation'`).get(actors[dealer].workspaceId)!;
        if(Number(row.n)!==expected[dealer]||Number(row.amount)!==expected[dealer]*2500)throw new Error('Persisted order/revenue mismatch');
        acceptedOrders+=Number(row.n);revenueMinor+=Number(row.amount);
      }
      if(Number(db.prepare('SELECT COUNT(*) n FROM device_orders').get()!.n)!==orders+1)throw new Error('Unexpected order count');
    }finally{db.close();}
    if(!crossDealerDenied)throw new Error('Cross-dealer isolation failed');
    const backupStart=performance.now();const manifest=await backupDatabase(file,join(directory,'backup'));const backupMs=performance.now()-backupStart;
    const restoreStart=performance.now();await restoreDatabase(join(directory,'backup'),join(directory,'restored.sqlite'));const restoreMs=performance.now()-restoreStart;
    report={evidence:'simulation',dealers:2,locations:4,workload:{devices,orders,ratePerSecond},acceptedOrders,revenueMinor,duplicateReplayIgnored:true,crossDealerDenied,recoveryVerified:true,achievedOrdersPerSecond:orders/(loadDurationMs/1000),loadDurationMs,acknowledgementP95Ms:percentile95(latency),schedulingLagP95Ms:percentile95(lag),backupMs,restoreMs,schema:manifest.schema};
  }finally{
    await Promise.allSettled(clients.map(client=>client.endAsync(true)));
    try { await runtime?.close(); }
    finally {
      try { if(server.listening)await new Promise<void>(resolve=>server.close(()=>resolve())); }
      finally { store.close(); }
    }
  }
  writeFileSync(join(directory,'report.json'),JSON.stringify(report,null,2)+'\n',{flag:'wx',mode:0o600});
  return report;
}
