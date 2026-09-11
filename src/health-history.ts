import { randomUUID } from 'node:crypto';
import { closeSync, fsyncSync, openSync, readFileSync, renameSync, statSync, unlinkSync, writeFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { COMPONENTS, type Component, type HealthSnapshot, type HealthStatus } from './health.js';

export interface PersistentHealthEvent {component:Component;from:HealthStatus|null;to:HealthStatus;at:number}
export interface HealthHistoryReport {persistence:'unknown'|'healthy'|'unavailable';persistedAt:number|null;events:PersistentHealthEvent[]}
const validStatus=(value:unknown):value is HealthStatus=>typeof value==='string'&&['healthy','unavailable','unknown','unconfigured'].includes(value);
const timestamp=(value:unknown):value is number=>typeof value==='number'&&Number.isSafeInteger(value)&&value>=0;

/** Single-process bounded history, separate from SQLite so database failures can be observed. */
export class HealthHistory {
  private readonly file:string;
  private current:Partial<Record<Component,HealthStatus>>={};
  private events:PersistentHealthEvent[]=[];
  private persistence:HealthHistoryReport['persistence']='unknown';
  private persistedAt:number|null=null;
  private dirty=false;
  constructor(file:string){
    this.file=resolve(file);
    try {
      if(statSync(this.file).size>262144)throw Error('Invalid history size');
      const data=JSON.parse(readFileSync(this.file,'utf8'));
      if(data?.format!==1||!timestamp(data.persistedAt)||!data.current||!Array.isArray(data.events)||data.events.length>64)throw Error('Invalid history');
      for(const component of COMPONENTS){if(!validStatus(data.current[component]))throw Error('Invalid component');this.current[component]=data.current[component];}
      this.events=data.events.map((value:unknown)=>{
        if(!value||typeof value!=='object')throw Error('Invalid event');
        const row=value as Record<string,unknown>;
        if(!COMPONENTS.includes(row.component as Component)||!validStatus(row.to)||(row.from!==null&&!validStatus(row.from))||!timestamp(row.at))throw Error('Invalid event');
        return {component:row.component as Component,from:row.from as HealthStatus|null,to:row.to,at:row.at};
      });
      this.persistedAt=data.persistedAt;this.persistence='healthy';
    }catch(error){
      if(error&&typeof error==='object'&&'code' in error&&error.code==='ENOENT')return;
      throw new Error('Unable to load health history; preserve the existing file for inspection');
    }
  }
  record(snapshot:HealthSnapshot):void {
    for(const component of COMPONENTS){
      const to=snapshot.components[component].status,from=this.current[component]??null;
      if(from!==to){this.events.push({component,from,to,at:snapshot.checkedAt});this.current[component]=to;this.dirty=true;}
    }
    if(this.events.length>64)this.events.splice(0,this.events.length-64);
    if(!this.dirty)return;
    const temporary=this.file+'.'+randomUUID()+'.tmp';let descriptor:number|undefined,created=false;
    try {
      const persistedAt=Date.now();
      descriptor=openSync(temporary,'wx',0o600);created=true;
      writeFileSync(descriptor,JSON.stringify({format:1,persistedAt,current:this.current,events:this.events})+'\n');
      fsyncSync(descriptor);closeSync(descriptor);descriptor=undefined;
      renameSync(temporary,this.file);created=false;
      this.persistedAt=persistedAt;this.persistence='healthy';this.dirty=false;
    }catch{this.persistence='unavailable';}
    finally {
      if(descriptor!==undefined){try{closeSync(descriptor);}catch{}}
      if(created){try{unlinkSync(temporary);}catch{}}
    }
  }
  report():HealthHistoryReport{return {persistence:this.persistence,persistedAt:this.persistedAt,events:structuredClone(this.events)};}
}
