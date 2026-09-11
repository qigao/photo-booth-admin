import type { Express, Request, Response, NextFunction } from 'express';
import {randomUUID} from 'node:crypto';
import { currentUser } from './auth.js';
import { requirePermission } from './access.js';
import { RegistryError } from './devices/types.js';
import type { PlatformStore } from './store.js';
import { supplyHistoryActions, supplyHistoryRange, type SupplyWorkspaceQuery, type SupplyView } from './supplies.js';

function source(value: unknown): 'device' | 'simulation' {
  if (value !== 'device' && value !== 'simulation') throw new RegistryError(422, 'Choose physical or simulated supplies');
  return value;
}
function text(value: unknown, label: string): string {
  if (typeof value !== 'string' || !value.trim()) throw new RegistryError(422, `${label} is required`);
  return value.trim();
}
function optionalText(value: unknown, label: string): string | undefined {
  return value === undefined || value === '' ? undefined : text(value, label);
}
function number(value: unknown, label: string): number {
  const raw = text(value, label);
  if (!/^-?\d+(?:\.\d+)?$/.test(raw) || !Number.isFinite(Number(raw))) throw new RegistryError(422, `${label} must be a number`);
  return Number(raw);
}
function failure(error: unknown, res: Response, next: NextFunction): void {
  if (!(error instanceof RegistryError)) { next(error); return; }
  // Error strings can include user-supplied model names and reasons. Never send them as HTML.
  res.status(error.status).type('text/plain').send(error.message);
}

