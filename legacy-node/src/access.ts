import type { RequestHandler } from 'express';
import type { Permission } from './permissions.js';
import type { PlatformStore } from './store.js';
import { currentUser } from './auth.js';

export function requirePermission(store: PlatformStore, permission: Permission, resource: 'any' | 'workspace' | 'device' | 'location' = 'any'): RequestHandler {
  return (req, res, next) => {
    const actor = currentUser(res);
    let locationId: string | undefined;
    if (resource === 'device') {
      const device = store.devices.get(actor.workspaceId, String(req.params.id), store.scope(actor, 'device.read'));
      if (!device) { res.status(404).send('Device not found'); return; }
      locationId = device.locationId;
    } else if (resource === 'location') {
      const location = store.devices.locations(actor.workspaceId, store.scope(actor, 'location.read')).find(l => l.id === req.params.id);
      if (!location) { res.status(404).send('Location not found'); return; }
      locationId = location.id;
    }
    const scope = store.scope(actor, permission);
    const permitted = resource === 'any' ? scope === null || scope.length > 0 : store.can(actor, permission, locationId);
    if (!permitted) { res.status(403).send('Permission required'); return; }
    next();
  };
}
