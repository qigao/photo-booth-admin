import { configuredMiniappAuth, type MiniappAuth } from './miniapp-auth.js';
import { installMiniappRoutes } from './miniapp-routes.js';
import { installCustomerPrintRoutes, installPrintSettingsRoutes } from './customer-print-routes.js';
import { installEventRoutes, eventSnapshot } from './event-center.js';
import {installAuditRoutes} from './audit-routes.js';
import { validatePublicOrigin } from './deployment.js';
import { installDealerHomeRoutes } from './dealer-home-routes.js';
import { installBusinessAnalysisRoutes } from './business-analysis-routes.js';
import { HealthMonitor } from './health.js';
import { installPublicHealth, installPrivateHealth } from './health-routes.js';
import { installServiceCenterRoutes } from './service-center-routes.js';
import { installPhotoClaimRoutes } from './photo-claim-routes.js';
import { installPhotoDeliveryAdminRoutes } from './photo-delivery-admin-routes.js';
import { Thumbnails } from './thumbnails.js';
import { sharePhotoReads } from './photo-reads.js';
import { installConfigurationRoutes } from './configuration-routes.js';
import { installSuppliesRoutes } from './supplies-routes.js';
import { installDeviceLifecycleRoutes } from './device-lifecycle-routes.js';
import { installOperationsRoutes } from './operations-routes.js';
import { installSettlementRoutes } from './settlement-routes.js';
import { installWorkflowRoutes } from './workflow-routes.js';
import { installOrderRoutes } from './order-routes.js';
import { installMemberRoutes } from './member-routes.js';
import { installPlatformRoutes } from './platform-routes.js';
import { configuredPhotoSigner, configuredPhotoReader, configuredPhotoDeleter, type PhotoSigner, type PhotoReader, type PhotoDeleter } from './order-photos.js';
import { RegistryError } from './devices/types.js';
import type { SimulationService } from './devices/simulation.js';
import express from 'express';
import type { ErrorRequestHandler } from 'express';
import { join } from 'node:path';
import { PlatformStore } from './store.js';
import { booths } from './booths.js';
import { requirePermission } from './access.js';
import { installAuth, currentUser } from './auth.js';
import { legacyRoot, root } from './paths.js';
import { installDeviceRoutes } from './devices/routes.js';

export interface AppOptions { miniappAuth?:MiniappAuth; store: PlatformStore; health?:HealthMonitor; secureCookies?: boolean; publicOrigin?: string; simulation?: SimulationService; photoSigner?: PhotoSigner; photoReader?: PhotoReader; photoDeleter?: PhotoDeleter; }

