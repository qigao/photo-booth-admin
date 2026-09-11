import type { Express, Request, Response, NextFunction } from 'express';
import { currentUser } from './auth.js';
import { requirePermission } from './access.js';
import { RegistryError } from './devices/types.js';
import type { PlatformStore } from './store.js';

export function installOperationsRoutes(app:Express,store:PlatformStore):void {
  const shanghaiDate=(value:unknown)=>typeof value==='string'&&/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(value)?Date.parse(value+':00+08:00'):NaN;
  const errors=(error:unknown,res:Response,next:NextFunction)=>{if(error instanceof RegistryError)res.status(error.status).send(error.message);else next(error);};
  const render=(req:Request,res:Response)=>{
    const actor=currentUser(res),scope=store.scope(actor,'ticket.read');
    const alertId=req.query.id;if(alertId!==undefined&&typeof alertId!=='string')throw new RegistryError(422,'Invalid alert reference');
    const selected=req.params.id?store.operations.ticket(actor.workspaceId,String(req.params.id),scope):null;
    if(req.params.id&&!selected)throw new RegistryError(404,'Ticket not found');
    res.render('operations/page',{selected,filters:req.query,
      alerts:store.operations.alerts(actor.workspaceId,req.query,scope),tickets:store.operations.tickets(actor.workspaceId,alertId?{...req.query,id:undefined,alertId}:req.query,scope),
      settings:store.operations.settings(actor.workspaceId,scope),
      devices:store.devices.list(actor.workspaceId,{},scope),locations:store.devices.locations(actor.workspaceId,scope),
      assignees:selected&&store.can(actor,'ticket.assign',selected.locationId)?store.operations.eligibleAssignees(actor,selected.id):[],
    });
  };
  app.get(['/operations','/operations/tickets/:id'],requirePermission(store,'ticket.read'),(req,res,next)=>{try{render(req,res);}catch(error){errors(error,res,next);}});
  app.get('/operations/attachments/:id',requirePermission(store,'ticket.read'),(req,res,next)=>{
    try{const actor=currentUser(res),file=store.operations.attachment(actor.workspaceId,String(req.params.id),store.scope(actor,'ticket.read'));
      if(!file)throw new RegistryError(404,'Attachment not found');
      store.recordAudit(actor,'ticket.attachment.read',file.id,'succeeded');
      res.set('Cache-Control','private, no-store').set('X-Content-Type-Options','nosniff').attachment(file.name).type('application/octet-stream').send(Buffer.from(file.body));
    }catch(error){errors(error,res,next);}
  });
  app.post('/operations/tickets',requirePermission(store,'ticket.create'),(req,res,next)=>{try{const ticket=store.operations.createTicket(currentUser(res),req.body);res.redirect(303,`/operations/tickets/${encodeURIComponent(ticket.id)}`);}catch(error){errors(error,res,next);}});
  app.post('/operations/tickets/:id/assign',requirePermission(store,'ticket.assign'),(req,res,next)=>{try{store.operations.assign(currentUser(res),String(req.params.id),req.body.userId,req.body.reason);res.redirect(303,`/operations/tickets/${encodeURIComponent(String(req.params.id))}`);}catch(error){errors(error,res,next);}});
  app.post('/operations/tickets/:id/:action',requirePermission(store,'ticket.update'),(req,res,next)=>{
    try{const actor=currentUser(res),id=String(req.params.id);if(!store.operations.ticket(actor.workspaceId,id,store.scope(actor,'ticket.update')))throw new RegistryError(404,'Ticket not found');
      switch(req.params.action){
        case 'status':store.operations.transition(actor,id,req.body.status,req.body.reason);break;
        case 'notes':store.operations.addNote(actor,id,req.body.text);break;
        case 'attachments':{
          const body=req.body.body;
          if(typeof body!=='string'||body.length>2_796_204||!body.length||! /^[A-Za-z0-9+/]*={0,2}$/.test(body))throw new RegistryError(422,'Choose a PNG, JPEG or PDF file up to 2 MiB');
          const bytes=Buffer.from(body,'base64');if(bytes.toString('base64')!==body)throw new RegistryError(422,'Invalid attachment encoding');
          store.operations.addAttachment(actor,id,{name:req.body.name,body:bytes});break;
        }
        default:throw new RegistryError(404,'Ticket action not found');
      }res.redirect(303,`/operations/tickets/${encodeURIComponent(id)}`);
    }catch(error){errors(error,res,next);}
  });
  app.post('/operations/alerts/:id/:action',requirePermission(store,'ticket.update'),(req,res,next)=>{try{
    const actor=currentUser(res),id=String(req.params.id);
    if(req.params.action==='acknowledge')store.operations.acknowledge(actor,id);
    else if(req.params.action==='silence')store.operations.silence(actor,id,shanghaiDate(req.body.until),req.body.reason);
    else throw new RegistryError(404,'Alert action not found');res.redirect(303,'/operations');
  }catch(error){errors(error,res,next);}});
  app.post('/operations/settings',requirePermission(store,'ticket.update'),(req,res,next)=>{try{store.operations.configure(currentUser(res),{...req.body,delayMs:Number(req.body.delayMs),recoveryMs:Number(req.body.recoveryMs),escalateMs:Number(req.body.escalateMs),repeatMs:Number(req.body.repeatMs),silenceUntil:req.body.silenceUntil?shanghaiDate(req.body.silenceUntil):0});res.redirect(303,'/operations');}catch(error){errors(error,res,next);}});
  app.post('/operations/notifications/:id/read',requirePermission(store,'ticket.read'),(req,res,next)=>{try{store.operations.readNotification(currentUser(res),String(req.params.id));res.redirect(303,'/operations');}catch(error){errors(error,res,next);}});
}
