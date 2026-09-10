import type { Express, Request, Response, NextFunction } from 'express';
import {randomUUID} from 'node:crypto';
import { currentUser } from './auth.js';
import { requirePermission } from './access.js';
import { RegistryError } from './devices/types.js';
import type { PlatformStore } from './store.js';

function source(value: unknown): 'device' | 'simulation' {
  if (value !== 'device' && value !== 'simulation') throw new RegistryError(422, 'Choose physical or simulated supplies');
  return value;
}
function text(value: unknown, label: string): string {
  if (typeof value !== 'string' || !value.trim()) throw new RegistryError(422, `${label} is required`);
  return value.trim();
}
function optionalText(value: unknown, label: string): string | undefined {
  return value === undefined || value === '' ? undefined : text(value, label);
}
function number(value: unknown, label: string): number {
  const raw = text(value, label);
  if (!/^-?\d+(?:\.\d+)?$/.test(raw) || !Number.isFinite(Number(raw))) throw new RegistryError(422, `${label} must be a number`);
  return Number(raw);
}
function failure(error: unknown, res: Response, next: NextFunction): void {
  if (!(error instanceof RegistryError)) { next(error); return; }
  // Error strings can include user-supplied model names and reasons. Never send them as HTML.
  res.status(error.status).type('text/plain').send(error.message);
}

export function installSuppliesRoutes(app: Express, store: PlatformStore): void {
  app.get(['/supplies', '/devices/:id/supplies'], requirePermission(store, 'supplies.read'), (req, res, next) => {
    try {
      const actor = currentUser(res), scope = store.scope(actor, 'supplies.read');
      const filters = { source: source(req.query.source === undefined ? 'device' : req.query.source), locationId: optionalText(req.query.locationId, 'Location'), model: optionalText(req.query.model, 'Model') };
      if (req.params.id && !store.devices.get(actor.workspaceId, String(req.params.id), scope)) throw new RegistryError(404, 'Device not found');
      const selected = req.params.id ? store.supplies.detail(actor, String(req.params.id), filters.source) : null;
      const report = store.supplies.report(actor.workspaceId, { ...filters, ...(selected ? { deviceId: selected.deviceId } : {}) }, scope);
      res.set('Cache-Control', 'private, no-store');
      const manualState=(action:'stock'|'replace'|'inspect',input:Record<string,unknown>)=>store.supplies.manualState(actor,action,input);
      res.render('supplies/page', { filters, selected, report, manualState,newKey:randomUUID,locations: store.devices.locations(actor.workspaceId, scope), models: [...new Set([...report.devices.map(device => device.model), ...report.profiles.map(profile => profile.model)])].sort() });
    } catch (error) { failure(error, res, next); }
  });

  app.post('/supplies/profiles', requirePermission(store, 'supplies.manage', 'workspace'), (req, res, next) => {
    try {
      const chosenSource = source(req.body.source);
      store.supplies.configure(currentUser(res), {
        model: text(req.body.model, 'Model'), source: chosenSource,
        paperCapacity: number(req.body.paperCapacity, 'Paper capacity'), ribbonCapacity: number(req.body.ribbonCapacity, 'Ribbon capacity'),
        paperPerCopy: number(req.body.paperPerCopy, 'Paper per copy'), ribbonPerCopy: number(req.body.ribbonPerCopy, 'Ribbon per copy'),
        lowThresholdPercent: number(req.body.lowThresholdPercent, 'Low threshold'),
      });
      res.redirect(303, `/supplies?source=${chosenSource}`);
    } catch (error) { failure(error, res, next); }
  });
  app.post('/supplies/stock', requirePermission(store, 'supplies.manage'), (req, res, next) => {
    try {
      const chosenSource = source(req.body.source);
      store.supplies.applyManual(currentUser(res),'stock', { requestKey:req.body.requestKey,expectedState:req.body.expectedState,locationId: text(req.body.locationId, 'Location'), model: text(req.body.model, 'Model'), source: chosenSource, paperDelta: number(req.body.paperDelta, 'Paper change'), ribbonDelta: number(req.body.ribbonDelta, 'Ribbon change'), reason: text(req.body.reason, 'Reason') });
      res.redirect(303, `/supplies?source=${chosenSource}`);
    } catch (error) { failure(error, res, next); }
  });
  const update = (action: 'replace' | 'inspect') => (req: Request, res: Response, next: NextFunction): void => {
    try {
      const chosenSource = source(req.body.source), deviceId = String(req.params.id);
      const input = { deviceId, source: chosenSource, paper: number(req.body.paper, 'Paper sheets'), ribbon: number(req.body.ribbon, 'Ribbon print cycles'), reason: text(req.body.reason, 'Reason') };
      store.supplies.applyManual(currentUser(res),action,{...input,requestKey:req.body.requestKey,expectedState:req.body.expectedState});
      res.redirect(303, `/devices/${encodeURIComponent(deviceId)}/supplies?source=${chosenSource}`);
    } catch (error) { failure(error, res, next); }
  };
  app.post('/devices/:id/supplies/replace', requirePermission(store, 'supplies.manage'), update('replace'));
  app.post('/devices/:id/supplies/inspect', requirePermission(store, 'supplies.manage'), update('inspect'));
}
