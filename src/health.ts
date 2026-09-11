import type { HealthHistory, HealthHistoryReport } from './health-history.js';
export const COMPONENTS=['application','database','broker','s3','payment'] as const;
export type Component=typeof COMPONENTS[number];
export type HealthStatus='healthy'|'unavailable'|'unconfigured'|'unknown';
export type Probe=(signal:AbortSignal)=>HealthStatus|Promise<HealthStatus>;
export interface HealthCheck {status:HealthStatus;reason:'observed'|'failed'|'timeout'|'draining';checkedAt:number;latencyMs:number}
export interface HealthEvent {component:Component;from:HealthStatus;to:HealthStatus;at:number}
export interface HealthSnapshot {checkedAt:number;coreReady:boolean;components:Record<Component,HealthCheck>;events:HealthEvent[];history?:HealthHistoryReport}

export class HealthMonitor {
  private cached?:HealthSnapshot;
  private pending?:Promise<HealthSnapshot>;
  private stopped=false;
  private generation=0;
  private timer?:ReturnType<typeof setInterval>;
  private readonly events:HealthEvent[]=[];
  private readonly running=new Map<Component,{controller:AbortController;promise:Promise<{status:HealthStatus;reason:'observed'|'failed'}>}>();
  private readonly cacheMs:number;
  private readonly timeoutMs:number;
  private readonly history?:HealthHistory;
  constructor(private readonly probes:Partial<Record<Component,Probe>>,options:{cacheMs?:number;timeoutMs?:number;history?:HealthHistory}={}){
    this.history=options.history;
    this.cacheMs=options.cacheMs??5000;this.timeoutMs=options.timeoutMs??1000;
    if(!Number.isSafeInteger(this.cacheMs)||this.cacheMs<0||!Number.isSafeInteger(this.timeoutMs)||this.timeoutMs<1||this.timeoutMs>30000)throw Error('Invalid health timing');
  }
  private async check(component:Component):Promise<HealthCheck>{
    const start=Date.now();let timer:ReturnType<typeof setTimeout>|undefined;
    try {
      const probe=this.probes[component]??(()=>component==='application'?'healthy':'unknown');
      let running=this.running.get(component);
      if(!running){
        const controller=new AbortController();
        const promise=Promise.resolve().then(()=>probe(controller.signal)).then(status=>{if(controller.signal.aborted||Date.now()-start>this.timeoutMs)throw Error('Probe deadline passed');if(!['healthy','unavailable','unconfigured','unknown'].includes(status))throw Error('Invalid probe result');return {status,reason:'observed' as const};}).catch(()=>({status:'unavailable' as const,reason:'failed' as const}));
        running={controller,promise};this.running.set(component,running);
        const entry=running;void promise.then(()=>{if(this.running.get(component)===entry)this.running.delete(component);});
      }
      const active=running;
      if(active.controller.signal.aborted)return {status:'unavailable',reason:'timeout',checkedAt:Date.now(),latencyMs:0};
      const result=await Promise.race([
        active.promise,
        new Promise<{status:'unavailable';reason:'timeout'}>(resolve=>{timer=setTimeout(()=>{resolve({status:'unavailable',reason:'timeout'});active.controller.abort();},this.timeoutMs);}),
      ]);
      return {...result,checkedAt:Date.now(),latencyMs:Date.now()-start};
    }finally{if(timer)clearTimeout(timer);}
  }
  async sample(force=false):Promise<HealthSnapshot>{
    if(this.stopped)return this.draining();
    if(this.pending){const result=await this.pending;return this.stopped?this.draining():structuredClone(result);}
    if(!force&&this.cached&&Date.now()-this.cached.checkedAt<this.cacheMs)return structuredClone(this.cached);
    const generation=this.generation;
    this.pending=(async()=>{
      const checks=await Promise.all(COMPONENTS.map(component=>this.check(component)));
      if(this.stopped||generation!==this.generation)return this.draining();
      const components=Object.fromEntries(COMPONENTS.map((component,i)=>[component,checks[i]!])) as Record<Component,HealthCheck>;
      const checkedAt=Date.now();
      for(const component of COMPONENTS){const from=this.cached?.components[component].status??'unknown',to=components[component].status;if(from!==to)this.events.push({component,from,to,at:checkedAt});}
      if(this.events.length>64)this.events.splice(0,this.events.length-64);
      const result:HealthSnapshot={checkedAt,coreReady:components.database.status==='healthy'&&components.broker.status==='healthy',components,events:[...this.events]};
      if(this.history){this.history.record(result);result.history=this.history.report();}
      return this.cached=result;
    })();
    try{const result=await this.pending;return this.stopped?this.draining():structuredClone(result);}finally{this.pending=undefined;}
  }
  private draining():HealthSnapshot {
    const checkedAt=Date.now(),components=this.cached?structuredClone(this.cached.components):Object.fromEntries(COMPONENTS.map(c=>[c,{status:'unknown',reason:'observed',checkedAt,latencyMs:0}])) as Record<Component,HealthCheck>;
    components.application={status:'unavailable',reason:'draining',checkedAt,latencyMs:0};
    return {checkedAt,coreReady:false,components,events:structuredClone(this.events),...(this.history?{history:this.history.report()}:{})};
  }
  start(intervalMs=5000):void {if(this.timer)return;if(!Number.isSafeInteger(intervalMs)||intervalMs<100)throw Error('Invalid health polling interval');this.stopped=false;this.cached=undefined;void this.sample(true).catch(()=>{});this.timer=setInterval(()=>{void this.sample(true).catch(()=>{});},intervalMs);this.timer.unref();}
  stop():void {this.generation++;this.stopped=true;if(this.timer)clearInterval(this.timer);this.timer=undefined;for(const entry of this.running.values())entry.controller.abort();}
}
