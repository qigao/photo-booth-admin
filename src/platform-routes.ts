import type { Express, Response } from 'express';
import { currentUser } from './auth.js';
import { RegistryError } from './devices/types.js';
import type { PlatformStore } from './store.js';

export function installPlatformRoutes(app: Express, store: PlatformStore): void {
  const render = (res: Response, error: string | null = null) => {
    const actor = currentUser(res);
    res.render('platform', { workspaces: store.platform.workspaces(actor), roles: store.platform.listRoles(actor), error });
  };
  const requirePlatform = (_req: unknown, res: Response, next: () => void) => {
    if (!store.platform.isAdmin(currentUser(res).id)) { res.status(403).send('Platform administrator role required'); return; }
    next();
  };
  const formError = (res: Response, error: unknown) => {
    if (error instanceof RegistryError && error.status === 403) { res.status(403).send('Platform administrator role required'); return; }
    res.status(422);
    try { render(res, error instanceof Error ? error.message : 'Unable to update platform administration'); }
    catch { res.send('Unable to complete the request. Reload the page and try again.'); }
  };

  app.get('/platform', requirePlatform, (_req, res) => render(res));
  app.post('/platform/workspaces', requirePlatform, (req, res) => {
    try {
      store.platform.createWorkspace(currentUser(res), String(req.body?.name ?? ''), String(req.body?.ownerEmail ?? ''));
      res.redirect(303, '/platform');
    } catch (error) { formError(res, error); }
  });
  app.post('/platform/roles/:id', requirePlatform, (req, res) => {
    try {
      const operation = String(req.body?.operation ?? '');
      if (!['enable', 'disable'].includes(operation)) throw new Error('Choose a platform role action');
      store.platform.setRole(currentUser(res), String(req.params.id), operation === 'enable');
      res.redirect(303, '/platform');
    } catch (error) { formError(res, error); }
  });
}