export function createApp({ store, health, miniappAuth=configuredMiniappAuth(), secureCookies = false, publicOrigin, simulation, photoSigner = configuredPhotoSigner(), photoReader = configuredPhotoReader(), photoDeleter = configuredPhotoDeleter() }: AppOptions) {
  validatePublicOrigin(publicOrigin, secureCookies);
  if (photoReader) photoReader = sharePhotoReads(photoReader);
  const app = express();
  const healthMonitor=health??new HealthMonitor({database:()=>store.databaseHealth(),payment:()=> 'unconfigured'});
  const thumbnails=photoReader?new Thumbnails(photoReader):undefined;
  const deleting=new Set<string>();
  store.orders.setPhotoInvalidator(key=>thumbnails?.invalidate(key));
  app.disable('x-powered-by');
  app.set('publicOrigin', publicOrigin);
  app.set('view engine', 'ejs'); app.set('views', join(legacyRoot, 'views'));
  // Authenticate and scope-check before accepting a larger private ticket attachment.
  app.post('/operations/tickets/:id/attachments', (req, res, next) => {
    res.set('Cache-Control', 'no-store').set('X-Content-Type-Options', 'nosniff');
    const token = (req.headers.cookie ?? '').split(';').map(value => value.trim()).find(value => value.startsWith('frame_session='))?.slice(14) ?? '';
    const actor = store.session(token)?.user;
    if (!actor || actor.mustChangePassword) { res.status(401).send('Sign in required'); return; }
    try {
      const ticket = store.operations.ticket(actor.workspaceId, String(req.params.id), store.scope(actor, 'ticket.update'));
      if (!ticket) throw new RegistryError(404, 'Ticket not found');
      store.authorize(actor, 'ticket.update', ticket.locationId);
      if (!store.consumeLimit(`ticket-attachment:${actor.id}`, 20, 60_000)) { res.status(429).send('Try again in a minute'); return; }
      next();
    } catch (error) {
      if (error instanceof RegistryError) res.status(error.status).send(error.message);
      else next(error);
    }
  }, express.urlencoded({ extended: false, limit: '9mb' }));
  app.use(express.urlencoded({ extended: false, limit: '12kb' }));
  app.use((req, res, next) => {
    res.set('X-Content-Type-Options', 'nosniff');
    res.set('X-Frame-Options', 'DENY');
    next();
  });
  app.use('/assets', express.static(join(legacyRoot, 'public')));
  installPublicHealth(app,healthMonitor);
  app.get('/vendor/echarts.js', (_, res) => res.sendFile(join(root, 'node_modules/echarts/dist/echarts.min.js')));
  app.get('/vendor/htmx.js', (_, res) => res.sendFile(join(root, 'node_modules/htmx.org/dist/htmx.min.js')));
  app.get('/vendor/alpine-ajax.js', (_, res) => res.sendFile(join(root, 'node_modules/@imacrayon/alpine-ajax/dist/cdn.min.js')));
  app.get('/vendor/alpine.js', (_, res) => res.sendFile(join(root, 'node_modules/alpinejs/dist/cdn.min.js')));
  app.use('/vendor/leaflet', express.static(join(root, 'node_modules/leaflet/dist')));
  installMiniappRoutes(app,store,miniappAuth,photoSigner);
  installPhotoClaimRoutes(app,store,photoSigner,photoReader,thumbnails);
  installCustomerPrintRoutes(app,store,photoSigner,photoReader,secureCookies,req=>{
    const authorization=req.get('authorization')??'';
    if(authorization.length>1024||!/^Basic [A-Za-z0-9+/]+={0,2}$/.test(authorization))throw new RegistryError(401,'Device authentication required');
    const decoded=Buffer.from(authorization.slice(6),'base64').toString('utf8'),separator=decoded.indexOf(':');
    if(separator<1)throw new RegistryError(401,'Device authentication required');
    const id=decoded.slice(0,separator),password=decoded.slice(separator+1);
    if(!store.consumeLimit(`device-material-auth:${id}`,60,60000))throw new RegistryError(429,'Please try again later');
    const lease=simulation?.authenticate(id,password),device=lease?.device??store.devices.authenticate(id,password);
    if(!device)throw new RegistryError(401,'Device authentication required');
    return {device,source:lease||store.analytics.isDemo(device.id)||device.firmwareVersion?.startsWith('sim-')?'simulation':'device'};
  });
  installAuth(app, store, { secureCookies, publicOrigin });
  installPrintSettingsRoutes(app,store);
  app.use((req,res,next)=>{
    const displaySource=process.env.FRAME_DATA_SOURCE==='simulation'?'simulation':'device';
    res.locals.displaySource=displaySource;
    if(displaySource==='simulation' && req.query.source===undefined){Object.defineProperty(req,'query',{value:{...req.query,source:displaySource},configurable:true});}
    next();
  });
  installPrivateHealth(app,store,healthMonitor);
  installPhotoDeliveryAdminRoutes(app,store,async(actor,orderId,revision)=>{
    if(!photoDeleter)throw new RegistryError(503,'Photo deletion is not configured');
    const lock=`${actor.workspaceId}:${orderId}`;if(deleting.has(lock))throw new RegistryError(409,'Collection deletion is in progress');deleting.add(lock);
    try{
      const order=store.photoDelivery.beginCleanup(actor,orderId,revision);
      for(let index=0;index<order.photos.length;index++) {
        if(order.photoStates[index]==='deleted')continue;
        store.authorize(actor,'photo.delete',order.locationId);
        const {key}=store.orders.photo(actor.workspaceId,orderId,index,true);
        await photoDeleter(key);store.orders.finishDelete(actor,orderId,index);
      }
      store.orders.finishCollectionDelete(actor,orderId);
      return store.orders.get(actor.workspaceId,orderId);
    }catch(error){
      if(error instanceof RegistryError)throw error;
      store.recordAudit(actor,'photo.retention.cleanup_failed',orderId,'pending retry');
      throw new RegistryError(503,'Cleanup interrupted. Deleted photos stay unavailable; retry the pending collection.');
    }finally{deleting.delete(lock);}
  });
  installMemberRoutes(app, store);
  installPlatformRoutes(app, store);
  app.use((req, res, next) => {
    res.locals.mapModels = booths.map(booth => booth.name);
    res.locals.mapTileUrl = process.env.FRAME_MAP_TILE_URL || 'https://tile.openstreetmap.org/{z}/{x}/{y}.png';
    res.locals.mapAttribution = process.env.FRAME_MAP_ATTRIBUTION || '&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors';
    next();
  });
  installEventRoutes(app, store);
  installDealerHomeRoutes(app, store);
  installBusinessAnalysisRoutes(app, store);
  installServiceCenterRoutes(app, store);
  installConfigurationRoutes(app, store);
  installSuppliesRoutes(app, store);
  installDeviceLifecycleRoutes(app, store);
  installDeviceRoutes(app, store, simulation);
  app.get(['/analytics', '/analytics/data'], requirePermission(store,'analytics.read'), (req, res, next) => {
    try {
      const report = store.analytics.report(currentUser(res).workspaceId, {...req.query,source:req.query.source??'device'}, Date.now(), store.scope(currentUser(res),'analytics.read'));
      if (req.path.endsWith('/data')) res.json(report);
      else res.render('analytics', { report, devices: store.analytics.devices(currentUser(res).workspaceId, store.scope(currentUser(res),'analytics.read')) });
    } catch (error) {
      if (error instanceof RegistryError) res.status(error.status).json({ error: error.message });
      else next(error);
    }
  });
  app.get('/devices/:id/data', requirePermission(store,'analytics.read'), (req, res, next) => {
    try {
      const workspaceId = currentUser(res).workspaceId;
      const history = store.analytics.history(workspaceId, String(req.params.id), req.query, Date.now(), store.scope(currentUser(res),'analytics.read'));
      // Explicit device pages also show an empty real-data view for demo devices.
      let report: ReturnType<typeof store.analytics.report> | null = null;
      let summaryNotice = 'No observations are available for this device.';
      if (!(history.filters.source === 'device' && store.analytics.isDemo(String(req.params.id)))) {
        try { report = store.analytics.report(workspaceId, history.filters, Date.now(), store.scope(currentUser(res),'analytics.read')); }
        catch (error) {
          if (!(error instanceof RegistryError) || error.status !== 422) throw error;
          summaryNotice = 'Period summary unavailable for this range. Choose a shorter date range; transaction history remains available below.';
        }
      }
      const pageUrl = (page: number) => {
        const query = new URLSearchParams({ from: history.filters.from, to: history.filters.to, source: history.filters.source, currency: history.filters.currency, period: history.filters.period, page: String(page) });
        return `/devices/${encodeURIComponent(String(req.params.id))}/data?${query}`;
      };
      res.render('devices/data', { history, report, pageUrl, summaryNotice });
    } catch (error) {
      if (error instanceof RegistryError) res.status(error.status).send(error.message);
      else next(error);
    }
  });
  app.get('/mqtt/activity', requirePermission(store,'mqtt.read'), (_req, res) => res.json({ entries: store.telemetry.traffic(currentUser(res).workspaceId).filter(entry => { const d=store.devices.get(currentUser(res).workspaceId,entry.deviceId); return d && store.can(currentUser(res),'mqtt.read',d.locationId) && (!['order','payment','refund'].includes(entry.type) || store.can(currentUser(res),'analytics.read',d.locationId)); }) }));
  installOperationsRoutes(app, store);
  installSettlementRoutes(app, store);
  installWorkflowRoutes(app, store, simulation);
  installOrderRoutes(app, store, photoSigner, photoReader, photoDeleter,thumbnails,deleting);
  app.get('/', (_req,res)=> {
    const workspaceId=currentUser(res).workspaceId;
    const actor=currentUser(res), snapshot=eventSnapshot(store,actor);
    res.set('Cache-Control','no-store').render('index',{snapshot});
  });
  installAuditRoutes(app,store);
  app.use((_, res) => res.status(404).send('Page not found. <a href="/">Return to dashboard</a>'));
  const onError: ErrorRequestHandler = (error: unknown, _req, res, _next) => {
    console.error(error instanceof Error ? error.message : String(error));
    res.status(500).send('Unable to complete the request. Please try again.');
  };
  app.use(onError);
  return app;
}
