import type {DatabaseSync,SQLInputValue} from 'node:sqlite';
import type {AuditEntry} from './types.js';
import {RegistryError} from './devices/types.js';
const fail=(field:string):never=>{throw new RegistryError(422,'Invalid audit '+field);};
const text=(v:unknown,field:string)=>v===undefined?'':typeof v==='string'&&v.length<=500?v:fail(field);
const integer=(v:unknown,field:string,min:number)=>{const n=typeof v==='number'?v:typeof v==='string'&&/^\d+$/.test(v)?Number(v):NaN;return Number.isSafeInteger(n)&&n>=min?n:fail(field);};
const date=(value:string)=>{if(!/^\d{4}-\d{2}-\d{2}$/.test(value))fail('date');const at=Date.parse(value+'T00:00:00+08:00');if(!Number.isFinite(at)||new Date(at+28800000).toISOString().slice(0,10)!==value)fail('date');return at;};
export function queryAudit(db:DatabaseSync,workspaceId:string,input:Record<string,unknown>,limit=100){
 if(!Number.isSafeInteger(limit)||limit<1||limit>5001)fail('limit');
 const filters={actorId:text(input.actorId,'actor'),action:text(input.action,'action'),target:text(input.target,'target'),outcome:text(input.outcome,'outcome'),from:text(input.from,'date'),to:text(input.to,'date'),throughId:input.throughId===undefined||input.throughId===''?Number(db.prepare('SELECT COALESCE(MAX(id),0) id FROM audit WHERE workspace_id=?').get(workspaceId)!.id):integer(input.throughId,'snapshot',0)};
 const page=integer(input.page??1,'page',1),where=['workspace_id=?','id<=?'],args:SQLInputValue[]=[workspaceId,filters.throughId];
 for(const [key,column] of [['actorId','actor_id'],['action','action'],['target','target'],['outcome','outcome']] as const)if(filters[key]){where.push(column+'=?');args.push(filters[key]);}
 const from=filters.from?date(filters.from):null,to=filters.to?date(filters.to)+86400000:null;
 if(from!==null&&to!==null&&from>=to)fail('date range');
 if(from!==null){where.push('created_at>=?');args.push(from);}if(to!==null){where.push('created_at<?');args.push(to);}
 const clause=where.join(' AND '),total=Number(db.prepare('SELECT COUNT(*) total FROM audit WHERE '+clause).get(...args)!.total),pages=Math.max(1,Math.ceil(total/limit));
 if(page>pages)fail('page');
 const rows=db.prepare('SELECT id,actor_id AS actorId,action,target,outcome,created_at AS createdAt FROM audit WHERE '+clause+' ORDER BY id DESC LIMIT ? OFFSET ?').all(...args,limit,(page-1)*limit) as unknown as AuditEntry[];
 return {filters,rows,total,page,pages};
}
