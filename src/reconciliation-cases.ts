import { randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { User } from './types.js';
import type { Permission } from './permissions.js';
import { RegistryError } from './devices/types.js';

export interface CaseIdentity { workspaceId:string; locationId:string; orderId:string; source:string; currency:string; type:string }
export interface CaseEvidence { fingerprint:string; types:string[]; eventTimes:number[] }
export interface ReconciliationCase extends CaseIdentity {
 id:string; revision:number; status:'open'|'submitted'|'resolved'; ownerId?:string; createdAt:number; updatedAt:number;
 eventTimes:number[];
 submission?:{actorId:string;reference:string;reason:string;fingerprint:string};
 history:{action:string;actorId:string;at:number;reason:string;reference?:string;fingerprint:string}[];
}
const fail=(message:string,status=409):never=>{throw new RegistryError(status,message);};
const text=(value:unknown,name:string,max=500):string=>typeof value==='string'&&value.trim()&&value.length<=max?value.trim():fail(`Invalid ${name}`,422);
const parse=(row:Record<string,unknown>)=>JSON.parse(String(row.payload)) as ReconciliationCase;
export class ReconciliationCaseStore {
 constructor(private db:DatabaseSync,private authorize:(actor:User,p:Permission,locationId?:string)=>void,private audit:(actor:User,action:string,target:string,outcome:string)=>void,private inspect:(identity:CaseIdentity)=>CaseEvidence){}
 private transaction<T>(fn:()=>T):T{this.db.exec('BEGIN IMMEDIATE');try{const value=fn();this.db.exec('COMMIT');return value;}catch(error){this.db.exec('ROLLBACK');throw error;}}
 private raw(ws:string,id:string,scope:readonly string[]|null):ReconciliationCase{
  const s=scope===null?null:JSON.stringify(scope),row=this.db.prepare('SELECT payload FROM reconciliation_cases WHERE workspace_id=? AND id=? AND (? IS NULL OR location_id IN (SELECT value FROM json_each(?)))').get(ws,id,s,s);
  return row?parse(row):fail('Reconciliation case not found',404);
 }
 get(ws:string,id:string,scope:readonly string[]|null){const c=this.raw(ws,id,scope),e=this.inspect(c);return {...c,activeDifference:e.types.length>0,evidenceChanged:c.submission!==undefined&&c.submission.fingerprint!==e.fingerprint};}
 list(ws:string,scope:readonly string[]|null,filter:{locationId?:string;source?:string;currency?:string}={}){
  const s=scope===null?null:JSON.stringify(scope);
  return this.db.prepare('SELECT payload FROM reconciliation_cases WHERE workspace_id=? AND (? IS NULL OR location_id IN (SELECT value FROM json_each(?))) AND (? IS NULL OR location_id=?) AND (? IS NULL OR source=?) AND (? IS NULL OR currency=?) ORDER BY updated_at DESC,id').all(ws,s,s,filter.locationId||null,filter.locationId||null,filter.source||null,filter.source||null,filter.currency||null,filter.currency||null).map(parse);
 }
 open(actor:User,input:Record<string,unknown>):ReconciliationCase{return this.transaction(()=>{
  const identity:CaseIdentity={workspaceId:actor.workspaceId,locationId:text(input.locationId,'location',128),orderId:text(input.orderId,'order',128),source:text(input.source,'source',20),currency:text(input.currency,'currency',3),type:text(input.type,'difference',64)};
  this.authorize(actor,'settlement.review',identity.locationId);
  const evidence=this.inspect(identity);
  const existing=this.db.prepare('SELECT payload FROM reconciliation_cases WHERE workspace_id=? AND location_id=? AND order_id=? AND source=? AND currency=? AND type=?').get(identity.workspaceId,identity.locationId,identity.orderId,identity.source,identity.currency,identity.type);
  if(existing)return parse(existing);
  if(!evidence.types.includes(identity.type))fail('Difference is no longer present; refresh reconciliation');
  const now=Date.now(),c:ReconciliationCase={...identity,id:randomUUID(),revision:1,status:'open',createdAt:now,updatedAt:now,eventTimes:evidence.eventTimes,history:[{action:'opened',actorId:actor.id,at:now,reason:'Opened from live reconciliation',fingerprint:evidence.fingerprint}]};
  this.db.prepare('INSERT INTO reconciliation_cases(id,workspace_id,location_id,order_id,source,currency,type,updated_at,payload) VALUES (?,?,?,?,?,?,?,?,?)').run(c.id,c.workspaceId,c.locationId,c.orderId,c.source,c.currency,c.type,now,JSON.stringify(c));
  this.audit(actor,'settlement.case.opened',c.id,'succeeded');return c;
 });}
 change(actor:User,id:string,action:string,input:Record<string,unknown>):ReconciliationCase{return this.transaction(()=>{
  const c=this.raw(actor.workspaceId,id,null);this.authorize(actor,'settlement.review',c.locationId);
  if(!Number.isSafeInteger(input.revision)||input.revision!==c.revision)fail('Case changed; reopen it before acting');
  const evidence=this.inspect(c),now=Date.now();let reason=action==='claim'?'Claimed responsibility':text(input.reason,'reason'),reference:string|undefined;
  if(action==='claim'){
   if(c.status==='submitted')fail('Return the submitted resolution before changing ownership');
   if(c.status==='resolved'&&!evidence.types.length)fail('Resolved case has no new difference');
   c.ownerId=actor.id;c.status='open';delete c.submission;
  }else if(action==='note'){
   if(c.status!=='open')fail('Only open cases accept investigation notes');
  }else if(action==='submit'){
   if(c.status!=='open'||c.ownerId!==actor.id)fail('Only the owner of an open case can submit a resolution');
   if(evidence.types.length)fail('Correct the live evidence differences before submitting resolution');
   reference=text(input.reference,'evidence reference');c.submission={actorId:actor.id,reference,reason,fingerprint:evidence.fingerprint};c.status='submitted';
  }else if(action==='approve'||action==='return'){
   if(c.status!=='submitted'||!c.submission)fail('Case is not awaiting resolution review');
   if(c.submission!.actorId===actor.id)fail('Resolution submitter cannot review their own work');
   if(action==='approve'){
    if(evidence.types.length||evidence.fingerprint!==c.submission!.fingerprint)fail('Live evidence changed; return this resolution for investigation');
    c.status='resolved';
   }else{c.status='open';delete c.submission;}
  }else fail('Unknown case action',404);
  c.revision++;c.updatedAt=now;c.eventTimes=[...new Set([...c.eventTimes,...evidence.eventTimes])];
  c.history.push({action,actorId:actor.id,at:now,reason,reference,fingerprint:evidence.fingerprint});
  this.db.prepare('UPDATE reconciliation_cases SET updated_at=?,payload=? WHERE id=?').run(now,JSON.stringify(c),c.id);
  this.audit(actor,`settlement.case.${action}`,id,reason);return c;
 });}
}
