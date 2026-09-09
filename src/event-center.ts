import { createHash } from 'node:crypto';
import type { Express } from 'express';
import type { PlatformStore } from './store.js';
import type { User } from './types.js';
import { currentUser } from './auth.js';

export function eventSnapshot(store: PlatformStore, user: User) {
 const devices=store.devices.list(user.workspaceId,{},store.scope(user,'device.read'));
 const locations=store.devices.locations(user.workspaceId,store.scope(user,'location.read'));
 const traffic=store.telemetry.traffic(user.workspaceId).filter(entry=>{
  const device=store.devices.get(user.workspaceId,entry.deviceId);
  return device && store.can(user,'mqtt.read',device.locationId) && (!['order','payment','refund'].includes(entry.type)||store.can(user,'analytics.read',device.locationId));
 }).slice(0,100).map(({sequence,at,direction,type,deviceName,summary})=>({id:String(sequence),at,title:`${direction} · ${type} · ${deviceName}`,message:summary}));
 const notifications=store.operations.notifications(user,store.scope(user,'ticket.read')).slice(0,100).map(n=>({id:n.id,at:n.createdAt,title:`${n.deviceName} · ${n.kind}`,message:`${n.locationName} · ${n.status}`,unread:n.readAt===null}));
 const financialScope=store.scope(user,'analytics.read'),today=new Date(Date.now()+28800000).toISOString().slice(0,10);
 let income:number|null=null;
 if(financialScope===null||financialScope.length){try{income=store.analytics.report(user.workspaceId,{from:today,to:today,source:process.env.FRAME_DATA_SOURCE==='simulation'?'simulation':'device',currency:'CNY'},Date.now(),financialScope).revenueMinor;}catch{/* Keep live status available when the financial report exceeds its query bound. */}}
 const accessRevision=createHash('sha256').update(JSON.stringify(['device.read','location.read','mqtt.read','ticket.read','analytics.read'].map(permission=>store.scope(user,permission as import('./permissions.js').Permission)))).digest('hex');
 return {type:'events' as const,accessRevision,income,traffic,notifications,devices:devices.map(d=>({id:d.id,name:d.name,locationName:d.locationName,locationId:d.locationId,state:d.connectionState,health:d.health})),locations:locations.map(l=>({id:l.id,name:l.name,address:l.address,status:l.operatingStatus})),online:devices.filter(d=>d.connectionState==='online').length,total:devices.length};
}
export function installEventRoutes(app:Express,store:PlatformStore) {
 app.get('/events/panel/:kind',(req,res)=>{
  const kind=String(req.params.kind);
  const eventRequest=(req.get('X-Event-Request')??'').slice(0,100);res.set('X-Event-Request',eventRequest);res.locals.eventRequest=eventRequest;
  if(!['mqtt','notifications','devices','locations'].includes(kind)){res.sendStatus(404);return;}
  const user=currentUser(res),permission=kind==='mqtt'?'mqtt.read':kind==='notifications'?'ticket.read':kind==='devices'?'device.read':'location.read';
  const scope=store.scope(user,permission);
  if(scope!==null&&!scope.length){res.status(403).render('partials/event-content',{kind,items:[],denied:true});return;}
  const snapshot=eventSnapshot(store,user);
  const items=kind==='mqtt'?snapshot.traffic:kind==='notifications'?snapshot.notifications:kind==='devices'?snapshot.devices:snapshot.locations;
  res.set('Cache-Control','no-store').render('partials/event-content',{kind,items,denied:false});
 });
}
