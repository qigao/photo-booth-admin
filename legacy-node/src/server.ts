import { startSimulationDaemon } from './simulation-daemon.js';
import { HealthHistory } from './health-history.js';
import { validatePublicOrigin } from './deployment.js';
import { SimulationService } from './devices/simulation.js';
import { createServer } from 'node:http';
import { attachRuntime } from './devices/runtime.js';
import { createApp } from './app.js';
import { PlatformStore } from './store.js';
import { databaseFile } from './paths.js';
import { HealthMonitor } from './health.js';
import { configuredPhotoHealthProbe } from './order-photos.js';

const secureCookies = process.env.NODE_ENV === 'production';
const publicOrigin = process.env.FRAME_PUBLIC_ORIGIN;
validatePublicOrigin(publicOrigin, secureCookies);
const store = new PlatformStore(databaseFile());
const port = Number(process.env.PORT || 3000);
const simulation: SimulationService = new SimulationService(store, (): string => {
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('Server unavailable');
  return `ws://127.0.0.1:${address.port}/mqtt`;
},15*60_000,databaseFile()+'.simulators');
let runtime:Awaited<ReturnType<typeof attachRuntime>>|undefined;
const s3Probe=configuredPhotoHealthProbe();
const health=new HealthMonitor({database:()=>store.databaseHealth(),broker:()=>runtime?.health()??'unknown',s3:s3Probe??(()=> 'unknown'),payment:()=> 'unconfigured'},{history:new HealthHistory(databaseFile()+'.health.json')});
const server = createServer(createApp({ store, health, secureCookies, publicOrigin, simulation }));
runtime = await attachRuntime(server, store, { publicOrigin, simulation });
let daemon:ReturnType<typeof startSimulationDaemon>|undefined;
health.start();
server.listen(port, '127.0.0.1', () => {
  if(process.env.FRAME_SIMULATOR_ACTOR && process.env.FRAME_SIMULATOR_DEVICES){
    if(process.env.FRAME_DATA_SOURCE!=='simulation')throw new Error('Background simulator requires FRAME_DATA_SOURCE=simulation');
    const printMode=process.env.FRAME_SIM_PRINT_MODE??'success';
    if(!['success','partial','failure','timeout'].includes(printMode))throw new Error('Invalid backend print scenario');
    daemon=startSimulationDaemon(store,simulation,{actorEmail:process.env.FRAME_SIMULATOR_ACTOR,deviceIds:process.env.FRAME_SIMULATOR_DEVICES.split(',').map(id=>id.trim()).filter(Boolean),printMode:printMode as 'success'|'partial'|'failure'|'timeout'});
  }
  console.log(`Frame admin: http://127.0.0.1:${port}/login`);
});
for (const signal of ['SIGINT', 'SIGTERM'] as const) {
  process.once(signal, async () => {
    health.stop();
    await daemon?.close();
    await runtime?.close();
    server.close(() => { store.close(); process.exit(0); });
  });
}
