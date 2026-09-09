import type { PlatformStore } from './store.js';
import type { SimulationService } from './devices/simulation.js';

// Explicit server configuration only. Never selects or provisions physical devices.
export function startSimulationDaemon(store:PlatformStore,simulation:SimulationService,config:{actorEmail:string;deviceIds:string[];intervalMs?:number}) {
 if(!config.deviceIds.length||config.deviceIds.length>20)throw new Error('Configure 1–20 test device IDs');
 const actor=store.credential(config.actorEmail);
 if(!actor)throw new Error('Configured simulator account does not exist');
 for(const id of config.deviceIds){const device=store.devices.get(actor.workspaceId,id);if(!device||device.credentialStatus==='active'||!store.can(actor,'device.simulate',device.locationId))throw new Error('Simulator requires authorized unprovisioned test devices');}
 let stopped=false,busy=false,running:Promise<void>|undefined;
 const tick=async()=>{if(stopped||busy)return;busy=true;try{for(const id of config.deviceIds){if(stopped)break;if(!simulation.status(id).running){try{await simulation.start(actor,id,'success',config.intervalMs??60000);}catch{console.error('Background simulator could not start an authorized test device; retrying.');}}}}finally{busy=false;}};
 const run=()=>{if(!busy&&!stopped)running=tick();};
 const timer=setInterval(run,10000);timer.unref();run();
 return {async close(){stopped=true;clearInterval(timer);await Promise.all(config.deviceIds.map(id=>simulation.stopInternal(id)));await running;}};
}
