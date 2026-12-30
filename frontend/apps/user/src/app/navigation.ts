import { isRecord } from '@dexwallet/api-client';
export function safeDestination(value: unknown, fallback = '/wallet'): string {
  if (typeof value !== 'string' || !/^\/(?!\/)/.test(value) || /[\\\r\n#]/.test(value)) return fallback;
  const path = value.split('?')[0];
  if (import.meta.env.NATIVE_APP && ['/wallet-connections', '/local-wallets', '/chain-assets', '/chain-transfer', '/sol-surplus'].includes(path ?? '')) return value;
  if (/^\/checkout\/[a-f0-9]{32}$/.test(value)) return value;
  if (/^\/(transfers|tasks|task-invitations|withdrawals|reward-transfers)\/0\d{16,19}$/.test(path ?? '')) return value;
  return ['/tasks', '/draws', '/draw-history', '/reward-transfers', '/reward-transfer-history', '/invitations', '/pay', '/receive', '/balance', '/wallet', '/rewards', '/records', '/holds', '/account', '/identities', '/settings', '/__dev'].includes(path ?? '') ? value : fallback;
}
export function safeReturn(state: unknown, fallback = '/wallet'): string {
  const target = safeDestination(isRecord(state) ? state.from : undefined, fallback);
  return target.split('?')[0] === '/settings' ? fallback : target;
}
