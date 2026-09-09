import { SimulationService } from './devices/simulation.js';
import { createServer } from 'node:http';
import { attachRuntime } from './devices/runtime.js';
import { createApp } from './app.js';
import { PlatformStore } from './store.js';
import { databaseFile } from './paths.js';

const secureCookies = process.env.NODE_ENV === 'production';
const publicOrigin = process.env.FRAME_PUBLIC_ORIGIN;
if (secureCookies && (!publicOrigin || new URL(publicOrigin).protocol !== 'https:')) {
  throw new Error('Production requires FRAME_PUBLIC_ORIGIN with an HTTPS origin');
}
const store = new PlatformStore(databaseFile());
const port = Number(process.env.PORT || 3000);
const simulation: SimulationService = new SimulationService(store, (): string => {
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('Server unavailable');
  return `ws://127.0.0.1:${address.port}/mqtt`;
});
const server = createServer(createApp({ store, secureCookies, publicOrigin, simulation }));
const runtime = await attachRuntime(server, store, { publicOrigin, simulation });
server.listen(port, '127.0.0.1', () => {
  console.log(`Frame admin: http://127.0.0.1:${port}/login`);
});
for (const signal of ['SIGINT', 'SIGTERM'] as const) {
  process.once(signal, async () => {
    await runtime.close();
    server.close(() => { store.close(); process.exit(0); });
  });
}
