import type { Express } from 'express';
import { requirePermission } from './access.js';
import { currentUser } from './auth.js';
import { RegistryError } from './devices/types.js';
import type { PlatformStore } from './store.js';

export function installBusinessAnalysisRoutes(app: Express, store: PlatformStore): void {
  app.get('/analytics/business', requirePermission(store, 'analytics.read'), (req, res, next) => {
    res.set('Cache-Control', 'no-store');
    try {
      const actor = currentUser(res);
      const report = store.dealerHome.report(actor, {...req.query, source: req.query.source ?? 'channel'});
      const scopes = [store.scope(actor, 'analytics.read'), store.scope(actor, 'device.read')];
      const locations = report.locations.filter(location => scopes.some(scope => scope === null || scope.includes(location.id)));
      if (report.filters.locationId && !locations.some(location => location.id === report.filters.locationId)) {
        throw new RegistryError(404, 'Location not found');
      }
      const {filters, updatedAt, finance, devices} = report;
      res.render('analytics/business', {
        report: {filters, updatedAt, finance, devices, locations},
        filterAction: '/analytics/business',
      });
    } catch (error) {
      if (error instanceof RegistryError) res.status(error.status).json({error: error.message});
      else next(error);
    }
  });
}
