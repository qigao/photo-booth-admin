import type { SimulationService } from './simulation.js';
import { Geocoder } from './geocoder.js';
import { randomUUID } from 'node:crypto';
import type { Express, Request, Response } from 'express';
import type { PlatformStore } from '../store.js';
import { requirePermission } from '../access.js';
import type { Permission } from '../permissions.js';
import { currentUser } from '../auth.js';
import { booths } from '../booths.js';
import { RegistryError } from './types.js';

const queryText = (value: unknown, max = 100) => typeof value === 'string' ? value.slice(0, max) : '';

export function installDeviceRoutes(app: Express, store: PlatformStore, simulation?: SimulationService): void {
  app.get('/devices/:id/actions/simulation', (_req,res)=>res.sendStatus(404));
  const registry = store.devices;
  const permit = (p: Permission, resource: 'any' | 'workspace' | 'device' | 'location' = 'any') => requirePermission(store, p, resource);
  const geocoder = new Geocoder(store);
  const render = (res: Response, view: string, values: Record<string, unknown> = {}) => res.render('devices/page', {
    view, initialView: null, locations: registry.locations(currentUser(res).workspaceId, store.scope(currentUser(res), 'location.read')), models: booths.map(booth => booth.name), ...values,
  });
  const deviceFor = (req: Request, res: Response) => {
    const device = registry.get(currentUser(res).workspaceId, String(req.params.id), store.scope(currentUser(res), 'device.read'));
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

  app.get('/devices', permit('device.read'), (req, res) => {
    const filters = { q: queryText(req.query.q), locationId: queryText(req.query.locationId), credentialStatus: queryText(req.query.credentialStatus) };
    const devices = registry.list(currentUser(res).workspaceId, filters, store.scope(currentUser(res), 'device.read'));
    if (req.query.fragment === '1') res.render('devices/table', { devices });
    else render(res, 'list', { devices, filters });
  });
  app.post('/devices', permit('device.create', 'any'), action((req, res) => {
    const device = registry.register(currentUser(res), req.body ?? {});
    redirect(req, res, `/devices/${device.id}`);
  }));
  app.get('/locations', permit('location.read'), (_req, res) => render(res, 'locations', { editing: null }));
  app.get('/locations/map', permit('location.read'), (_req, res) => res.json({ locations: registry.locationSummaries(currentUser(res).workspaceId, Date.now(), store.scope(currentUser(res), 'location.read'), store.scope(currentUser(res), 'device.read')), devices: registry.list(currentUser(res).workspaceId, {}, store.scope(currentUser(res), 'device.read')) }));
  app.get('/locations/:id', action((req, res) => {
    const location = registry.locations(currentUser(res).workspaceId, store.scope(currentUser(res), 'location.read')).find(location => location.id === req.params.id);
    if (!location) throw new RegistryError(404, 'Location not found');
    render(res, 'locations', { editing: location });
  }));
  app.post('/locations/search', permit('location.update', 'any'), async (req, res, next) => {
    try { res.json({ results: await geocoder.search(req.body?.q) }); }
    catch (error) {
      if (error instanceof RegistryError) res.status(error.status).json({ error: error.message });
      else next(error);
    }
  });
  app.post('/locations/:id', permit('location.update', 'location'), action((req, res) => {
    registry.updateLocation(currentUser(res), String(req.params.id), req.body ?? {});
    redirect(req, res, `/locations/${String(req.params.id)}`);
  }));
  app.post('/locations/:id/delete', permit('location.delete', 'location'), action((req, res) => {
    registry.deleteLocation(currentUser(res), String(req.params.id));
    redirect(req, res, '/locations');
  }));
  app.post('/devices/:id/delete', permit('device.delete', 'device'), action((req, res) => {
    registry.deleteDevice(currentUser(res), String(req.params.id));
    redirect(req, res, '/devices');
  }));
  app.post('/locations', permit('location.create', 'workspace'), action((req, res) => {
    registry.addLocation(currentUser(res), req.body ?? {});
    redirect(req, res, '/locations');
  }));
  const detailValues = (req: Request, res: Response) => ({ device: deviceFor(req, res), operational:store.operations.deviceStatus(currentUser(res).workspaceId,String(req.params.id),store.scope(currentUser(res),'device.read')), commands: store.telemetry.commands(currentUser(res).workspaceId, String(req.params.id)).filter(command=>command.type==='diagnostic'), requestKey: randomUUID(), simulation: simulation?.status(String(req.params.id)) ?? { running: false, expiresAt: null }, simulationEnabled: !!simulation });
  const modalPage = (res: Response, initialView: string, values: Record<string, unknown>) => render(res, 'detail', { initialView, ...values });
  app.get('/devices/:id', action((req, res) => {
    const values = detailValues(req, res);
    if (req.query.fragment === '1') res.render('devices/detail', { ...values, locations: registry.locations(currentUser(res).workspaceId, store.scope(currentUser(res), 'location.read')) });
    else render(res, 'detail', values);
  }));
  app.get('/devices/:id/status', action((req, res) => {
    const device = deviceFor(req, res);
    res.render('devices/status', { ...detailValues(req, res) });
  }));
  app.get('/devices/:id/actions/:operation', action((req, res) => {
    const operation = String(req.params.operation);
    const permission = ({edit:'device.update',diagnostic:'device.diagnose',connection:'device.credentials',simulation:'device.simulate',delete:'device.delete'} as Record<string, Permission>)[operation];
    const device = deviceFor(req,res);
    if (permission) store.authorize(currentUser(res), permission, device.locationId);
    if (!['edit', 'diagnostic', 'connection', 'simulation', 'delete'].includes(operation)) throw new RegistryError(404, 'Action not found');
    const values = { ...detailValues(req, res), operation };
    if (req.query.fragment === '1') res.render('devices/action', { ...values, locations: registry.locations(currentUser(res).workspaceId, store.scope(currentUser(res), 'location.read')) });
    else modalPage(res, 'action', values);
  }));
  app.post('/devices/:id/simulation', permit('device.simulate', 'device'), action(async (req, res) => {
    const device = deviceFor(req, res);
    if (!simulation) throw new RegistryError(503, 'Simulation is unavailable on this server');
    if (req.body?.operation === 'stop') await simulation.stop(currentUser(res), device.id);
    else if (req.body?.operation === 'start') await simulation.start(currentUser(res), device.id, req.body?.mode);
    else throw new RegistryError(422, 'Invalid simulation operation');
    redirect(req, res, `/devices/${device.id}`);
  }));
  app.post('/devices/:id', permit('device.update', 'device'), action((req, res) => {
    const device = registry.update(currentUser(res), String(req.params.id), req.body ?? {});
    redirect(req, res, `/devices/${device.id}`);
  }));
  app.post('/devices/:id/commands', permit('device.diagnose', 'device'), action((req, res) => {
    const device = deviceFor(req, res);
    store.telemetry.command(currentUser(res), device.id, req.body?.requestKey, Date.now(), simulation?.status(device.id).running ?? false);
    redirect(req, res, `/devices/${device.id}`);
  }));
  app.post('/devices/:id/credential', permit('device.credentials', 'device'), action((req, res) => {
    const device = deviceFor(req, res);
    const secret = registry.issueCredential(currentUser(res), device.id);
    // Secret appears in this POST response only; never put it in a URL or audit payload.
    res.set('Referrer-Policy', 'no-referrer');
    const values = { ...detailValues(req, res), device: registry.get(currentUser(res).workspaceId, device.id), secret };
    if (req.get('X-Device-Modal') === '1') res.render('devices/credential', values);
    else modalPage(res, 'credential', values);
  }));
  app.post('/devices/:id/credential/revoke', permit('device.credentials', 'device'), action((req, res) => {
    const device = deviceFor(req, res);
    registry.revokeCredential(currentUser(res), device.id);
    redirect(req, res, `/devices/${device.id}`);
  }));
}
