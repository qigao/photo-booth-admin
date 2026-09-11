import type { Express } from 'express';
import type { HealthMonitor } from './health.js';
import type { PlatformStore } from './store.js';

export function installPublicHealth(app:Express,health:HealthMonitor):void {
  app.get('/health/live',(_req,res)=>res.set('Cache-Control','no-store').json({status:'alive'}));
  app.get('/health/ready',async(_req,res)=>{
    try {const report=await health.sample();res.set('Cache-Control','no-store').status(report.coreReady?200:503).json({status:report.coreReady?'ready':'unavailable'});}
    catch {res.status(503).json({status:'unavailable'});}
  });
}
export function installPrivateHealth(app:Express,store:PlatformStore,health:HealthMonitor):void {
  app.get('/platform/health',async(req,res)=>{
    res.set('Cache-Control','no-store');
    const token=(req.headers.cookie??'').split(';').map(x=>x.trim()).find(x=>x.startsWith('frame_session='))?.slice(14)??'';
    const authorized=()=>{const user=store.session(token)?.user;return !!user&&!user.mustChangePassword&&store.platform.isAdmin(user.id);};
    try {
      if(!authorized()){res.status(403).json({error:'Platform administrator required'});return;}
      const report=await health.sample();
      if(!authorized()){res.status(403).json({error:'Platform administrator required'});return;}
      res.json(report);
    }catch{res.status(503).json({error:'Health diagnostics unavailable'});}
  });
}
