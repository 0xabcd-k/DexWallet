import { isRecord, type Decoder } from '@dexwallet/api-client';
import type { AccountEntry, AccountEntriesData, AccountEntriesRequestParams } from '@dexwallet/api-contract/platform';
import { AccountKind } from './balances';
import { userRequest } from './account';

// Keep aligned with AccountEntriesRequest's default in platform.api.
export const ENTRY_PAGE_SIZE = 20;
const usdAmount = /^(0|[1-9]\d{0,17})\.\d{2}$/;
const pointsAmount = /^(0|[1-9]\d{0,17})$/;

export function recordLabels(type: string, nickname: unknown, task: unknown) {
  const labels: Pick<AccountEntry, 'counterpartyNickname' | 'taskTitle'> = {};
  if (nickname !== undefined) {
    if (type !== 'transfer' || typeof nickname !== 'string') throw new TypeError('Invalid counterparty nickname');
    labels.counterpartyNickname = nickname;
  }
  if (task !== undefined) {
    if (type !== 'reward' || typeof task !== 'string') throw new TypeError('Invalid reward title');
    labels.taskTitle = task;
  }
  return labels;
}

export const combinedPrincipals = new Set(['combined_sol_principal', 'combined_base_principal', 'combined_ton_principal']);

export const decodeEntries: Decoder<AccountEntriesData> = value => {
  if (!isRecord(value) || !isRecord(value.data) || !Array.isArray(value.data.entries) || typeof value.data.nextCursor !== 'string') throw new TypeError('Missing statement page');
  const entries = value.data.entries.map((item: unknown): AccountEntry => {
    if (!isRecord(item)) throw new TypeError('Invalid entry');
    const { idx, voucherIdx, businessType, businessIdx, action, kind, unit, direction, amount, balanceAfter, balancePart, activity, createdAt } = item;
    if (typeof idx !== 'string' || !idx || typeof voucherIdx !== 'string' || typeof businessType !== 'string' ||
        typeof businessIdx !== 'string' || typeof action !== 'string' || typeof kind !== 'string' || typeof unit !== 'string' ||
        (balancePart !== 'available' && balancePart !== 'held') || (activity !== 'posted' && activity !== 'held' && activity !== 'consumed' && activity !== 'released') || (direction !== 'in' && direction !== 'out') || typeof amount !== 'string' || typeof balanceAfter !== 'string' ||
        typeof createdAt !== 'string' || !Number.isFinite(Date.parse(createdAt))) throw new TypeError('Invalid entry fields');
    const points = kind === AccountKind.points;
    if (!points && kind !== AccountKind.usd && kind !== AccountKind.reward) throw new TypeError('Unknown account kind');
    const pattern = points ? pointsAmount : usdAmount;
    if (unit !== (points ? 'POINT' : 'USD') || !pattern.test(amount) || !/[1-9]/.test(amount) || !pattern.test(balanceAfter)) throw new TypeError('Invalid entry amount or unit');
    if ((balancePart === 'held' && (kind !== AccountKind.usd || activity !== 'consumed')) || (activity === 'consumed' && (balancePart !== 'held' || direction !== 'out')) || (activity === 'held' && direction !== 'out') || (activity === 'released' && direction !== 'in') || (activity !== 'posted' && kind !== AccountKind.usd)) throw new TypeError('Invalid hold activity');
    const entry: AccountEntry = { idx, voucherIdx, businessType, businessIdx, action, kind, unit, direction, amount, balanceAfter, balancePart, activity, createdAt };
    if (item.merchantOrderToken !== undefined) {
      const releasedPrincipal = activity === 'released' && combinedPrincipals.has(businessType);
      if (!(releasedPrincipal || businessType === 'payment' && direction === 'out' || (businessType === 'merchant_refund' || businessType === 'merchant_sol_refund' || businessType === 'merchant_base_refund' || businessType === 'merchant_ton_refund') && direction === 'in') || typeof item.merchantOrderToken !== 'string' || !/^[0-9a-f]{32}$/.test(item.merchantOrderToken)) throw new TypeError('Invalid merchant receipt');
      entry.merchantOrderToken = item.merchantOrderToken;
    }
    const { depositSource, depositAssetId } = item;
    if (depositSource !== undefined || depositAssetId !== undefined) {
      if ((depositSource !== 'self' && depositSource !== 'from_other') || typeof depositAssetId !== 'string' || !depositAssetId ||
          businessType !== 'deposit' || kind !== AccountKind.usd || direction !== 'in' || activity !== 'posted') throw new TypeError('Invalid deposit credit receipt');
      entry.depositSource = depositSource;
      entry.depositAssetId = depositAssetId;
    }
    return { ...entry, ...recordLabels(businessType, item.counterpartyNickname, item.taskTitle) };
  });
  return { entries, nextCursor: value.data.nextCursor };
};

export type StatementQuery = Pick<AccountEntriesRequestParams, 'kind' | 'businessIdx' | 'activity'>;

export function getEntries(filters: StatementQuery, before: string, signal: AbortSignal, limit = ENTRY_PAGE_SIZE) {
  const query = new URLSearchParams({ limit: String(limit) });
  if (filters.kind) query.set('kind', filters.kind);
  if (filters.businessIdx) query.set('businessIdx', filters.businessIdx);
  if (filters.activity) query.set('activity', filters.activity);
  if (before) query.set('before', before);
  return userRequest(`/v1/user/account-entries?${query}`, value => {
    const page = decodeEntries(value);
    if (page.entries.some(entry => (filters.kind && filters.kind !== entry.kind) ||
        (filters.businessIdx && filters.businessIdx !== entry.businessIdx) ||
        (filters.activity && filters.activity !== entry.activity))) throw new TypeError('Mismatched statement filter');
    return page;
  }, { signal });
}
