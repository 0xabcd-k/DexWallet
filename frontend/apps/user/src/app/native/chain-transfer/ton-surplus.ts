import { decodeData } from '@dexwallet/api-client';
import type { TonSurplusAccess, TonSurplusItem, TonSurplusListData } from '@dexwallet/api-contract/platform';
import { fromNano } from '@ton/ton';
import { sign } from '@ton/crypto';
import { userRequest } from '../../../api/account';
import { Buffer } from '../local-wallet/buffer';
import { WalletError } from '../local-wallet/crypto';
import { signWithMaterial } from './sign-with-seed';
import { nativeTonAsset } from './ton-deposit-asset';
import { localTonKey } from './ton-deposit';
import { matchesTonWithdrawalKey } from './ton-withdrawal-address';

const path = '/v1/user/ton-surplus-returns/';
const now = () => Math.floor(Date.now() / 1000);
const hash = (v?: string) => typeof v === 'string' && /^[a-f0-9]{64}$/.test(v);
const address = (v?: string) => typeof v === 'string' && /^0:[a-f0-9]{64}$/.test(v) && !/^0:0+$/.test(v);
const idx = (v: string) => typeof v === 'string' && /^0\d{16,19}$/.test(v);
const states = ['review', 'ready', 'authorized', 'paying', 'fee_review', 'returned', 'residual'];

function nano(v?: string) {
  if (typeof v !== 'string' || !/^(0|[1-9]\d{0,18})$/.test(v) || BigInt(v) >= 1n << 63n) throw new TypeError('Invalid TON refund amount');
  return BigInt(v);
}

export const displayTonRefund = (value: string) => fromNano(nano(value)) + ' TON';

async function signStatement(userIdx: string, id: string, wallet: string, statement: string, until: number, signal: AbortSignal) {
  const check = () => {
    signal.throwIfAborted();
    if (document.visibilityState === 'hidden' || now() >= until) throw new WalletError('LOCAL_VIEW_CLOSED');
  };
  check();
  const result = await signWithMaterial(userIdx, id, signal, async material => {
    const key = await localTonKey(material);
    try {
      check();
      const publicKey = key.publicKey.toString('hex');
      if (!matchesTonWithdrawalKey(wallet, publicKey)) throw new WalletError('LOCAL_INVALID_SECRET');
      return { publicKey, signature: sign(Buffer.from(statement, 'utf8'), key.secretKey).toString('hex') };
    } finally { key.secretKey.fill(0); }
  });
  check();
  return result;
}

export async function proveTonWallet(userIdx: string, id: string, wallet: string, signal: AbortSignal): Promise<TonSurplusAccess> {
  if (!idx(userIdx) || !address(wallet)) throw new TypeError('Invalid TON wallet proof');
  const readUntil = now() + 300;
  const message = [
    'DexWallet TON surplus inquiry v1', 'Network: ton-testnet (-3)', 'Account: ' + userIdx, 'Wallet: ' + wallet,
    'Read refunds and request quotes only. No payment or fee authorization.', 'Valid until (Unix): ' + readUntil,
  ].join('\n');
  const { publicKey, signature } = await signStatement(userIdx, id, wallet, message, readUntil, signal);
  return { wallet, publicKey, readUntil, readSignature: signature };
}

function verifyItem(v: TonSurplusItem, wallet: string) {
  const delivered = v.state === 'returned' || v.state === 'residual';
  if (v.assetId !== nativeTonAsset || !idx(v.eventIdx) || v.wallet !== wallet || !address(wallet) || !address(v.collector) ||
    !hash(v.incoming) || !states.includes(v.state) || (v.state !== 'review' && v.responsibility !== 'payer' && v.responsibility !== 'platform') ||
    (v.outgoing !== undefined && !hash(v.outgoing)) || (v.lastFeeNano !== undefined && !v.outgoing) ||
    (delivered ? !v.outgoing || nano(v.gainNano) === 0n || nano(v.gainNano) > nano(v.sentNano) : v.gainNano !== undefined || v.sentNano !== undefined) ||
    (v.state === 'returned') !== (v.pendingNano === '0') || nano(v.excessNano) === 0n ||
    nano(v.excessNano) !== nano(v.pendingNano) + nano(v.chargedNano) + nano(v.sentNano ?? '0')) throw new TypeError('Invalid TON refund');
  if (v.lastFeeNano !== undefined) nano(v.lastFeeNano);
}

