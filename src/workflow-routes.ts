import type { SimulationService } from './devices/simulation.js';
import { randomUUID } from 'node:crypto';
import type { Express } from 'express';
import { currentUser } from './auth.js';
import { requirePermission } from './access.js';
import { RegistryError } from './devices/types.js';
import type { PlatformStore } from './store.js';

function queueFilters(query: Record<string, unknown>): Record<string, unknown> {
  const filters = { ...query };
  for (const field of ['from', 'to']) {
    const value = filters[field];
    if (value === '') delete filters[field];
    else if (typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value)) filters[field] = String(Date.parse(`${value}T${field === 'to' ? '23:59:59.999' : '00:00:00'}+08:00`));
  }
  return filters;
}

function queueQuery(query: Record<string, unknown>): string {
  const entries = Object.entries(query).filter((entry): entry is [string, string] =>
    ['type', 'source', 'locationId', 'deviceId', 'from', 'to', 'page'].includes(entry[0]) && typeof entry[1] === 'string');
  const value = new URLSearchParams(entries).toString();
  return value ? `?${value}` : '';
}

export function installWorkflowRoutes(app: Express, store: PlatformStore, simulation?: SimulationService): void {
  app.get(['/orders/operations', '/orders/operations/:orderId'], requirePermission(store, 'order.read'), (req, res, next) => {
    try {
      const actor = currentUser(res), scope = store.scope(actor, 'order.read');
      const id = req.params.orderId ? String(req.params.orderId) : undefined;
      if (id) store.orders.get(actor.workspaceId, id, scope);
      const selected = id ? store.workflows.summary(actor.workspaceId, id) : null;
      const filters = queueFilters(req.query);
      const result = store.workflows.list(actor.workspaceId, filters, scope);
      res.render('orders/operations', { result, selected, selectors: store.workflows.selectors(actor.workspaceId, scope), filters: req.query, filterQuery: queueQuery(req.query), requestKey: randomUUID(), error: null, device: selected ? store.devices.get(actor.workspaceId, selected.deviceId) : null, commands: selected ? store.telemetry.commands(actor.workspaceId, selected.deviceId).filter(command=>command.orderId===selected.orderId) : [] });
    } catch (error) {
      if (error instanceof RegistryError) res.status(error.status).send(error.message);
      else next(error);
    }
  });

  app.post('/orders/operations/:orderId/:action', requirePermission(store, 'order.read'), (req, res, next) => {
    try {
      const actor = currentUser(res), id = String(req.params.orderId);
      store.orders.get(actor.workspaceId, id, store.scope(actor, 'order.read'));
      const summary = store.workflows.summary(actor.workspaceId, id);
      const refundId = typeof req.body.refundId === 'string' ? req.body.refundId : '';
      if (['approve', 'reject', 'simulate-refund'].includes(String(req.params.action)) && !summary.refunds.some(refund => refund.id === refundId)) throw new RegistryError(404, 'Refund not found');
      switch (req.params.action) {
        case 'print-plan':
          store.printJobs.plan(actor,id,Number(req.body.copies),req.body.reason);break;
        case 'print-remaining':
          store.printJobs.retry(actor,id,req.body.requestKey,req.body.reason);break;
        case 'retry-upload': case 'reprint':
          store.telemetry.fulfillmentCommand(actor, id, req.params.action, req.body.requestKey, req.body.reason, Date.now(), simulation?.status(summary.deviceId).running === true); break;
        case 'request-refund':
          store.workflows.requestRefund(actor, id, { requestKey: req.body.requestKey, amountMinor: Number(req.body.amountMinor), reason: req.body.reason }); break;
        case 'approve': case 'reject':
          store.workflows.approveRefund(actor, refundId, req.params.action === 'approve', req.body.reason); break;
        case 'simulate-payment':
          store.workflows.simulatePayment(actor, id, { requestKey: req.body.requestKey }); break;
        case 'simulate-refund':
          store.workflows.processSimulatedRefund(actor, refundId, req.body.result); break;
        default: throw new RegistryError(404, 'Operation not found');
      }
      // An action can remove the last row of a page. Keep filters, restart pagination.
      res.redirect(303, `/orders/operations/${encodeURIComponent(id)}${queueQuery({ ...req.query, page: undefined })}`);
    } catch (error) {
      if (error instanceof RegistryError && [409, 422].includes(error.status)) {
        try {
          const actor = currentUser(res), scope = store.scope(actor, 'order.read');
          const id = String(req.params.orderId);
          const selected = store.workflows.summary(actor.workspaceId, id), filters = { ...req.query };
          let result;
          try { result = store.workflows.list(actor.workspaceId, queueFilters(filters), scope); }
          catch (listError) {
            if (!(listError instanceof RegistryError) || listError.message !== 'Exception page out of range') throw listError;
            delete filters.page;
            result = store.workflows.list(actor.workspaceId, queueFilters(filters), scope);
          }
          res.status(error.status).render('orders/operations', {
            result, selected, selectors: store.workflows.selectors(actor.workspaceId, scope), filters, filterQuery: queueQuery(filters),
            requestKey: typeof req.body.requestKey === 'string' ? req.body.requestKey : randomUUID(), error: error.message,
            device: store.devices.get(actor.workspaceId, selected.deviceId),
            commands: store.telemetry.commands(actor.workspaceId, selected.deviceId).filter(command=>command.orderId===id),
          });
        } catch (renderError) {
          if (renderError instanceof RegistryError) res.status(renderError.status).send(renderError.message);
          else next(renderError);
        }
      } else if (error instanceof RegistryError) res.status(error.status).send(error.message);
      else next(error);
    }
  });
}
