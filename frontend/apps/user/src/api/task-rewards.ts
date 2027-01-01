import { decodeData, isRecord, type Decoder } from '@dexwallet/api-client';
import type { ClaimPreviewData, TaskClaimRequest, TaskCompletionData, TaskCompletionListData, TaskInvitationData, RewardSummaryData, RewardGrantData, InvitationEarningData, InvitationEarningsData, ReferralFriendsData } from '@dexwallet/api-contract/platform';
import { userRequest } from './account';

export const validIdx = (v: unknown): v is string => typeof v === 'string' && /^0\d{16,19}$/.test(v);
const whole = (v: unknown) => typeof v === 'string' && /^(0|[1-9]\d*)$/.test(v);
function validGrant(v: unknown): boolean {
  return isRecord(v) && validIdx(v.idx) && validIdx(v.taskIdx) && validIdx(v.completionIdx) && validIdx(v.voucherIdx) &&
    ['first_task', 'own_task', 'assistance', 'commission'].includes(String(v.reason)) &&
    typeof v.rewardUsd === 'string' && /^(0|[1-9]\d*)\.\d{2}$/.test(v.rewardUsd) &&
    whole(v.points) && whole(v.proDelta) && whole(v.proBefore) && whole(v.proAfter) &&
    typeof v.wasPro === 'boolean' && typeof v.unlockedPro === 'boolean';
}
function validateCompletion(d: TaskCompletionData) {
  if (!isRecord(d) || !validIdx(d.idx) || !validIdx(d.taskIdx) || typeof d.taskTitle !== 'string' ||
      !['self', 'help'].includes(String(d.mode)) || !['first', 'returning'].includes(String(d.participantStage)) ||
      typeof d.completedAt !== 'string' || !Number.isFinite(Date.parse(d.completedAt)) ||
      !Array.isArray(d.grants) || !d.grants.every(g => validGrant(g) && g.taskIdx === d.taskIdx && g.completionIdx === d.idx)) throw new TypeError('Invalid completion');
}
export const decodeCompletion: Decoder<TaskCompletionData> = value => {
  const data = decodeData<TaskCompletionData>(value);
  validateCompletion(data);
  return data;
};
export const getClaimPreview = (idx: string, invitationIdx: string, signal: AbortSignal) => userRequest(`/v1/user/tasks/${encodeURIComponent(idx)}/claim-preview?${new URLSearchParams({ invitationIdx })}`, value => {
  const data = decodeData<ClaimPreviewData>(value);
  if (data.task.idx !== idx || !['self', 'help'].includes(data.mode) ||
      (data.mode === 'help' && (!invitationIdx || invitationIdx !== data.invitationIdx)) ||
      !['first', 'returning'].includes(data.participantStage) || !whole(data.taskPoints) ||
      !whole(data.proDelta) || !whole(data.commissionPoints) ||
      typeof data.rewardUsd !== 'string' || !/^(0|[1-9]\d*)\.\d{2}$/.test(data.rewardUsd)) {
    throw new TypeError('Invalid task preview');
  }
  return data;
}, { signal });
export type ClaimSubmission = TaskClaimRequest & { idx: string };
export const submitClaim = (r: ClaimSubmission, signal: AbortSignal) => userRequest(`/v1/user/tasks/${encodeURIComponent(r.idx)}/claim`, decodeCompletion, { method: 'POST', body: r, signal });
export const claimByRequest = (key: string, signal: AbortSignal) => userRequest(`/v1/user/task-completions/by-request/${encodeURIComponent(key)}`, decodeCompletion, { signal });
export const getCompletion = (idx: string, signal: AbortSignal) => userRequest(`/v1/user/task-completions/${encodeURIComponent(idx)}`, value => {
  const data = decodeCompletion(value);
  if (data.idx !== idx) throw new TypeError('Mismatched completion');
  return data;
}, { signal });
export const getCompletions = (taskIdx: string, before: string, signal: AbortSignal, limit = 20) => userRequest(`/v1/user/task-completions?${new URLSearchParams({ taskIdx, before, limit: String(limit) })}`, value => {
  const page = decodeData<TaskCompletionListData>(value);
  if (!Array.isArray(page.items)) throw new TypeError('Missing task history');
  for (const item of page.items) {
    validateCompletion(item);
    if (taskIdx && item.taskIdx !== taskIdx) throw new TypeError('Mismatched task history');
  }
  return page;
}, { signal });
export const createInvitation = (idx: string, signal: AbortSignal) => userRequest(`/v1/user/tasks/${encodeURIComponent(idx)}/invitation`, decodeData<TaskInvitationData>, { method: 'POST', signal });
export const getInvitation = (idx: string, signal: AbortSignal) => userRequest(`/v1/user/task-invitations/${encodeURIComponent(idx)}`, decodeData<TaskInvitationData>, { signal });
export const getRewardSummary = (signal: AbortSignal) => userRequest('/v1/user/reward-summary', value => {
  const data = decodeData<RewardSummaryData>(value);
  if (typeof data.pro !== 'boolean' || !whole(data.proProgress)) throw new TypeError('Invalid Pro status');
  if (typeof data.firstCompleted !== 'boolean' ||
    ![data.friendCount, data.assistanceCount].every(n => Number.isInteger(n) && n >= 0) ||
    !whole(data.assistancePoints) || !whole(data.commissionPoints)) throw new TypeError('Invalid invitation totals');
  return data;
}, { signal });
export const getRewardGrant = (idx: string, signal: AbortSignal) => userRequest(`/v1/user/reward-grants/${encodeURIComponent(idx)}`, value => {
  const data = decodeData<RewardGrantData>(value);
  if (!validGrant(data) || data.idx !== idx || typeof data.taskTitle !== 'string' ||
    !validTime(data.createdAt)) throw new TypeError('Invalid reward grant');
  return data;
}, { signal });

