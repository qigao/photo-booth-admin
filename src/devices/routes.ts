import type { SimulationService } from './simulation.js';
import { Geocoder } from './geocoder.js';
import { randomUUID } from 'node:crypto';
import type { Express, Request, Response } from 'express';
import type { PlatformStore } from '../store.js';
import { currentUser, requireAdmin } from '../auth.js';
import { booths } from '../booths.js';
import { RegistryError } from './types.js';

const queryText = (value: unknown, max = 100) => typeof value === 'string' ? value.slice(0, max) : '';

export function installDeviceRoutes(app: Express, store: PlatformStore, simulation?: SimulationService): void {
  const registry = store.devices;
  const geocoder = new Geocoder(store);
  const render = (res: Response, view: string, values: Record<string, unknown> = {}) => res.render('devices/page', {
    view, initialView: null, locations: registry.locations(currentUser(res).workspaceId), models: booths.map(booth => booth.name), ...values,
  });
  const deviceFor = (req: Request, res: Response) => {
    const device = registry.get(currentUser(res).workspaceId, String(req.params.id));
    if (!device) throw new RegistryError(404, 'Device not found');
    return device;
  };
  const action = (operation: (req: Request, res: Response) => void | Promise<void>) => async (req: Request, res: Response) => {
    try { await operation(req, res); }
    catch (error) {
      if (!(error instanceof RegistryError)) throw error;
      res.status(error.status);
      if (req.get('Accept')?.includes('application/json')) res.json({ error: error.message });
      else if (req.get('HX-Request')) res.render('devices/error-message', { message: error.message });
      else render(res, 'error', { message: error.message });
    }
  };
  const redirect = (req: Request, res: Response, path: string) => {
    if (req.get('Accept')?.includes('application/json')) res.json({ ok: true, redirect: path });
    else if (req.get('HX-Request')) res.set('HX-Redirect', path).send('Saved');
    else res.redirect(303, path);
  };

  app.get('/devices', (req, res) => {
    const filters = { q: queryText(req.query.q), locationId: queryText(req.query.locationId), credentialStatus: queryText(req.query.credentialStatus) };
    const devices = registry.list(currentUser(res).workspaceId, filters);
    if (req.query.fragment === '1') res.render('devices/table', { devices });
    else render(res, 'list', { devices, filters });
  });
  app.post('/devices', requireAdmin, action((req, res) => {
    const device = registry.register(currentUser(res), req.body ?? {});
    redirect(req, res, `/devices/${device.id}`);
  }));
  app.get('/locations', (_req, res) => render(res, 'locations', { editing: null }));
  app.get('/locations/map', (_req, res) => res.json({ locations: registry.locationSummaries(currentUser(res).workspaceId), devices: registry.list(currentUser(res).workspaceId) }));
  app.get('/locations/:id', action((req, res) => {
    const location = registry.locations(currentUser(res).workspaceId).find(location => location.id === req.params.id);
    if (!location) throw new RegistryError(404, 'Location not found');
    render(res, 'locations', { editing: location });
  }));
  app.post('/locations/search', requireAdmin, async (req, res, next) => {
    try { res.json({ results: await geocoder.search(req.body?.q) }); }
    catch (error) {
      if (error instanceof RegistryError) res.status(error.status).json({ error: error.message });
      else next(error);
    }
  });
  app.post('/locations/:id', requireAdmin, action((req, res) => {
    registry.updateLocation(currentUser(res), String(req.params.id), req.body ?? {});
    redirect(req, res, `/locations/${String(req.params.id)}`);
  }));
  app.post('/locations/:id/delete', requireAdmin, action((req, res) => {
    registry.deleteLocation(currentUser(res), String(req.params.id));
    redirect(req, res, '/locations');
  }));
  app.post('/devices/:id/delete', requireAdmin, action((req, res) => {
    registry.deleteDevice(currentUser(res), String(req.params.id));
    redirect(req, res, '/devices');
  }));
  app.post('/locations', requireAdmin, action((req, res) => {
    registry.addLocation(currentUser(res), req.body ?? {});
    redirect(req, res, '/locations');
  }));
  const detailValues = (req: Request, res: Response) => ({ device: deviceFor(req, res), commands: store.telemetry.commands(currentUser(res).workspaceId, String(req.params.id)), requestKey: randomUUID(), simulation: simulation?.status(String(req.params.id)) ?? { running: false, expiresAt: null }, simulationEnabled: !!simulation });
  const modalPage = (res: Response, initialView: string, values: Record<string, unknown>) => render(res, 'detail', { initialView, ...values });
  app.get('/devices/:id', action((req, res) => {
    const values = detailValues(req, res);
    if (req.query.fragment === '1') res.render('devices/detail', { ...values, locations: registry.locations(currentUser(res).workspaceId) });
    else render(res, 'detail', values);
  }));
  app.get('/devices/:id/status', action((req, res) => {
    const device = deviceFor(req, res);
    res.render('devices/status', { ...detailValues(req, res) });
  }));
  app.get('/devices/:id/actions/:operation', requireAdmin, action((req, res) => {
    const operation = String(req.params.operation);
    if (!['edit', 'diagnostic', 'connection', 'simulation', 'delete'].includes(operation)) throw new RegistryError(404, 'Action not found');
    const values = { ...detailValues(req, res), operation };
    if (req.query.fragment === '1') res.render('devices/action', { ...values, locations: registry.locations(currentUser(res).workspaceId) });
    else modalPage(res, 'action', values);
  }));
  app.post('/devices/:id/simulation', requireAdmin, action(async (req, res) => {
    const device = deviceFor(req, res);
    if (!simulation) throw new RegistryError(503, 'Simulation is unavailable on this server');
    if (req.body?.operation === 'stop') await simulation.stop(currentUser(res), device.id);
    else if (req.body?.operation === 'start') await simulation.start(currentUser(res), device.id, req.body?.mode);
    else throw new RegistryError(422, 'Invalid simulation operation');
    redirect(req, res, `/devices/${device.id}`);
  }));
  app.post('/devices/:id', requireAdmin, action((req, res) => {
    const device = registry.update(currentUser(res), String(req.params.id), req.body ?? {});
    redirect(req, res, `/devices/${device.id}`);
  }));
  app.post('/devices/:id/commands', requireAdmin, action((req, res) => {
    const device = deviceFor(req, res);
    store.telemetry.command(currentUser(res), device.id, req.body?.requestKey, Date.now(), simulation?.status(device.id).running ?? false);
    redirect(req, res, `/devices/${device.id}`);
  }));
  app.post('/devices/:id/credential', requireAdmin, action((req, res) => {
    const device = deviceFor(req, res);
    const secret = registry.issueCredential(currentUser(res), device.id);
    // Secret appears in this POST response only; never put it in a URL or audit payload.
    res.set('Referrer-Policy', 'no-referrer');
    const values = { ...detailValues(req, res), device: registry.get(currentUser(res).workspaceId, device.id), secret };
    if (req.get('X-Device-Modal') === '1') res.render('devices/credential', values);
    else modalPage(res, 'credential', values);
  }));
  app.post('/devices/:id/credential/revoke', requireAdmin, action((req, res) => {
    const device = deviceFor(req, res);
    registry.revokeCredential(currentUser(res), device.id);
    redirect(req, res, `/devices/${device.id}`);
  }));
}
