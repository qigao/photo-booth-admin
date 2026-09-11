import { createHash } from 'node:crypto';
import { RegistryError } from './devices/types.js';

export const paymentProviders = ['alipay', 'wechat', 'paypal'] as const;
export type PaymentProvider = typeof paymentProviders[number];

// A stable backend choice keeps retries/restarts on the same channel. These IDs
// are simulation identifiers, never merchant credentials or real provider IDs.
export function simulatedPaymentChannel(workspaceId: string, orderId: string, input?: unknown) {
  const provider = input === undefined
    ? paymentProviders[createHash('sha256').update(orderId).digest()[0]! % paymentProviders.length]!
    : input;
  if (typeof provider !== 'string' || !paymentProviders.includes(provider as PaymentProvider))
    throw new RegistryError(422, 'Invalid payment provider');
  const merchantId = `sim-merchant:${provider}:${createHash('sha256').update(workspaceId).digest('hex')}`;
  return { provider: provider as PaymentProvider, merchantId };
}