export interface EarningsFilter {
  friendIdx: string;
  reason: 'all' | 'assistance' | 'commission';
  from: string;
  to: string;
}

function validTime(value: unknown) {
  return typeof value === 'string' && Number.isFinite(Date.parse(value));
}

export function validInvitationEarning(item: unknown): item is InvitationEarningData {
  return isRecord(item) && validIdx(item.grantIdx) && validIdx(item.peerIdx) && typeof item.peerNickname === 'string' &&
    typeof item.taskTitle === 'string' && whole(item.points) && validTime(item.createdAt) &&
    (item.reason === 'assistance' || item.reason === 'commission');
}

export function getInvitationEarnings(filter: EarningsFilter, before: string, signal: AbortSignal, limit = 20) {
  const params = new URLSearchParams({ ...filter, before, limit: String(limit) });
  return userRequest(`/v1/user/invitation-earnings?${params}`, value => {
    const data = decodeData<InvitationEarningsData>(value);
    if (!Array.isArray(data.items) || (data.nextCursor && !validIdx(data.nextCursor))) throw new TypeError('Invalid earnings page');
    for (const item of data.items) {
      if (!validInvitationEarning(item) ||
        (filter.friendIdx && filter.friendIdx !== item.peerIdx) || (filter.reason !== 'all' && filter.reason !== item.reason)) {
        throw new TypeError('Invalid invitation earning');
      }
    }
    return data;
  }, { signal });
}

export function getReferralFriends(before: string, signal: AbortSignal) {
  const params = new URLSearchParams({ before, limit: '20' });
  return userRequest(`/v1/user/referral-friends?${params}`, value => {
    const data = decodeData<ReferralFriendsData>(value);
    if (!Array.isArray(data.items) || (data.nextCursor && !validIdx(data.nextCursor)) || data.items.some(friend =>
      !validIdx(friend.userIdx) || typeof friend.nickname !== 'string' || !validTime(friend.boundAt))) {
      throw new TypeError('Invalid bound friends');
    }
    return data;
  }, { signal });
}
