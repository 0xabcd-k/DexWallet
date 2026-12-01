import { decodeData } from '@dexwallet/api-client';
import type { PendingDeposit, PendingDepositsData } from '@dexwallet/api-contract/platform';
import { userRequest } from './account';

const depositId = /^[0-9a-f]{32}$/;
const states: ReadonlySet<PendingDeposit['state']> = new Set([
  'awaiting_signature', 'accepted', 'signed', 'submitted', 'review', 'finalized', 'failed',
]);

export function pendingDeposits(before: string, signal: AbortSignal) {
  const path = '/v1/user/pending-deposits' + (before ? '?' + new URLSearchParams({ before }) : '');
  return userRequest(path, raw => {
    const page = decodeData<PendingDepositsData>(raw);
    if (!Array.isArray(page.items) || (page.nextCursor !== undefined && !depositId.test(page.nextCursor))) {
      throw new TypeError('Invalid pending deposit page');
    }
    for (const row of page.items) {
      if (!row || !depositId.test(row.quoteIdx) || !depositId.test(row.orderIdx) || typeof row.assetId !== 'string' || !row.assetId ||
          typeof row.targetUsd !== 'string' || !/^(0|[1-9]\d*)\.\d{2}$/.test(row.targetUsd) ||
          !states.has(row.state) || !Number.isSafeInteger(row.confirmedAt) || !Number.isFinite(new Date(row.confirmedAt).getTime())) {
        throw new TypeError('Invalid pending deposit');
      }
    }
    return page;
  }, { signal });
}
