import { decodeData } from '@dexwallet/api-client';
import type { BusinessRecord, BusinessRecordsData, BusinessRecordsRequestParams } from '@dexwallet/api-contract/platform';
import { userRequest } from './account';
import { ENTRY_PAGE_SIZE, recordLabels } from './entries';

export type RecordScope = 'account' | 'chain' | 'payments';
export const businessStatuses = ['processing', 'completed', 'failed', 'cancelled'] as const;
const orderId = /^[0-9a-f]{32}$/;
const publicId = /^0\d{16,19}$/;
const assetId = /^(solana-devnet|base-sepolia|tron-nile|ton-testnet):[a-zA-Z0-9:_-]+$/;
const types: ReadonlySet<BusinessRecord['businessType']> = new Set([
  'transfer', 'reward_transfer', 'payment', 'combined_return', 'reward', 'point_draw', 'withdrawal', 'deposit',
]);

export function businessRecords(scope: RecordScope, status: string, businessIdx: string, before: string, signal: AbortSignal) {
  const request: BusinessRecordsRequestParams = { scope, status, businessIdx, before, limit: ENTRY_PAGE_SIZE };
  const params = new URLSearchParams({ scope, limit: String(request.limit) });
  if (status) params.set('status', status);
  if (businessIdx) params.set('businessIdx', businessIdx);
  if (before) params.set('before', before);
  return userRequest(`/v1/user/business-records?${params}`, value => {
    const page = decodeData<BusinessRecordsData>(value);
    if (!Array.isArray(page.items) || typeof page.nextCursor !== 'string' ||
        (page.nextCursor && (!page.items.length || page.nextCursor === before))) throw new TypeError('Invalid business record page');
    for (const row of page.items) {
      if (!row || !types.has(row.businessType) || !businessStatuses.includes(row.status) ||
          typeof row.createdAt !== 'string' || !Number.isFinite(Date.parse(row.createdAt)) ||
          typeof row.amountUsd !== 'string' || !/^(0|[1-9]\d*)\.\d{2}$/.test(row.amountUsd) ||
          (row.points !== undefined && (typeof row.points !== 'string' || !/^[1-9]\d*$/.test(row.points))) ||
          typeof row.businessIdx !== 'string' || (status && row.status !== status) ||
          (businessIdx && row.businessIdx !== businessIdx)) throw new TypeError('Invalid business record');
      recordLabels(row.businessType, row.counterpartyNickname, row.taskTitle);
      const deposit = row.businessType === 'deposit';
      const payment = row.businessType === 'payment';
      const returned = row.businessType === 'combined_return';
      const chain = deposit || row.businessType === 'withdrawal' || (payment && (scope === 'chain' ||
        (scope === 'payments' && import.meta.env.NATIVE_APP && row.assetId !== undefined)));
      if ((scope === 'payments' && (row.incoming || (!payment && row.businessType !== 'transfer'))) ||
          (scope === 'chain' && !chain && !returned) ||
          (returned && row.status !== 'processing' && row.status !== 'completed') ||
          (chain ? typeof row.assetId !== 'string' || !assetId.test(row.assetId) : row.assetId !== undefined) ||
          (deposit ? scope !== 'chain' || !orderId.test(row.businessIdx) || typeof row.quoteIdx !== 'string' || !orderId.test(row.quoteIdx) : !publicId.test(row.businessIdx)) ||
          (payment || returned ? typeof row.merchantOrderToken !== 'string' || !orderId.test(row.merchantOrderToken) : row.merchantOrderToken !== undefined) ||
          (row.incoming !== undefined && (row.businessType !== 'transfer' || typeof row.incoming !== 'boolean')) ||
          (row.forOther !== undefined && (!deposit || typeof row.forOther !== 'boolean'))) throw new TypeError('Invalid record destination');
    }
    return page;
  }, { signal });
}
