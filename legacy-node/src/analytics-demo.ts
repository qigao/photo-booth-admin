import { PlatformStore } from './store.js';
import { databaseFile } from './paths.js';
const store = new PlatformStore(databaseFile());
try {
  const email = process.argv[2];
  const actor = email ? store.credential(email) : null;
  if (!actor || actor.role !== 'admin') throw new Error('Provide an existing administrator email');
  let location = store.devices.locations(actor.workspaceId).find(site => site.name === 'Analytics demo');
  location ??= store.devices.addLocation(actor, { name: 'Analytics demo', address: 'Synthetic data — not a physical venue' });
  const devices = ['Demo · Lobby', 'Demo · Mall', 'Demo · Events'].map((name, i) => {
    const serial = `DEMO-${actor.workspaceId}-${i}`.toUpperCase();
    return store.devices.list(actor.workspaceId).find(device => device.serial === serial) ?? store.devices.register(actor, { name, serial, model: 'Mini', locationId: location!.id });
  });
  const added = store.analytics.seedDemo(actor.workspaceId, devices);
  const refunds = store.analytics.seedDemoRefunds(actor.workspaceId);
  store.recordAudit(actor, 'analytics.demo.created', '45-day-demo', `${added} synthetic payments, ${refunds} refunds`);
  console.log(`Added ${added} simulated payments and ${refunds} refunds across ${devices.length} demo devices. Open /analytics?source=simulation.`);
} finally { store.close(); }
