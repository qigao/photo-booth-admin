import type { PlatformStore } from './store.js';
import type { SimulationService } from './devices/simulation.js';
// Explicit server configuration only. Never selects or provisions physical devices.
export function startSimulationDaemon(store: PlatformStore, simulation: SimulationService, config: {
    actorEmail: string;
    deviceIds: string[];
    intervalMs?: number;
    printMode?: 'success' | 'partial' | 'failure' | 'timeout';
    copies?: number;
}) {
    if (!config.deviceIds.length || config.deviceIds.length > 20)
        throw new Error('Configure 1–20 test device IDs');
    const actor = store.credential(config.actorEmail);
    if (!actor)
        throw new Error('Configured simulator account does not exist');
    for (const id of config.deviceIds) {
        const device = store.devices.get(actor.workspaceId, id);
        if (!device || device.credentialStatus === 'active' || !store.can(actor, 'device.simulate', device.locationId))
            throw new Error('Simulator requires authorized unprovisioned test devices');
    }
    const copies = config.copies ?? 2;
    if (!Number.isInteger(copies) || copies < 1 || copies > 100)
        throw new Error('Configure 1–100 demo print copies');
    const startedAt = Date.now();
    let stopped = false, busy = false, running: Promise<void> | undefined;
    const tick = async () => {
        if (stopped || busy)
            return;
        busy = true;
        try {
            for (const id of config.deviceIds) {
                if (stopped)
                    break;
                if (!simulation.status(id).running) {
                    try {
                        await simulation.start(actor, id, 'success', config.intervalMs ?? 60000, config.printMode);
                    }
                    catch {
                        console.error('Background simulator could not start an authorized test device; retrying.');
                    }
                }
                const device = store.devices.get(actor.workspaceId, id);
                if (!device || device.credentialStatus === 'active' || !simulation.status(id).running || !store.can(actor, 'device.simulate', device.locationId) || !store.can(actor, 'order.manage', device.locationId))
                    continue;
                try {
                    for (const order of store.orders.list(actor.workspaceId, { source: 'simulation', deviceId: id }, Date.now(), [device.locationId]).rows) {
                        if (order.receivedAt < startedAt)
                            continue;
                        const summary = store.workflows.summary(actor.workspaceId, order.orderId);
                        if (!summary.channelPayments.length)
                            store.customerPrint.requestAutomationPayment(actor, order.orderId, { requestKey: `daemon:${order.orderId}` });
                        const job = store.printJobs.summary(actor.workspaceId, order.orderId);
                        if (job?.state === 'awaiting_plan')
                            store.printJobs.plan(actor, order.orderId, copies, 'Configured demonstration package');
                    }
                    for (const refundId of store.workflows.pendingSimulationRefunds(actor, [id]))
                        try {
                            store.workflows.processSimulatedRefund(actor, refundId, 'success');
                        }
                        catch { /* Pending printer evidence is retried on the next observation. */ }
                }
                catch {
                    console.error('Background order processing will retry on the next observation.');
                }
            }
        }
        finally {
            busy = false;
        }
    };
    const run = () => { if (!busy && !stopped)
        running = tick(); };
    const timer = setInterval(run, 1000);
    timer.unref();
    run();
    return { async close() { stopped = true; clearInterval(timer); await Promise.all(config.deviceIds.map(id => simulation.stopInternal(id))); await running; } };
}
