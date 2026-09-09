import { installOrderRoutes } from './order-routes.js';
import { configuredPhotoSigner, configuredPhotoReader, configuredPhotoDeleter, type PhotoSigner, type PhotoReader, type PhotoDeleter } from './order-photos.js';
import { RegistryError } from './devices/types.js';
import type { SimulationService } from './devices/simulation.js';
import express from 'express';
import type { ErrorRequestHandler } from 'express';
import { join } from 'node:path';
import { PlatformStore } from './store.js';
import { booths } from './booths.js';
import { installAuth, currentUser, requireAdmin } from './auth.js';
import { root } from './paths.js';
import { installDeviceRoutes } from './devices/routes.js';

export interface AppOptions { store: PlatformStore; secureCookies?: boolean; publicOrigin?: string; simulation?: SimulationService; photoSigner?: PhotoSigner; photoReader?: PhotoReader; photoDeleter?: PhotoDeleter; }

export function createApp({ store, secureCookies = false, publicOrigin, simulation, photoSigner = configuredPhotoSigner(), photoReader = configuredPhotoReader(), photoDeleter = configuredPhotoDeleter() }: AppOptions) {
  const app = express();
  app.disable('x-powered-by');
  app.set('view engine', 'ejs'); app.set('views', join(root, 'views'));
  app.use(express.urlencoded({ extended: false, limit: '12kb' }));
  app.use((req, res, next) => {
    res.set('X-Content-Type-Options', 'nosniff');
    res.set('X-Frame-Options', 'DENY');
    next();
  });
  app.use('/assets', express.static(join(root, 'public')));
  app.get('/vendor/echarts.js', (_, res) => res.sendFile(join(root, 'node_modules/echarts/dist/echarts.min.js')));
  app.get('/vendor/htmx.js', (_, res) => res.sendFile(join(root, 'node_modules/htmx.org/dist/htmx.min.js')));
  app.get('/vendor/alpine.js', (_, res) => res.sendFile(join(root, 'node_modules/alpinejs/dist/cdn.min.js')));
  app.use('/vendor/leaflet', express.static(join(root, 'node_modules/leaflet/dist')));
  installAuth(app, store, { secureCookies, publicOrigin });
  app.use((_req, res, next) => {
    res.locals.mapModels = booths.map(booth => booth.name);
    res.locals.mapTileUrl = process.env.FRAME_MAP_TILE_URL || 'https://tile.openstreetmap.org/{z}/{x}/{y}.png';
    res.locals.mapAttribution = process.env.FRAME_MAP_ATTRIBUTION || '&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors';
    next();
  });
  installDeviceRoutes(app, store, simulation);
  app.get(['/analytics', '/analytics/data'], (req, res, next) => {
    try {
      const report = store.analytics.report(currentUser(res).workspaceId, req.query);
      if (req.path.endsWith('/data')) res.json(report);
      else res.render('analytics', { report, devices: store.analytics.devices(currentUser(res).workspaceId) });
    } catch (error) {
      if (error instanceof RegistryError) res.status(error.status).json({ error: error.message });
      else next(error);
    }
  });
  app.get('/devices/:id/data', (req, res, next) => {
    try {
      const workspaceId = currentUser(res).workspaceId;
      const history = store.analytics.history(workspaceId, req.params.id, req.query);
      // Explicit device pages also show an empty real-data view for demo devices.
      let report: ReturnType<typeof store.analytics.report> | null = null;
      let summaryNotice = 'No device-reported observations for this demo device. Choose Simulated to inspect its demo history.';
      if (!(history.filters.source === 'device' && store.analytics.isDemo(req.params.id))) {
        try { report = store.analytics.report(workspaceId, history.filters); }
        catch (error) {
          if (!(error instanceof RegistryError) || error.status !== 422) throw error;
          summaryNotice = 'Period summary unavailable for this range. Choose a shorter date range; transaction history remains available below.';
        }
      }
      const pageUrl = (page: number) => {
        const query = new URLSearchParams({ from: history.filters.from, to: history.filters.to, source: history.filters.source, currency: history.filters.currency, period: history.filters.period, page: String(page) });
        return `/devices/${encodeURIComponent(req.params.id)}/data?${query}`;
      };
      res.render('devices/data', { history, report, pageUrl, summaryNotice });
    } catch (error) {
      if (error instanceof RegistryError) res.status(error.status).send(error.message);
      else next(error);
    }
  });
  app.get('/mqtt/activity', (_req, res) => res.json({ entries: store.telemetry.traffic(currentUser(res).workspaceId) }));
  installOrderRoutes(app, store, photoSigner, photoReader, photoDeleter);
  app.get('/', (_req,res)=> {
    const workspaceId=currentUser(res).workspaceId;
    res.render('index',{deviceCount:store.devices.list(workspaceId).length,locationCount:store.devices.locations(workspaceId).length});
  });
  app.get('/audit', requireAdmin, (_req, res) => res.render('audit', { entries: store.audit(currentUser(res).workspaceId) }));
  app.use((_, res) => res.status(404).send('Page not found. <a href="/">Return to dashboard</a>'));
  const onError: ErrorRequestHandler = (error: unknown, _req, res, _next) => {
    console.error(error instanceof Error ? error.message : String(error));
    res.status(500).send('Unable to complete the request. Please try again.');
  };
  app.use(onError);
  return app;
}
