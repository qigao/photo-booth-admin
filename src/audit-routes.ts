import type {Express} from 'express';
import type {PlatformStore} from './store.js';
import {currentUser} from './auth.js';
import {requirePermission} from './access.js';
import {RegistryError} from './devices/types.js';
const cell=(value:unknown)=>{if(typeof value==='number')return String(value);const s=String(value??'');return '"'+((/^[=+@-]/.test(s.trimStart())||/^[\t\r\n]/.test(s))?"'"+s:s).replaceAll('"','""')+'"';};
export function installAuditRoutes(app:Express,store:PlatformStore){
 app.get('/audit',requirePermission(store,'audit.read','workspace'),(req,res,next)=>{
  try{res.set('Cache-Control','no-store').render('audit',{result:store.queryAudit(currentUser(res),req.query)});}catch(error){if(error instanceof RegistryError)res.status(error.status).send(error.message);else next(error);}
 });
 app.post('/audit/export.csv',requirePermission(store,'audit.read','workspace'),(req,res,next)=>{
  try{
   const actor=currentUser(res),result=store.queryAudit(actor,{...req.body,page:1},5001);
   if(result.total>5000)throw new RegistryError(422,'Export exceeds 5000 events. Narrow the audit filters before exporting.');
   const rows:unknown[][]=[['Event ID','Time UTC','Actor ID','Action','Target','Outcome'],...result.rows.map(e=>[e.id,new Date(e.createdAt).toISOString(),e.actorId,e.action,e.target,e.outcome])];
   store.recordAudit(actor,'audit.exported','through:'+result.filters.throughId,'rows:'+result.rows.length);
   res.set('Cache-Control','no-store').attachment('audit-history.csv').type('text/csv').send('\uFEFF'+rows.map(row=>row.map(cell).join(',')).join('\r\n'));
  }catch(error){if(error instanceof RegistryError)res.status(error.status).send(error.message);else next(error);}
 });
}
