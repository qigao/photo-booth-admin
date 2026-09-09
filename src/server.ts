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
});
let runtime:Awaited<ReturnType<typeof attachRuntime>>|undefined;
const s3Probe=configuredPhotoHealthProbe();
const health=new HealthMonitor({database:()=>store.databaseHealth(),broker:()=>runtime?.health()??'unknown',s3:s3Probe??(()=> 'unknown'),payment:()=> 'unconfigured'},{history:new HealthHistory(databaseFile()+'.health.json')});
const server = createServer(createApp({ store, health, secureCookies, publicOrigin, simulation }));
runtime = await attachRuntime(server, store, { publicOrigin, simulation });
health.start();
server.listen(port, '127.0.0.1', () => {
  console.log(`Frame admin: http://127.0.0.1:${port}/login`);
});
for (const signal of ['SIGINT', 'SIGTERM'] as const) {
  process.once(signal, async () => {
    health.stop();
    await runtime?.close();
    server.close(() => { store.close(); process.exit(0); });
  });
}