export function installSuppliesRoutes(app: Express, store: PlatformStore): void {
  const keys=['source','view','locationId','model','q','status','historyAction','page','pageSize','detailPage','listView','stockLocation','stockModel','from','to'] as const;
  type Filters=Record<typeof keys[number],string>;
  function filters(req:Request):Filters {
    if(Object.entries(req.query).some(([key,value])=>!keys.includes(key as typeof keys[number])||typeof value!=='string'))throw new RegistryError(422,'Invalid supplies query');
    const value={source:'device',view:'devices',locationId:'',model:'',q:'',status:'all',historyAction:'',page:'1',pageSize:'25',detailPage:'1',listView:'devices',stockLocation:'',stockModel:'',from:'',to:'',...req.query} as Filters;
    if(req.method==='POST'){
      if(!req.body||Object.values(req.body).some(item=>typeof item!=='string'))throw new RegistryError(422,'Invalid supplies form');
      const chosen=source(req.body.source);if(req.query.source!==undefined&&value.source!==chosen)throw new RegistryError(422,'Supply source changed');value.source=chosen;
    }
    source(value.source);
    if(!['devices','stock','history','models'].includes(value.view)||!['devices','stock','history','models'].includes(value.listView)||!['all','low','uncertain','unknown','healthy'].includes(value.status)||(value.historyAction!==''&&!supplyHistoryActions.includes(value.historyAction as typeof supplyHistoryActions[number])))throw new RegistryError(422,'Invalid supplies filters');
    for(const key of ['page','detailPage','pageSize'] as const)if(!/^[1-9][0-9]*$/.test(value[key])||!Number.isSafeInteger(Number(value[key])))throw new RegistryError(422,'Invalid supplies page');
    if(!['10','25','50'].includes(value.pageSize))throw new RegistryError(422,'Invalid page size');
    for(const key of ['locationId','model','q','stockLocation','stockModel'] as const){if(value[key].length>(key==='q'?200:256)||/[\x00-\x1f]/.test(value[key]))throw new RegistryError(422,'Invalid supplies filter');value[key]=value[key].trim();}
    if(Boolean(value.stockLocation)!==Boolean(value.stockModel))throw new RegistryError(422,'Choose stock location and model');
    if(req.params.id&&!['devices','history'].includes(value.view))throw new RegistryError(422,'Invalid device supplies view');
    supplyHistoryRange(value.from,value.to);
    return value;
  }
  const projection=(value:Filters):SupplyWorkspaceQuery=>({...value,source:value.source as 'device'|'simulation',view:value.view as SupplyView,status:value.status as SupplyWorkspaceQuery['status'],page:Number(value.page),pageSize:Number(value.pageSize),detailPage:Number(value.detailPage)});
  function read(req:Request,res:Response,value=filters(req),clamp=false,prepareStock=false) {
    const actor=currentUser(res),scope=store.scope(actor,'supplies.read');
    if(req.params.id&&!store.devices.get(actor.workspaceId,String(req.params.id),scope))throw new RegistryError(404,'Device not found');
    const workspace=store.supplies.workspace(actor,projection(value),scope,req.params.id?String(req.params.id):undefined,clamp),selected=workspace.selected;
    const active=selected?workspace.history:workspace[value.view==='stock'?'inventory':value.view==='models'?'profiles':value.view as 'devices'|'history'];
    if(clamp){
      if(selected){value.detailPage=String(workspace.history.page);const origin=store.supplies.workspace(actor,{...projection(value),view:value.listView as SupplyView},scope,undefined,true);value.page=String(origin[value.listView==='stock'?'inventory':value.listView==='models'?'profiles':value.listView as 'devices'|'history'].page);}
      else value.page=String(active.page);
    }
    const base=selected?`/devices/${encodeURIComponent(selected.deviceId)}/supplies`:'/supplies';
    const contextUrl=(path=base,changes:Partial<Filters>={})=>{
      const query={...value,...changes};const params=new URLSearchParams();
      for(const key of keys)if(query[key]!==undefined&&query[key]!=='')params.set(key,query[key]);
      return path+'?'+params;
    };
    const manualState=(action:'stock'|'replace'|'inspect',input:Record<string,unknown>)=>store.supplies.manualState(actor,action,input);
    const stockTarget=prepareStock&&value.stockLocation&&value.stockModel?{locationId:value.stockLocation,model:value.stockModel,expectedState:manualState('stock',{source:value.source,locationId:value.stockLocation,model:value.stockModel})}:null;
    return {filters:value,selected,workspace,models:workspace.models,configModels:workspace.configModels,historyActions:supplyHistoryActions,stockTarget,contextUrl,manualState,newKey:randomUUID,locations:store.devices.locations(actor.workspaceId,scope),listUrl:contextUrl('/supplies',{view:selected?value.listView:value.view,detailPage:'1',stockLocation:'',stockModel:''}),deviceHref:(id:string)=>contextUrl(`/devices/${encodeURIComponent(id)}/supplies`,{view:'devices',listView:selected?value.listView:value.view,detailPage:'1',stockLocation:'',stockModel:''})};
  }
  function preflight(req:Request,res:Response,manual=false) {
    const value=filters(req);
    const retry=manual&&store.supplies.hasManualOperation(currentUser(res).workspaceId,req.body.requestKey);
    read(req,res,value,retry);
  }
  function redirect(req:Request,res:Response,path:string) {
    const value=filters(req);value.stockLocation='';value.stockModel='';
    const state=read(req,res,value,true);res.redirect(303,state.contextUrl(path));
  }
  app.get(['/supplies', '/devices/:id/supplies'], requirePermission(store, 'supplies.read'), (req, res, next) => {
    try {
      res.set('Cache-Control', 'private, no-store');
      res.render('supplies/page',read(req,res,filters(req),false,true));
    } catch (error) { failure(error, res, next); }
  });

  app.post('/supplies/profiles', requirePermission(store, 'supplies.manage', 'workspace'), (req, res, next) => {
    try {
      preflight(req,res);
      const chosenSource = source(req.body.source);
      store.supplies.configure(currentUser(res), {
        model: text(req.body.model, 'Model'), source: chosenSource,
        paperCapacity: number(req.body.paperCapacity, 'Paper capacity'), ribbonCapacity: number(req.body.ribbonCapacity, 'Ribbon capacity'),
        paperPerCopy: number(req.body.paperPerCopy, 'Paper per copy'), ribbonPerCopy: number(req.body.ribbonPerCopy, 'Ribbon per copy'),
        lowThresholdPercent: number(req.body.lowThresholdPercent, 'Low threshold'),
      });
      redirect(req,res,'/supplies');
    } catch (error) { failure(error, res, next); }
  });
  app.post('/supplies/stock', requirePermission(store, 'supplies.manage'), (req, res, next) => {
    try {
      preflight(req,res,true);
      const chosenSource = source(req.body.source);
      store.supplies.applyManual(currentUser(res),'stock', { requestKey:req.body.requestKey,expectedState:req.body.expectedState,locationId: text(req.body.locationId, 'Location'), model: text(req.body.model, 'Model'), source: chosenSource, paperDelta: number(req.body.paperDelta, 'Paper change'), ribbonDelta: number(req.body.ribbonDelta, 'Ribbon change'), reason: text(req.body.reason, 'Reason') });
      redirect(req,res,'/supplies');
    } catch (error) { failure(error, res, next); }
  });
  const update = (action: 'replace' | 'inspect') => (req: Request, res: Response, next: NextFunction): void => {
    try {
      preflight(req,res,true);
      const chosenSource = source(req.body.source), deviceId = String(req.params.id);
      const input = { deviceId, source: chosenSource, paper: number(req.body.paper, 'Paper sheets'), ribbon: number(req.body.ribbon, 'Ribbon print cycles'), reason: text(req.body.reason, 'Reason') };
      store.supplies.applyManual(currentUser(res),action,{...input,requestKey:req.body.requestKey,expectedState:req.body.expectedState});
      redirect(req,res,`/devices/${encodeURIComponent(deviceId)}/supplies`);
    } catch (error) { failure(error, res, next); }
  };
  app.post('/devices/:id/supplies/replace', requirePermission(store, 'supplies.manage'), update('replace'));
  app.post('/devices/:id/supplies/inspect', requirePermission(store, 'supplies.manage'), update('inspect'));
}
