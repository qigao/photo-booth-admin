import type { SimulationService } from './devices/simulation.js';
import { randomUUID } from 'node:crypto';
import type { Express } from 'express';
import { currentUser } from './auth.js';
import { requirePermission } from './access.js';
import { RegistryError } from './devices/types.js';
import type { PlatformStore } from './store.js';
import type { User } from './types.js';
import type { WorkflowSummary } from './order-workflows.js';
import {workflowActionEligibility, refundSafetyBlock} from './order-action-eligibility.js';
import {orderNextStep} from './order-next-step.js';

function responsibilityLocals(store: PlatformStore, actor: User, selected: WorkflowSummary | null, simulation?: SimulationService) {
  if (!selected) return { responsibility: null, responsibilityCandidates: [], assignmentDraft: null, actorLabels: {}, commands: [], actionEligibility: {}, nextStep: null };
  const id = selected.orderId, responsibility = store.orderResponsibility.view(actor, id);
  const commands = store.telemetry.commands(actor.workspaceId, selected.deviceId).filter(command=>command.orderId===id);
  const actorIds = [
    ...commands.map(command=>command.actorId),
    ...selected.channelPayments.map(payment=>payment.actorId),
    ...selected.refunds.flatMap(refund=>[refund.requesterId,refund.approverId]),
    ...selected.timeline.map(item=>item.actorId),
    ...(selected.print?.attempts.map(attempt=>attempt.actorId)??[]),
    ...responsibility.history.flatMap(event=>[event.actorId,event.assigneeId,event.previousAssigneeId]),
  ].filter((id):id is string=>typeof id==='string');
  const actionEligibility=workflowActionEligibility(store,actor,selected,simulation?.status(selected.deviceId).running===true);
  const refundBlockedReason=refundSafetyBlock(store,actor,id);
  const nextStep=orderNextStep({summary:selected,actorId:actor.id,actions:actionEligibility,refundBlockedReason});
  return { actionEligibility, nextStep, responsibility, responsibilityCandidates: store.can(actor, 'order.manage', selected.locationId) ? store.orderResponsibility.candidates(actor, id) : [], assignmentDraft: null,
    actorLabels: store.orderResponsibility.actorLabels(actor,id,actorIds), commands, refundBlockedReason };
}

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
      res.render('orders/operations', { ...responsibilityLocals(store, actor, selected, simulation), result, selected, selectors: store.workflows.selectors(actor.workspaceId, scope), filters: req.query, filterQuery: queueQuery(req.query), requestKey: randomUUID(), error: null, device: selected ? store.devices.get(actor.workspaceId, selected.deviceId) : null });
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
      if (['approve', 'reject', 'simulate-refund', 'compensate'].includes(String(req.params.action)) && !summary.refunds.some(refund => refund.id === refundId)) throw new RegistryError(404, 'Refund not found');
      switch (req.params.action) {
        case 'assign':
          store.orderResponsibility.assign(actor, id, {
            assigneeId: req.body.assigneeId === '' ? null : req.body.assigneeId,
            expectedRevision: typeof req.body.expectedRevision === 'string' && /^\d+$/.test(req.body.expectedRevision) ? Number(req.body.expectedRevision) : NaN,
            requestKey: req.body.requestKey, reason: req.body.reason,
          }); break;
        case 'print-plan':
          store.printJobs.plan(actor,id,Number(req.body.copies),req.body.reason);break;
        case 'print-remaining':
          store.printJobs.retry(actor,id,req.body.requestKey,req.body.reason);break;
        case 'retry-upload': case 'reprint':
          store.telemetry.fulfillmentCommand(actor, id, req.params.action, req.body.requestKey, req.body.reason, Date.now(), simulation?.status(summary.deviceId).running === true); break;
        case 'request-refund':
          store.workflows.requestRefund(actor, id, { requestKey: req.body.requestKey, amountMinor: Number(req.body.amountMinor), reason: req.body.reason }); break;
        case 'request-early-refund':
          store.workflows.requestRefund(actor, id, { requestKey: req.body.requestKey, amountMinor: Number(req.body.amountMinor), reason: req.body.reason, early: true }); break;
        case 'approve': case 'reject':
          store.workflows.approveRefund(actor, refundId, req.params.action === 'approve', req.body.reason, { acceptEarly: req.body.acceptEarly === 'yes' }); break;
        case 'simulate-payment':
          store.workflows.simulatePayment(actor, id, { requestKey: req.body.requestKey }); break;
        case 'simulate-refund':
          store.workflows.processSimulatedRefund(actor, refundId, req.body.result); break;
        case 'compensate':
          store.printJobs.createCompensation(actor, id, refundId, req.body.requestKey, req.body.reason); break;
        default: throw new RegistryError(404, 'Operation not found');
      }
      // An action can remove the last row of a page. Keep filters, restart pagination.
      res.redirect(303, `/orders/operations/${encodeURIComponent(id)}${queueQuery({ ...req.query, page: undefined })}`);
    } catch (error) {
      if (error instanceof RegistryError && [409, 422].includes(error.status)) {
        try {
          const actor = currentUser(res), scope = store.scope(actor, 'order.read');
          const id = String(req.params.orderId);
          store.orders.get(actor.workspaceId, id, scope);
          const selected = store.workflows.summary(actor.workspaceId, id), filters = { ...req.query };
          let result;
          try { result = store.workflows.list(actor.workspaceId, queueFilters(filters), scope); }
          catch (listError) {
            if (!(listError instanceof RegistryError) || listError.message !== 'Exception page out of range') throw listError;
            delete filters.page;
            result = store.workflows.list(actor.workspaceId, queueFilters(filters), scope);
          }
          res.status(error.status).render('orders/operations', {
            ...responsibilityLocals(store, actor, selected, simulation),
            assignmentDraft: req.params.action === 'assign' ? {
              assigneeId: typeof req.body.assigneeId === 'string' ? req.body.assigneeId.slice(0,200) : '',
              reason: typeof req.body.reason === 'string' ? req.body.reason.slice(0,500) : '',
            } : null,
            result, selected, selectors: store.workflows.selectors(actor.workspaceId, scope), filters, filterQuery: queueQuery(filters),
            requestKey: req.params.action !== 'assign' && typeof req.body.requestKey === 'string' ? req.body.requestKey : randomUUID(), error: error.message,
            device: store.devices.get(actor.workspaceId, selected.deviceId),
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