// Build the exact statement from validated fields. A server-provided message
// or a quoted recipient cannot redirect a refund or change the payer cap.
export function tonRefundMessage(q: TonSurplusItem, original: TonSurplusItem, wallet: string) {
  verifyItem(q, wallet);
  if (q.state !== 'ready' || original.state !== 'ready' || q.eventIdx !== original.eventIdx || q.incoming !== original.incoming ||
    q.wallet !== original.wallet || q.collector !== original.collector || q.outgoing !== original.outgoing || q.responsibility !== original.responsibility ||
    q.pendingNano !== original.pendingNano || q.chargedNano !== original.chargedNano || q.excessNano !== original.excessNano ||
    !q.quoteIdx || !/^[a-f0-9]{32}$/.test(q.quoteIdx) || !address(q.sponsor) || q.sponsor === wallet || !q.publicKey ||
    !matchesTonWithdrawalKey(wallet, q.publicKey) || !Number.isSafeInteger(q.validUntil) || q.validUntil! <= now()) throw new TypeError('Unexpected TON refund terms');
  const budget = nano(q.budgetNano), charged = nano(q.chargedNano), send = nano(q.sendNano);
  const debit = q.responsibility === 'payer' ? budget : 0n;
  if (!budget || !send || !nano(q.estimatedGainNano) || nano(q.estimatedGainNano) > send ||
    (q.responsibility === 'platform' && charged !== 0n) || send + debit !== nano(q.pendingNano) ||
    charged + debit !== nano(q.totalCapNano)) throw new TypeError('Inconsistent TON refund fees');
  return [
    'DexWallet TON surplus refund v1', 'Network: ton-testnet (-3)', 'Quote: ' + q.quoteIdx, 'Incoming: ' + q.incoming,
    'Collector: ' + q.collector, 'Refund wallet: ' + q.wallet, 'Sponsor: ' + q.sponsor, 'Previous refund: ' + (q.outgoing ?? ''),
    'Responsibility: ' + q.responsibility, 'All amounts in nanoton', 'Original excess: ' + q.excessNano, 'Pending: ' + q.pendingNano,
    'Already charged: ' + q.chargedNano, 'Sending fee budget: ' + q.budgetNano,
    'Cumulative payer cap including failed attempts: ' + q.totalCapNano, 'Fixed send: ' + q.sendNano,
    'Estimated wallet gain after recipient fees: ' + q.estimatedGainNano,
    'Unused budget remains owed. No automatic second transfer.', 'Valid until (Unix): ' + q.validUntil,
  ].join('\n');
}

export function listTonRefunds(access: TonSurplusAccess, page: number, signal: AbortSignal) {
  return userRequest(path + 'list', value => {
    const data = decodeData<TonSurplusListData>(value);
    if (!Array.isArray(data.items) || typeof data.hasMore !== 'boolean') throw new TypeError('Invalid TON refund list');
    for (const item of data.items) {
      verifyItem(item, access.wallet);
      if (item.state === 'authorized') {
        const quote = { ...item, state: 'ready' };
        tonRefundMessage(quote, quote, access.wallet);
      }
    }
    return data;
  }, { method: 'POST', body: { access, page }, signal });
}

export function quoteTonRefund(access: TonSurplusAccess, item: TonSurplusItem, signal: AbortSignal) {
  return userRequest(path + 'quote', value => {
    const q = decodeData<TonSurplusItem>(value);
    tonRefundMessage(q, item, access.wallet);
    return q;
  }, { method: 'POST', body: { access, eventIdx: item.eventIdx }, signal });
}

export async function approveTonRefund(userIdx: string, id: string, wallet: string, item: TonSurplusItem, q: TonSurplusItem, signal: AbortSignal) {
  const message = tonRefundMessage(q, item, wallet);
  const signed = await signStatement(userIdx, id, wallet, message, q.validUntil!, signal);
  if (signed.publicKey !== q.publicKey) throw new WalletError('LOCAL_INVALID_SECRET');
  const body = { eventIdx: item.eventIdx, quoteIdx: q.quoteIdx, walletSignature: signed.signature };
  return userRequest(path + 'authorize', value => {
    const accepted = decodeData<TonSurplusItem>(value);
    if (accepted.state !== 'authorized' || tonRefundMessage({ ...accepted, state: 'ready' }, item, wallet) !== message) {
      throw new TypeError('Unexpected TON refund authorization');
    }
    return accepted;
  }, { method: 'POST', body, signal });
}
