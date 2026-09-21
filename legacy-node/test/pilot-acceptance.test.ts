import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import type { Server } from 'node:http';
import { connect, type IClientOptions, type MqttClient } from 'mqtt';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { attachRuntime } from '../src/devices/runtime.js';
import { backupDatabase, restoreDatabase } from '../src/recovery.js';
import type { User } from '../src/types.js';

type Session=ReturnType<PlatformStore['createSession']>;
const roles=['owner','manager','operations','finance','clerk','viewer','refund_approver'] as const;
// Literal expected access, independent of the production role templates.
const pages=['/devices','/orders/operations','/settlements','/members'] as const;
const matrix={owner:[200,200,200,200],manager:[200,200,200,403],operations:[200,403,403,403],finance:[403,200,200,403],clerk:[403,200,403,403],viewer:[200,403,403,403],refund_approver:[403,403,403,403]} as const;

test('two-dealer pilot covers direct accounts, every role, MQTT replay, separated refunds and restored settlement access', {timeout:60000}, async t => {
  const directory=await mkdtemp(join(tmpdir(),'frame-pilot-acceptance-'));
  let storeHandle:PlatformStore|undefined,serverHandle:Server|undefined,runtimeHandle:Awaited<ReturnType<typeof attachRuntime>>|undefined;
  const clients:MqttClient[]=[];
  try {
  const database=join(directory,'database.sqlite'),store=storeHandle=new PlatformStore(database);
  const server=serverHandle=createApp({store}).listen(0,'127.0.0.1');
  await once(server,'listening');
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  runtimeHandle=await attachRuntime(server,store);
  const open=async(options:IClientOptions)=>{
    const client=connect(base.replace('http:','ws:')+'/mqtt',options);clients.push(client);
    client.on('error',()=>{});
    await new Promise<void>((resolve,reject)=>{
      const cleanup=()=>{clearTimeout(timer);client.off('connect',ready);client.off('error',failed);client.off('close',closed);};
      const ready=()=>{cleanup();resolve();};
      const failed=(error:Error)=>{cleanup();reject(error);};
      const closed=()=>failed(new Error('Pilot MQTT connection closed'));
      const timer=setTimeout(()=>failed(new Error('Pilot MQTT connection timeout')),5000);
      client.once('connect',ready);client.once('error',failed);client.once('close',closed);
    });
    return client;
  };
  const publish=async(client:MqttClient,topic:string,event:object)=>{
    let timer:ReturnType<typeof setTimeout>|undefined;
    try { await Promise.race([client.publishAsync(topic,JSON.stringify(event),{qos:1}),new Promise<never>((_,reject)=>{timer=setTimeout(()=>reject(new Error('Pilot MQTT ACK timeout')),5000);})]); }
    finally { if(timer)clearTimeout(timer); }
  };
  const request=(session:Session,path:string,body?:Record<string,string>)=>fetch(base+path,{signal:AbortSignal.timeout(5000),redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${session.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded',Origin:base}:{})},body:body?new URLSearchParams({_csrf:session.csrf,...body}):undefined});
    const bootstrap=[0,1].map(index=>store.createUser({email:`bootstrap-${index}@example.test`,passwordHash:'disabled-fixture-login',workspaceId:store.createWorkspace(`Pilot dealer ${index}`).id,role:'admin'}));
    const shops=bootstrap.map(owner=>[0,1].map(index=>store.devices.addLocation(owner,{name:`${owner.workspaceName} shop ${index}`})));
    const roster:Array<Record<string,{user:User;session:Session}>>=[{},{}];
    await t.test('independent account creation and first-password gate for all seven assignable roles',async()=>{
      for(let dealer=0;dealer<2;dealer++){
        const admin=store.createSession(bootstrap[dealer].id);
        for(const role of roles){
          const email=`${role}-${dealer}@example.test`,password=`Initial-${randomUUID()}`;
          const response=await request(admin,'/members',{email,password,confirmation:password,role,scope:role==='owner'?'workspace':'locations',locationId:shops[dealer][0].id});
          assert.equal(response.status,303,`${dealer}/${role} creation`);
          const user=store.credential(email)!;assert.ok(user.mustChangePassword);
          const session=store.createSession(user.id);
          assert.equal((await request(session,'/')).headers.get('location'),'/password');
          const replacement=`Changed-${randomUUID()}`;
          assert.equal((await request(session,'/password',{password:replacement,confirmation:replacement+'mismatch'})).status,422);
          assert.ok(store.credential(email)!.mustChangePassword);
          assert.equal((await request(session,'/password',{password:replacement,confirmation:replacement})).status,303);
          assert.equal(Boolean(store.credential(email)!.mustChangePassword),false);
          roster[dealer][role]={user:store.user(user.id)!,session};
        }
      }
      const before=store.memberships.memberships(roster[0].clerk.user.id).length;
      const duplicate=await request(roster[1].owner.session,'/members',{email:roster[0].clerk.user.email,password:'Duplicate-check-123',confirmation:'Duplicate-check-123',role:'clerk',scope:'workspace'});
      assert.equal(duplicate.status,422);assert.match(await duplicate.text(),/already belongs/);
      assert.equal(store.memberships.memberships(roster[0].clerk.user.id).length,before);
      assert.equal((await fetch(base+'/join/unused',{redirect:'manual'})).status,404);
    });
    const records:Array<Array<{orderId:string;deviceId:string}>>=[[],[]];
    await t.test('orders from four simulated MQTT devices survive reconnect replay without duplicate revenue',async()=>{
      for(let dealer=0;dealer<2;dealer++)for(let shop=0;shop<2;shop++){
        const owner=bootstrap[dealer],device=store.devices.register(owner,{name:`Booth ${dealer}/${shop}`,serial:`PILOT-${dealer}-${shop}`,model:'Mini',locationId:shops[dealer][shop].id});
        const secret=store.devices.issueCredential(owner,device.id);
        const options={username:device.id,clientId:device.id,password:secret,protocolVersion:4 as const,keepalive:10,clean:true,reconnectPeriod:0,connectTimeout:3000};
        let client=await open(options);
        const topic=`v1/${owner.workspaceId}/devices/${device.id}/events`;
        await publish(client,topic,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-pilot',config:'1'});
        const event={v:1,id:randomUUID(),type:'order',orderId:randomUUID(),transactionId:randomUUID(),amountMinor:2500,currency:'CNY',paidAt:Date.now(),photoCount:2,photos:[]};
        await publish(client,topic,event);
        if(dealer===0&&shop===0){await client.endAsync(true);client=await open(options);await publish(client,topic,event);}
        records[dealer].push({orderId:event.orderId,deviceId:device.id});
      }
      for(const owner of bootstrap){assert.equal(store.orders.list(owner.workspaceId,{source:'simulation'}).total,2);assert.equal(store.orders.list(owner.workspaceId,{source:'device'}).total,0);}
    });
    await t.test('literal role matrix, cross-location direct URLs, foreign dealer URLs and legacy access',async()=>{
      for(let dealer=0;dealer<2;dealer++)for(const role of roles){
        const {session}=roster[dealer][role];
        for(let page=0;page<pages.length;page++)assert.equal((await request(session,pages[page])).status,matrix[role][page],`${dealer}/${role} ${pages[page]}`);
        const readOrders=matrix[role][1]===200;
        assert.equal((await request(session,`/orders/operations/${records[1-dealer][0].orderId}`)).status,readOrders?404:403,`${role} foreign order`);
        assert.equal((await request(session,`/orders/operations/${records[dealer][1].orderId}`)).status,role==='owner'?200:readOrders?404:403,`${role} hidden shop order`);
      }
      const legacy=store.createUser({email:'preserved-reader@example.test',passwordHash:'disabled',workspaceId:bootstrap[0].workspaceId,role:'viewer'});
      const session=store.createSession(legacy.id);
      assert.equal(store.memberships.grants(legacy.id,legacy.workspaceId)[0].role,'legacy_viewer');
      assert.equal((await request(session,`/orders/operations/${records[0][1].orderId}`)).status,200);
      assert.equal((await request(session,'/settlements')).status,403);
    });
    await t.test('explicit platform authority does not grant financial access and revokes on the next request',async()=>{
      const viewer=roster[0].viewer;
      assert.equal((await request(roster[0].owner.session,'/platform')).status,403);
      store.platform.provision(bootstrap[0].id,'platform_admin');
      store.platform.provision(viewer.user.id,'platform_admin');
      assert.equal((await request(viewer.session,'/platform')).status,200);
      assert.equal((await request(viewer.session,'/settlements')).status,403);
      assert.equal((await request(viewer.session,`/orders/operations/${records[1][0].orderId}`)).status,403);
      const platform=store.createSession(bootstrap[0].id);
      assert.equal((await request(platform,`/platform/roles/${viewer.user.id}`,{operation:'disable'})).status,303);
      assert.equal((await request(viewer.session,'/platform')).status,403);
    });
    const selected=records[0][0],orderPath=`/orders/operations/${selected.orderId}`;
    let refundId='',billId='';
    await t.test('refund approval separation, scoped supplemental grant and exact simulated settlement',async()=>{
      const {owner,manager,finance,refund_approver:approver}=roster[0];
      const day=(at:number)=>new Date(at+8*3600000).toISOString().slice(0,10);
      const period={source:'simulation',currency:'CNY',from:day(Date.now()-86400000),to:day(Date.now()+86400000)};
      const reconcile=()=>store.settlements.reconciliation(owner.user.workspaceId,period,store.scope(finance.user,'settlement.read'));
      assert.deepEqual(reconcile().rows.map(row=>[row.type,row.orderId]),[['unconfirmed_payment',selected.orderId]]);
      const exceptions=await request(finance.session,'/settlements?'+new URLSearchParams({...period,view:'reconciliation'}));
      assert.equal(exceptions.status,200);const exceptionsHtml=await exceptions.text();
      assert.ok(exceptionsHtml.includes(selected.orderId));assert.ok(!exceptionsHtml.includes(records[0][1].orderId));assert.ok(!exceptionsHtml.includes(records[1][0].orderId));
      assert.equal((await request(owner.session,orderPath+'/simulate-payment',{requestKey:'pilot-payment',_csrf:'invalid'})).status,403);
      assert.equal((await request(manager.session,orderPath+'/simulate-payment',{requestKey:'pilot-payment'})).status,404);
      store.workflows.simulatePayment(manager.user,selected.orderId,{requestKey:'pilot-payment'});
      assert.equal((await request(manager.session,orderPath+'/simulate-payment',{requestKey:'pilot-payment'})).status,404);
      store.workflows.simulatePayment(manager.user,selected.orderId,{requestKey:'pilot-payment'});
      assert.equal((await request(owner.session,orderPath+'/request-refund',{requestKey:'pilot-refund',amountMinor:'1000',reason:'Pilot missing print'})).status,303);
      refundId=store.workflows.summary(owner.user.workspaceId,selected.orderId).refunds[0].id;
      assert.equal((await request(owner.session,orderPath+'/approve',{refundId,reason:'Self approval'})).status,409);
      assert.equal((await request(finance.session,orderPath+'/approve',{refundId,reason:'No approval grant'})).status,403);
      // Refund approver is supplemental: order-reading permission is granted explicitly.
      assert.equal((await request(owner.session,`/members/${approver.user.id}`,{operation:'add-grant',role:'finance',scope:'locations',locationId:shops[0][0].id})).status,303);
      assert.equal((await request(approver.session,`/orders/operations/${records[0][1].orderId}`)).status,404);
      assert.equal((await request(approver.session,orderPath+'/approve',{refundId,reason:'Independent pilot review'})).status,303);
      assert.equal((await request(manager.session,orderPath+'/simulate-refund',{refundId,result:'success'})).status,404);
      store.workflows.processSimulatedRefund(manager.user,refundId,'success');
      const summary=store.workflows.summary(owner.user.workspaceId,selected.orderId);
      assert.equal(summary.confirmedAmountMinor,2500);assert.equal(summary.refunds[0].status,'succeeded');assert.equal(summary.refunds.length,1);
      assert.deepEqual(reconcile().rows.map(row=>row.type),['missing_rule']);
      const locationId=shops[0][0].id;
      assert.equal((await request(finance.session,'/settlements/rules',{locationId,currency:'CNY',effectiveAt:String(Date.now()-86400000),feeBps:'100',fixedFeeMinor:'0',platformBps:'0'})).status,303);
      assert.equal((await request(finance.session,'/settlements/sync',{locationId})).status,303);
      assert.equal((await request(finance.session,'/settlements/sync',{locationId})).status,303);
      assert.deepEqual(reconcile().rows,[]);
      assert.deepEqual(store.settlements.reconciliation(owner.user.workspaceId,period,null).rows.map(row=>[row.type,row.orderId]),[['unconfirmed_payment',records[0][1].orderId]]);
      const created=await request(finance.session,'/settlements/bills',{requestKey:'pilot-bill',locationId,currency:'CNY',source:'simulation',from:day(Date.now()-86400000),to:day(Date.now()+86400000)});
      assert.equal(created.status,303);billId=new URL(created.headers.get('location')!,'http://localhost').pathname.split('/').pop()!;
      const bill=store.settlements.bill(owner.user.workspaceId,billId,null);
      assert.equal(bill.entries.length,2);assert.equal(bill.totals.grossMinor,2500);assert.equal(bill.totals.refundMinor,1000);assert.equal(bill.totals.feesMinor,25);assert.equal(bill.totals.dueMinor,1475);
      assert.equal((await request(roster[1].finance.session,`/settlements/${billId}`)).status,404);
      assert.equal((await request(roster[0].manager.session,`/settlements/${billId}/review`,{})).status,403);
      assert.equal((await request(finance.session,`/settlements/${billId}/review`,{})).status,409);
      for(const action of ['review','payable'])assert.equal((await request(owner.session,`/settlements/${billId}/${action}`,{})).status,303);
      assert.equal((await request(finance.session,`/settlements/${billId}/payment`,{requestKey:'pilot-receipt',reference:'SIM-PILOT-ONLY',reason:'Simulation receipt',amountMinor:'1475',currency:'CNY',receivedAt:String(Date.now())})).status,303);
      assert.equal(store.settlements.bill(owner.user.workspaceId,billId,null).totals.pendingMinor,1475);
      assert.equal((await request(owner.session,`/settlements/${billId}/verify`,{receiptRequestKey:'pilot-receipt',reason:'Independent receipt review'})).status,303);
      const settled=store.settlements.bill(owner.user.workspaceId,billId,null);
      assert.equal(settled.status,'simulated_paid');assert.equal(settled.totals.paidMinor,0);assert.equal(settled.totals.simulatedPaidMinor,1475);
      const exportResponse=await request(finance.session,`/settlements/${billId}/export.csv`);assert.equal(exportResponse.status,200);assert.match(await exportResponse.text(),/SIM-PILOT-ONLY/);
    });
    await t.test('revoked authority and completed finance facts survive verified backup and restore',async()=>{
      const {owner,finance}=roster[0];
      assert.equal((await request(owner.session,`/members/${finance.user.id}/disable`,{confirm:'disable'})).status,303);
      const denied=await request(finance.session,`/settlements/${billId}`);assert.ok([303,403].includes(denied.status));
      await backupDatabase(database,join(directory,'backup'));await restoreDatabase(join(directory,'backup'),join(directory,'restored.sqlite'));
      const restored=new PlatformStore(join(directory,'restored.sqlite'));
      try {
        assert.equal(restored.workflows.summary(owner.user.workspaceId,selected.orderId).refunds.find(row=>row.id===refundId)!.status,'succeeded');
        const bill=restored.settlements.bill(owner.user.workspaceId,billId,null);assert.equal(bill.status,'simulated_paid');assert.equal(bill.totals.simulatedPaidMinor,1475);assert.equal(bill.totals.paidMinor,0);
        assert.deepEqual(restored.memberships.grants(finance.user.id,finance.user.workspaceId),[]);
        assert.equal(restored.can(finance.user,'settlement.read',shops[0][0].id),false);
        for(const rosterItem of roster)for(const role of roles)assert.ok(restored.user(rosterItem[role].user.id));
      }finally{restored.close();}
    });
  }finally{
    await Promise.allSettled(clients.map(client=>client.endAsync(true)));
    try{await runtimeHandle?.close();}
    finally{
      try{if(serverHandle?.listening)await new Promise<void>(resolve=>serverHandle!.close(()=>resolve()));}
      finally{try{storeHandle?.close();}finally{await rm(directory,{recursive:true,force:true});}}
    }
  }
});
