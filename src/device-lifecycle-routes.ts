import type { Express, Request, Response } from 'express';
import { currentUser } from './auth.js';
import { RegistryError } from './devices/types.js';
import type { PlatformStore } from './store.js';

export function installDeviceLifecycleRoutes(app: Express, store: PlatformStore): void {
  const render = (req: Request, res: Response, mode: 'device' | 'transfer', error: string | null = null, failedAction: string | null = null) => {
    const actor = currentUser(res);
    // Transfer visibility belongs to the recorded participants, including former owners.
    const platformAdmin = store.platform.isAdmin(actor.id);
    const detail = mode === 'device' ? store.lifecycle.details(actor, String(req.params.id)) : null;
    const transfer = mode === 'transfer' ? store.lifecycle.transfer(actor, String(req.params.id), platformAdmin) : null;
    const sourceTransfer = !!transfer && actor.workspaceId === transfer.sourceWorkspaceId && store.can(actor, 'device.transfer', transfer.sourceLocationId);
    const targetTransfer = !!transfer && actor.workspaceId === transfer.targetWorkspaceId && store.can(actor, 'device.transfer', transfer.targetLocationId);
    res.render('devices/lifecycle', {
      mode, detail, transfer, error, failedAction, platformAdmin,
      canUpdate: !!detail && store.can(actor, 'device.update', detail.locationId),
      canTransfer: !!detail && store.can(actor, 'device.transfer', detail.locationId),
      sourceTransfer, targetTransfer,
      relocationLocations: detail ? store.devices.locations(actor.workspaceId, store.scope(actor, 'device.transfer')).filter(location => location.id !== detail.locationId) : [],
    });
  };
  const failure = (error: unknown, req: Request, res: Response, next: (error: unknown) => void, mode: 'device' | 'transfer', action: string) => {
    if (!(error instanceof RegistryError)) { next(error); return; }
    if (![409, 422].includes(error.status)) { res.status(error.status).send(error.message); return; }
    try { res.status(error.status); render(req, res, mode, error.message, action); }
    catch (renderError) {
      if (renderError instanceof RegistryError) res.status(renderError.status).send(renderError.message);
      else next(renderError);
    }
  };
  app.get('/devices/:id/lifecycle', (req, res, next) => {
    try { render(req, res, 'device'); }
    catch (error) { if (error instanceof RegistryError) res.status(error.status).send(error.message); else next(error); }
  });
  app.get('/device-transfers/:id', (req, res, next) => {
    try { render(req, res, 'transfer'); }
    catch (error) { if (error instanceof RegistryError) res.status(error.status).send(error.message); else next(error); }
  });
  app.post('/devices/:id/lifecycle/:action', (req, res, next) => {
    const id = String(req.params.id), action = String(req.params.action), actor = currentUser(res);
    try {
      const reason = req.body.reason;
      switch (action) {
        case 'delivery': store.lifecycle.recordDelivery(actor, id, reason); break;
        case 'activate': store.lifecycle.activate(actor, id, reason); break;
        case 'disable': store.lifecycle.disable(actor, id, reason); break;
        case 'resume': store.lifecycle.resume(actor, id, reason); break;
        case 'relocate': store.lifecycle.relocate(actor, id, req.body.targetLocationId, reason); break;
        case 'request': {
          const transfer = store.lifecycle.request(actor, { deviceId: id, targetWorkspaceId: req.body.targetWorkspaceId, targetLocationId: req.body.targetLocationId, reason });
          res.redirect(303, `/device-transfers/${encodeURIComponent(transfer.id)}`); return;
        }
        default: throw new RegistryError(404, 'Device lifecycle action not found');
      }
      res.redirect(303, `/devices/${encodeURIComponent(id)}/lifecycle`);
    } catch (error) { failure(error, req, res, next, 'device', action); }
  });
  app.post('/device-transfers/:id/:action', (req, res, next) => {
    const id = String(req.params.id), action = String(req.params.action), actor = currentUser(res);
    try {
      switch (action) {
        case 'accept': store.lifecycle.accept(actor, id, req.body.reason); break;
        case 'cancel': store.lifecycle.cancel(actor, id, req.body.reason); break;
        case 'complete': store.lifecycle.complete(actor, id, { reason: req.body.reason, platformOverride: req.body.platformOverride === 'yes' }); break;
        default: throw new RegistryError(404, 'Transfer action not found');
      }
      res.redirect(303, `/device-transfers/${encodeURIComponent(id)}`);
    } catch (error) { failure(error, req, res, next, 'transfer', action); }
  });
}
