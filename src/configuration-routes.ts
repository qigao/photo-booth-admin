import type { Express, Response, NextFunction } from 'express';
import { currentUser } from './auth.js';
import { requirePermission } from './access.js';
import { RegistryError } from './devices/types.js';
import { parseConfiguration } from './configuration.js';
import type { PlatformStore } from './store.js';

function text(value: unknown, label: string, optional = false): string {
  if (optional && (value === undefined || value === '')) return '';
  if (typeof value !== 'string' || !value.trim()) throw new RegistryError(422, `${label} is required`);
  return value.trim();
}
function integer(value: unknown, label: string): number {
  const raw = text(value, label);
  if (!/^\d+$/.test(raw) || !Number.isSafeInteger(Number(raw))) throw new RegistryError(422, `${label} must be an integer`);
  return Number(raw);
}
function source(value: unknown): 'device' | 'simulation' {
  if(value !== 'device' && value !== 'simulation') throw new RegistryError(422, 'Choose physical or simulated configuration');
  return value;
}
function time(value: unknown, label: string): number {
  const raw = text(value,label);
  if (raw === '24:00') return 1440;
  if (!/^([01]\d|2[0-3]):[0-5]\d$/.test(raw)) throw new RegistryError(422, `${label} must be HH:MM`);
  return Number(raw.slice(0,2))*60+Number(raw.slice(3));
}
function scalarFields(body: Record<string,unknown>): void {
  for (const value of Object.values(body)) if (typeof value !== 'string') throw new RegistryError(422, 'Duplicate or structured form fields are not allowed');
}
function failure(error: unknown, res: Response, next: NextFunction): void {
  if (!(error instanceof RegistryError)) { next(error); return; }
  res.status(error.status).type('text/plain').send(error.message);
}
export function installConfigurationRoutes(app: Express, store: PlatformStore): void {
  app.get('/configuration', requirePermission(store,'device.read'), (req,res,next)=>{
    try {
      const actor = currentUser(res), selectedSource = source(req.query.source ?? 'device');
      const draftId = text(req.query.draft,'Draft',true);
      const report = store.configuration.report(actor,store.scope(actor,'device.read'),selectedSource);
      const deviceId=text(req.query.deviceId,'Device',true);
      if(deviceId) {
        const selected=report.devices.find(d=>d.id===deviceId);if(!selected)throw new RegistryError(404,'Device not found');
        report.devices=[selected];report.deployments=report.deployments.filter(d=>d.deviceId===deviceId);
        report.drafts=report.drafts.filter(d=>d.locationId===null||d.locationId===selected.locationId);
      }
      if(draftId && !report.drafts.some(draft=>draft.id===draftId)) throw new RegistryError(404,'Draft not found');
      const preview = draftId ? store.configuration.preview(actor,draftId) : null;
      res.set('Cache-Control','private, no-store');
      res.render('configuration/page',{report,preview,deviceId,source:selectedSource,locations:store.devices.locations(actor.workspaceId,store.scope(actor,'device.read'))});
    } catch(error) { failure(error,res,next); }
  });
  app.post('/configuration/drafts', requirePermission(store,'configuration.publish'), (req,res,next)=>{
    try {
      scalarFields(req.body);
      const chosenSource=source(req.body.source), locationId=text(req.body.locationId,'Location',true)||null;
      if (!store.can(currentUser(res),'configuration.publish',locationId??undefined)) throw new RegistryError(403,'Configuration publish permission required');
      const packages=[];
      for(let i=0;i<8;i++) {
        const id=text(req.body[`package${i}Id`],`Package ${i+1} ID`,true);
        if(!id) {
          if(['Name','PriceMinor','Copies'].some(field=>text(req.body[`package${i}${field}`],field,true))) throw new RegistryError(422,'Enter a package ID for each package');
          continue;
        }
        packages.push({id,name:text(req.body[`package${i}Name`],'Package name'),priceMinor:integer(req.body[`package${i}PriceMinor`],'Price'),copies:integer(req.body[`package${i}Copies`],'Copies')});
      }
      const weeklyHours=Array.from({length:7},(_,i)=>{
        const closed=text(req.body[`day${i}Closed`],'Closed',true);
        if(closed && closed!=='true') throw new RegistryError(422,'Invalid closed day');
        return closed ? null : {start:time(req.body[`day${i}Start`],'Opening time'),end:time(req.body[`day${i}End`],'Closing time')};
      });
      if(req.body.printEnabled!=='true' && req.body.printEnabled!=='false') throw new RegistryError(422,'Choose printing enabled or disabled');
      if(req.body.inherit!==undefined && req.body.inherit!=='' && req.body.inherit!=='true') throw new RegistryError(422,'Invalid inheritance choice');
      const config=parseConfiguration({currency:text(req.body.currency,'Currency'),timezone:text(req.body.timezone,'Timezone'),packages,weeklyHours,captureCountdownSeconds:integer(req.body.countdownSeconds,'Countdown'),printEnabled:req.body.printEnabled==='true'});
      const id=text(req.body.id,'Draft ID',true);
      const draft=store.configuration.saveDraft(currentUser(res),{...(id?{id,revision:integer(req.body.revision,'Revision')}:{}),locationId,source:chosenSource,config,reason:text(req.body.reason,'Reason'),inherit:req.body.inherit==='true'});
      res.redirect(303,`/configuration?source=${chosenSource}&draft=${encodeURIComponent(draft.id)}`);
    }catch(error){failure(error,res,next);}
  });
  app.post('/configuration/drafts/:id/publish',requirePermission(store,'configuration.publish'),(req,res,next)=>{
    try {
      scalarFields(req.body);
      const result=store.configuration.publish(currentUser(res),String(req.params.id),integer(req.body.revision,'Revision'),text(req.body.expectedVersionId,'Expected version',true)||null);
      res.redirect(303,`/configuration?source=${result.version.source}`);
    }catch(error){failure(error,res,next);}
  });
  for(const action of ['retry','rollback'] as const) app.post(`/configuration/deployments/:id/${action}`,requirePermission(store,'configuration.publish'),(req,res,next)=>{
    try {
      scalarFields(req.body);
      const actor=currentUser(res), id=String(req.params.id);
      const deployment=action==='retry'?store.configuration.retry(actor,id):store.configuration.rollback(actor,id,text(req.body.targetVersionId,'Rollback target'));
      res.redirect(303,`/configuration?source=${deployment.source}`);
    }catch(error){failure(error,res,next);}
  });
}
