import { randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import { parseConfiguration } from '../../src/configuration.js';
const uuid=(v:unknown):v is string=>typeof v==='string'&&/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(v);

/** Durable firmware stand-in. No physical hardware or provider action occurs. */
export class SimulatorConfiguration {
 constructor(private readonly db:DatabaseSync,private readonly workspaceId:string,private readonly deviceId:string) {
  db.exec(`CREATE TABLE IF NOT EXISTS simulator_configuration(workspace_id TEXT NOT NULL,device_id TEXT NOT NULL,version TEXT NOT NULL,config TEXT NOT NULL,PRIMARY KEY(workspace_id,device_id)) STRICT;
   CREATE TABLE IF NOT EXISTS simulator_config_receipts(workspace_id TEXT NOT NULL,device_id TEXT NOT NULL,id TEXT NOT NULL,command TEXT NOT NULL,replies TEXT NOT NULL,PRIMARY KEY(workspace_id,device_id,id)) STRICT;`);
 }
 version():string {return String(this.db.prepare('SELECT version FROM simulator_configuration WHERE workspace_id=? AND device_id=?').get(this.workspaceId,this.deviceId)?.version??'1');}
 receive(value:unknown,mode:'success'|'failure'|'timeout'|'duplicate'='success',now=Date.now()):string[]|null {
  if(!value||typeof value!=='object'||Array.isArray(value))return null;
  const c=value as Record<string,unknown>;
  const keys=['v','id','type','deploymentId','versionId','expectedVersionId','expiresAt','config','rollback'];
  if(Object.keys(c).length!==keys.length||Object.keys(c).some(k=>!keys.includes(k))||c.v!==1||c.type!=='configuration.apply'||!uuid(c.id)||c.id!==c.deploymentId||!uuid(c.versionId)||!(c.expectedVersionId===null||(typeof c.expectedVersionId==='string'&&c.expectedVersionId.length>0&&c.expectedVersionId.length<=64))||typeof c.rollback!=='boolean'||!Number.isSafeInteger(c.expiresAt)||Number(c.expiresAt)<=now||Number(c.expiresAt)>now+86400000)return null;
  let config;try{config=parseConfiguration(c.config);}catch{return null;}
  const serialized=JSON.stringify({...c,config});
  if(Buffer.byteLength(serialized)>4096)return null;
  this.db.exec('BEGIN IMMEDIATE');
  try {
   const old=this.db.prepare('SELECT command,replies FROM simulator_config_receipts WHERE workspace_id=? AND device_id=? AND id=?').get(this.workspaceId,this.deviceId,c.id);
   if(old){this.db.exec('COMMIT');return old.command===serialized?JSON.parse(String(old.replies)) as string[]:null;}
   const event=(status:string,sequence:number,message:string)=>JSON.stringify({v:1,id:randomUUID(),type:'configuration',deploymentId:c.deploymentId,versionId:c.versionId,expectedVersionId:c.expectedVersionId,status,sequence,occurredAt:now,message});
   const replies=[event('acknowledged',0,'Simulated receipt; not applied')];
   if(mode!=='timeout'){
    const conflict=this.version()!==c.expectedVersionId;
    const failed=conflict||mode==='failure';
    if(!failed)this.db.prepare('INSERT INTO simulator_configuration(workspace_id,device_id,version,config) VALUES (?,?,?,?) ON CONFLICT(workspace_id,device_id) DO UPDATE SET version=excluded.version,config=excluded.config').run(this.workspaceId,this.deviceId,c.versionId,JSON.stringify(config));
    replies.push(event(failed?'failed':'applied',1,conflict?'Simulated version conflict':failed?'Simulated application failure':'Simulated configuration applied; no physical device updated'));
   }
   this.db.prepare('INSERT INTO simulator_config_receipts(workspace_id,device_id,id,command,replies) VALUES (?,?,?,?,?)').run(this.workspaceId,this.deviceId,c.id,serialized,JSON.stringify(replies));
   this.db.exec('COMMIT');return replies;
  }catch(error){this.db.exec('ROLLBACK');throw error;}
 }
}
