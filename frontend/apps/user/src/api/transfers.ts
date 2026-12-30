import { decodeData, isRecord, type Decoder } from '@dexwallet/api-client';
import type { CurrentUserData, ReceiveCodeData, TransferData, TransferPolicyData, TransferTargetRequest, SubmitTransferRequest } from '@dexwallet/api-contract/platform';
import { userRequest } from './account';
import type { Session } from '../auth/session';

export function cents(value: string): bigint | undefined {
  if (!/^(0|[1-9]\d{0,17})(\.\d{1,2})?$/.test(value)) return;
  const [whole, fraction = ''] = value.split('.');
  return BigInt(whole!) * 100n + BigInt(fraction.padEnd(2, '0'));
}
export const decodeTransfer: Decoder<TransferData> = value => {
  if (!isRecord(value) || !isRecord(value.data)) throw new TypeError('Missing transfer');
  const d = value.data;
  if (typeof d.idx !== 'string' || !/^0\d{16,19}$/.test(d.idx) || !isRecord(d.counterparty) ||
      typeof d.counterparty.idx !== 'string' || !/^0\d{16,19}$/.test(d.counterparty.idx) || typeof d.counterparty.nickname !== 'string' || typeof d.counterparty.avatarUrl !== 'string' ||
      typeof d.amount !== 'string' || !/^\d+\.\d{2}$/.test(d.amount) || (cents(d.amount) ?? 0n) <= 0n || d.fee !== '0.00' || d.unit !== 'USD' || d.status !== 'completed' ||
      (d.direction !== 'in' && d.direction !== 'out') || typeof d.createdAt !== 'string' || !Number.isFinite(Date.parse(d.createdAt))) throw new TypeError('Invalid transfer');
  return { idx: d.idx, counterparty: { idx: d.counterparty.idx, nickname: d.counterparty.nickname, avatarUrl: d.counterparty.avatarUrl }, amount: d.amount, fee: d.fee, unit: d.unit, status: d.status, direction: d.direction, createdAt: d.createdAt };
};
// The authenticated server supplies the configured host. Never build a receive
// URL from the WebView origin or accept a different account, code or amount.
export function getReceiveCode(userIdx: string, signal: AbortSignal) {
  return userRequest('/v1/user/receive-code', value => {
    const data = decodeData<ReceiveCodeData>(value);
    const { user, url, code, telegramUrl } = data;
    if (user?.idx !== userIdx || typeof user.nickname !== 'string' || typeof code !== 'string' ||
        !/^[A-Za-z0-9_-]+$/.test(code) || typeof url !== 'string' || typeof telegramUrl !== 'string') {
      throw new TypeError('Mismatched personal receive code');
    }
    const web = new URL(url);
    const development = web.protocol === 'http:' && ['localhost', '127.0.0.1'].includes(web.hostname);
    if ((!development && web.protocol !== 'https:') || web.username || web.password || web.search ||
        web.hash !== '#/pay?code=' + code) throw new TypeError('Invalid web receive link');
    if (telegramUrl) {
      const bot = new URL(telegramUrl);
      if (bot.origin !== 'https://t.me' || bot.username || bot.password || !bot.pathname.replaceAll('/', '') ||
          bot.hash || bot.search !== '?startapp=' + code) throw new TypeError('Invalid Telegram receive link');
    }
    return data;
  }, { signal });
}
export const resolveTarget = (body: TransferTargetRequest, ticket: Session, signal?: AbortSignal) => userRequest('/v1/user/transfer-targets/resolve', value => {
  const target = decodeData<CurrentUserData>(value);
  if (typeof target.nickname !== 'string' || typeof target.idx !== 'string' || !/^0\d{16,19}$/.test(target.idx) || (body.recipientIdx !== undefined && target.idx !== body.recipientIdx)) {
    throw new TypeError('Invalid transfer recipient');
  }
  return target;
}, { method: 'POST', body, ...(signal ? { signal } : {}) }, ticket);
export const getTransferPolicy = (ticket: Session, signal?: AbortSignal) => userRequest('/v1/user/transfer-policy', decodeData<TransferPolicyData>, signal ? { signal } : {}, ticket);
export const submitTransfer = (body: SubmitTransferRequest, ticket: Session) => userRequest('/v1/user/transfers', decodeTransfer, { method: 'POST', body }, ticket);
export const findTransfer = (key: string, ticket: Session) => userRequest(`/v1/user/transfers/by-request/${encodeURIComponent(key)}`, decodeTransfer, {}, ticket);
export const getTransfer = (idx: string, signal: AbortSignal) => userRequest(`/v1/user/transfers/${encodeURIComponent(idx)}`, value => {
  const data = decodeTransfer(value);
  if (data.idx !== idx) throw new TypeError('Mismatched transfer');
  return data;
}, { signal });
