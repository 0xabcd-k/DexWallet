import { decodeData, isRecord, type Decoder } from '@dexwallet/api-client';
import type { RewardTransferData, RewardTransferStateData, RewardTransferListData, RewardTransferRequest } from '@dexwallet/api-contract/platform';
import { userRequest } from './account';
export const MinimumRewardCents = 200n;
export const transferStatus = { review: 'pending_review', completed: 'completed', rejected: 'rejected' } as const;
const validIdx = (value: unknown) => typeof value === 'string' && /^0\d{16,19}$/.test(value);
export function usdCents(value: string): bigint | undefined {
  if (!/^(0|[1-9]\d{0,17})(\.\d{1,2})?$/.test(value)) return;
  const [whole, part = ''] = value.split('.'); return BigInt(whole!) * 100n + BigInt(part.padEnd(2, '0'));
}
export function formatCents(cents: bigint) {
  return `${cents / 100n}.${String(cents % 100n).padStart(2, '0')}`;
}

export const decodeRewardTransferState: Decoder<RewardTransferStateData> = value => {
  const data = decodeData<RewardTransferStateData>(value);
  if (typeof data.available !== 'boolean' || typeof data.pro !== 'boolean' ||
    (data.restricted !== undefined && typeof data.restricted !== 'boolean') || data.fee !== '0.00' ||
    data.minimumAmount !== formatCents(MinimumRewardCents) ||
    ![data.rewardUsd, data.pendingUsd].every(amount => typeof amount === 'string' && usdCents(amount) !== undefined)) {
    throw new TypeError('Invalid reward transfer terms');
  }
  return data;
};

export function canApply(data: RewardTransferStateData) {
  return data.available && !data.restricted && data.pro && usdCents(data.rewardUsd)! >= MinimumRewardCents;
}

function checkTransfer(d: unknown): asserts d is RewardTransferData {
  if (!isRecord(d) || !validIdx(d.idx) || !validIdx(d.userIdx) ||
    typeof d.amount !== 'string' || (usdCents(d.amount) ?? 0n) < MinimumRewardCents || d.fee !== '0.00' || !Object.values(transferStatus).some(status => status === d.status) ||
    typeof d.reviewReason !== 'string' || typeof d.createdAt !== 'string' || !Number.isFinite(Date.parse(d.createdAt)) ||
    (d.status === transferStatus.review
      ? (d.resolvedAt !== undefined && d.resolvedAt !== '') || d.reviewReason !== ''
      : typeof d.resolvedAt !== 'string' || !Number.isFinite(Date.parse(d.resolvedAt))) ||
    (d.status === transferStatus.rejected && !d.reviewReason.trim())) throw new TypeError('Invalid reward transfer');
}

export const decodeRewardTransfer: Decoder<RewardTransferData> = value => {
  const data = decodeData<RewardTransferData>(value);
  checkTransfer(data);
  return data;
};
const path = '/v1/user/reward-transfers';
export const getRewardTransferState = (signal: AbortSignal) => userRequest('/v1/user/reward-transfer-state', decodeRewardTransferState, { signal });
export const submitRewardTransfer = (body: RewardTransferRequest, signal: AbortSignal) => userRequest(path, decodeRewardTransfer, { method: 'POST', body, signal });
export const rewardTransferByRequest = (key: string, signal: AbortSignal) => userRequest(`${path}/by-request/${encodeURIComponent(key)}`, decodeRewardTransfer, { signal });
export async function getRewardTransfer(idx: string, userIdx: string, signal: AbortSignal, expectedAmount?: string) {
  const data = await userRequest(`${path}/${encodeURIComponent(idx)}`, decodeRewardTransfer, { signal });
  if (data.idx !== idx || data.userIdx !== userIdx ||
    (expectedAmount !== undefined && usdCents(data.amount) !== usdCents(expectedAmount))) {
    throw new TypeError('Mismatched reward transfer');
  }
  return data;
}

export async function getRewardTransfers(before: string, userIdx: string, signal: AbortSignal) {
  const query = new URLSearchParams({ before, limit: '20' });
  const data = await userRequest(`${path}?${query}`, decodeData<RewardTransferListData>, { signal });
  if (!Array.isArray(data.items) || (data.nextCursor && !validIdx(data.nextCursor))) {
    throw new TypeError('Invalid reward transfer history');
  }
  for (const item of data.items) {
    checkTransfer(item);
    if (item.userIdx !== userIdx) throw new TypeError('Mismatched reward transfer owner');
  }
  return data;
}
