import { randomUUID, createHash } from 'node:crypto';
import { connectAsync } from 'mqtt';
import { PlatformStore } from './store.js';
import { databaseFile } from './paths.js';
const url=new URL(process.env.FRAME_MQTT_URL||'ws://127.0.0.1:3000/mqtt');
if (!['ws:','wss:'].includes(url.protocol) || url.username || url.password || (url.protocol==='ws:' && !['127.0.0.1','localhost','[::1]'].includes(url.hostname))) throw new Error('Use WSS, or local loopback WS');
const store=new PlatformStore(databaseFile());
try {
 const actor=store.credential(process.argv[2]||'');if(!actor || actor.role!=='admin') throw new Error('Provide an existing administrator email');
 const location=store.devices.locations(actor.workspaceId).find(l=>l.name==='Orders demo') ?? store.devices.addLocation(actor,{name:'Orders demo',address:'Synthetic orders, not a physical venue'});
 const serial=`ORDER-DEMO-${actor.workspaceId}`.toUpperCase();
 const device=store.devices.list(actor.workspaceId).find(d=>d.serial===serial) ?? store.devices.register(actor,{name:'Demo · MQTT orders',serial,model:'Mini',locationId:location.id});
 const credential=store.devices.issueCredential(actor,device.id);
 const client=await connectAsync(url.toString(),{username:device.id,clientId:device.id,password:credential,protocolVersion:4,keepalive:10,clean:true,reconnectPeriod:0,connectTimeout:10000});
 try {
  const topic=`v1/${actor.workspaceId}/devices/${device.id}/events`;
  const publish=(event:object)=>client.publishAsync(topic,JSON.stringify(event),{qos:1});
  await publish({v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-orders-1',config:'1'});
  for(let i=0;i<3;i++) {
   const h=createHash('sha256').update(`${device.id}:order:${i}`).digest('hex');
   const orderId=`${h.slice(0,8)}-${h.slice(8,12)}-4${h.slice(13,16)}-a${h.slice(17,20)}-${h.slice(20,32)}`;
   try {store.orders.get(actor.workspaceId,orderId);continue;} catch(error) {if(!(error instanceof Error) || error.message!=='Order not found') throw error;}
   const event={v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:1800+i*700,currency:'CNY',paidAt:Date.now()-60000*(i+1),photoCount:2,photos:[] as string[]};
   await publish(event);
   await publish({...event,id:randomUUID(),photos:[1,2].map(n=>`${actor.workspaceId}/${device.id}/${orderId}/demo-${n}.svg`)});
  }
  console.log('MQTT demo orders ready at /bookings?source=simulation. Photo references require demo objects in S3.');
 }finally{await client.endAsync(true);}
}finally{store.close();}
