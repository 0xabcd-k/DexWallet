import type { Location } from 'react-router';
import { isRecord } from '@dexwallet/api-client';

// A child opened from a list needs the list's own origin when Back replaces the current route.
export function pageOrigin({ pathname, search, state }: Location) {
  return { from: pathname + search, returnState: state };
}

export function safeDestination(value: unknown, fallback = '/wallet'): string {
  if (typeof value !== 'string' || !/^\/(?!\/)/.test(value) || /[\\\r\n#]/.test(value)) return fallback;
  const path = value.split('?')[0];
  if (import.meta.env.NATIVE_APP) {
    if (value === '/balance/withdraw') return value;
    if (['/wallet-connections', '/local-wallets', '/chain-assets', '/chain-transfer', '/sol-surplus', '/sol-supplements'].includes(path ?? '')) return value;
    if (/^\/chain-deposits\/(solana-devnet|base-sepolia|tron-nile|ton-testnet)\/[a-f0-9]{32}\/[a-f0-9]{32}$/.test(value)) return value;
  }
  if (/^\/checkout\/[a-f0-9]{32}(?:\?view=returns)?$/.test(value)) return value;
  if (/^\/(transfers|tasks|task-invitations|task-completions|withdrawals|reward-transfers|reward-grants|draws)\/0\d{16,19}$/.test(path ?? '')) return value;
  return ['/tasks', '/task-completions', '/draws', '/draw-history', '/reward-transfers', '/reward-transfer-history', '/invitations', '/pay', '/receive', '/balance', '/wallet', '/rewards', '/records', '/holds', '/account', '/identities', '/settings', '/__dev'].includes(path ?? '') ? value : fallback;
}
export function safeReturn(state: unknown, fallback = '/wallet'): string {
  const target = safeDestination(isRecord(state) ? state.from : undefined, fallback);
  return target.split('?')[0] === '/settings' ? fallback : target;
}
