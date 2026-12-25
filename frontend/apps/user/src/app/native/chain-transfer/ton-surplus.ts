import { decodeData } from '@dexwallet/api-client';
import type { TonSurplusAccess, TonSurplusItem, TonSurplusListData } from '@dexwallet/api-contract/platform';
import { fromNano } from '@ton/ton';
import { sign } from '@ton/crypto';
import { userRequest } from '../../../api/account';
import { isWholeReceiptRefund } from './refund-kind';
import { Buffer } from '../local-wallet/buffer';
import { WalletError } from '../local-wallet/crypto';
import { signWithMaterial } from './sign-with-seed';
import { atomicAmount } from './api';
import { nativeTonAsset, testJettonAsset, testJettonMaster } from './ton-deposit-asset';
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

export const displayTonRefund = (value: string, asset = nativeTonAsset) => asset === testJettonAsset
  ? fromNano(nano(value) * 1000n) + ' USDT' : fromNano(nano(value)) + ' TON';

export function needsTonFunding(q: TonSurplusItem) {
  return q.assetId === testJettonAsset && q.responsibility === 'payer' && nano(q.estimatedFundingNano) > 0n;
}

export async function signTonStatement(userIdx: string, id: string, wallet: string, statement: string, until: number, signal: AbortSignal) {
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

export async function proveTonWallet(userIdx: string, id: string, wallet: string, signal: AbortSignal, assetId = nativeTonAsset): Promise<TonSurplusAccess> {
  const token = assetId === testJettonAsset;
  if ((!token && assetId !== nativeTonAsset) || !idx(userIdx) || !address(wallet)) throw new TypeError('Invalid TON wallet proof');
  const readUntil = now() + 300;
  const message = [
    token ? 'DexWallet TON test USDT surplus inquiry v1' : 'DexWallet TON surplus inquiry v1', 'Network: ton-testnet (-3)',
    ...(token ? ['Master: ' + testJettonMaster] : []), 'Account: ' + userIdx, 'Wallet: ' + wallet,
    'Read refunds and request quotes only. No payment or fee authorization.', 'Valid until (Unix): ' + readUntil,
  ].join('\n');
  const { publicKey, signature } = await signTonStatement(userIdx, id, wallet, message, readUntil, signal);
  return { wallet, assetId, publicKey, readUntil, readSignature: signature };
}

function verifyItem(v: TonSurplusItem, wallet: string, asset: string) {
  const token = asset === testJettonAsset;
  const delivered = v.state === 'returned' || v.state === 'residual';
  const excess = nano(token ? v.excessAtoms : v.excessNano);
  const pending = nano(token ? v.pendingAtoms : v.pendingNano);
  const charged = nano(token ? v.chargedAtoms : v.chargedNano);
  const sent = token ? v.sentAtoms : v.sentNano;
  if (token ? v.sentNano !== undefined || v.excessNano !== undefined || v.pendingNano !== undefined || v.chargedNano !== undefined
    : v.sentAtoms !== undefined || v.excessAtoms !== undefined || v.pendingAtoms !== undefined || v.chargedAtoms !== undefined) {
    throw new TypeError('Mixed TON refund units');
  }
  if ((v.returnKind !== undefined && !isWholeReceiptRefund(v.returnKind)) ||
    v.assetId !== asset || (!token && asset !== nativeTonAsset) || !idx(v.eventIdx) || v.wallet !== wallet || !address(wallet) || !address(v.collector) ||
    !hash(v.incoming) || !states.includes(v.state) || (v.state !== 'review' && v.responsibility !== 'payer' && v.responsibility !== 'platform') ||
    (v.outgoing !== undefined && !hash(v.outgoing)) || (v.lastFeeNano !== undefined && !v.outgoing) ||
    (delivered ? !v.outgoing || !nano(sent) : sent !== undefined) ||
    (!token && delivered ? !nano(v.gainNano) || nano(v.gainNano) > nano(sent) : v.gainNano !== undefined) ||
    (v.state === 'returned') !== (pending === 0n) || !excess || excess !== pending + charged + nano(sent ?? '0')) throw new TypeError('Invalid TON refund');
  if (v.lastFeeNano !== undefined) nano(v.lastFeeNano);
  if (v.lastFundingNano !== undefined) nano(v.lastFundingNano);
}

function jettonMessage(q: TonSurplusItem) {
  const ton = typeof q.tonUsd === 'string' && atomicAmount(q.tonUsd, 18);
  const usdt = typeof q.usdtUsd === 'string' && atomicAmount(q.usdtUsd, 18);
  const budget = nano(q.budgetNano), send = nano(q.sendAtoms);
  if (!ton || !usdt || !send || !budget || nano(q.estimatedFeeNano) + nano(q.estimatedFundingNano) > budget) {
    throw new TypeError('Invalid TON test USDT estimate');
  }
  const debit = q.responsibility === 'payer' ? budget * ton / (1000n * usdt) : 0n;
  if ((q.responsibility === 'platform' && nano(q.chargedAtoms) !== 0n) || send + debit !== nano(q.pendingAtoms) ||
    nano(q.chargedAtoms) + debit !== nano(q.totalCapAtoms)) throw new TypeError('Inconsistent TON test USDT refund');
  return [
    'DexWallet TON test USDT ' + (q.returnKind ?? 'surplus') + ' refund v1', 'Network: ton-testnet (-3)', 'Master: ' + testJettonMaster,
    'Quote: ' + q.quoteIdx, 'Incoming: ' + q.incoming, 'Collector: ' + q.collector, 'Refund wallet: ' + q.wallet,
    'Sponsor: ' + q.sponsor, 'Previous refund: ' + (q.outgoing ?? ''), 'Responsibility: ' + q.responsibility,
    'TON/USD: ' + q.tonUsd, 'USDT/USD: ' + q.usdtUsd,
    (q.returnKind ? 'Original receipt' : 'Original excess') + ' (micro USDT): ' + q.excessAtoms, 'Pending (micro USDT): ' + q.pendingAtoms,
    'Already charged (micro USDT): ' + q.chargedAtoms, 'Estimated network fee (nanoton): ' + q.estimatedFeeNano,
    'Estimated account funding (nanoton): ' + q.estimatedFundingNano,
    'Payer accepts actual account funding within combined cap: ' + needsTonFunding(q),
    'Combined budget (nanoton): ' + q.budgetNano,
    'Cumulative payer cap including failed attempts (micro USDT): ' + q.totalCapAtoms,
    'Fixed refund (micro USDT): ' + q.sendAtoms,
    'Unused budget remains owed. No automatic second transfer.', 'Valid until (Unix): ' + q.validUntil,
  ].join('\n');
}

// Build the exact statement from validated fields. A server-provided message
// or a quoted recipient cannot redirect a refund or change the payer cap.
export function tonRefundMessage(q: TonSurplusItem, original: TonSurplusItem, wallet: string) {
  verifyItem(q, wallet, original.assetId);
  if (q.state !== 'ready' || original.state !== 'ready' || q.returnKind !== original.returnKind || q.eventIdx !== original.eventIdx || q.incoming !== original.incoming ||
    q.wallet !== original.wallet || q.collector !== original.collector || q.outgoing !== original.outgoing || q.responsibility !== original.responsibility ||
    q.pendingAtoms !== original.pendingAtoms || q.chargedAtoms !== original.chargedAtoms || q.excessAtoms !== original.excessAtoms ||
    q.pendingNano !== original.pendingNano || q.chargedNano !== original.chargedNano || q.excessNano !== original.excessNano ||
    !q.quoteIdx || !/^[a-f0-9]{32}$/.test(q.quoteIdx) || !address(q.sponsor) || q.sponsor === wallet || !q.publicKey ||
    !matchesTonWithdrawalKey(wallet, q.publicKey) || !Number.isSafeInteger(q.validUntil) || q.validUntil! <= now()) throw new TypeError('Unexpected TON refund terms');
  if (q.assetId === testJettonAsset) return jettonMessage(q);
  const budget = nano(q.budgetNano), charged = nano(q.chargedNano), send = nano(q.sendNano);
  const debit = q.responsibility === 'payer' ? budget : 0n;
  if (!budget || !send || !nano(q.estimatedGainNano) || nano(q.estimatedGainNano) > send ||
    (q.responsibility === 'platform' && charged !== 0n) || send + debit !== nano(q.pendingNano) ||
    charged + debit !== nano(q.totalCapNano)) throw new TypeError('Inconsistent TON refund fees');
  return [
    'DexWallet TON ' + (q.returnKind ?? 'surplus') + ' refund v1', 'Network: ton-testnet (-3)', 'Quote: ' + q.quoteIdx, 'Incoming: ' + q.incoming,
    'Collector: ' + q.collector, 'Refund wallet: ' + q.wallet, 'Sponsor: ' + q.sponsor, 'Previous refund: ' + (q.outgoing ?? ''),
    'Responsibility: ' + q.responsibility, 'All amounts in nanoton', (q.returnKind ? 'Original receipt: ' : 'Original excess: ') + q.excessNano, 'Pending: ' + q.pendingNano,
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
      verifyItem(item, access.wallet, access.assetId ?? nativeTonAsset);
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

export async function approveTonRefund(userIdx: string, id: string, wallet: string, item: TonSurplusItem, q: TonSurplusItem, signal: AbortSignal, acceptFunding: boolean) {
  const message = tonRefundMessage(q, item, wallet);
  if ((q.assetId === testJettonAsset || q.returnKind) && q.executionEnabled !== true) throw new TypeError('TON refund is estimate only');
  if (needsTonFunding(q) !== acceptFunding) throw new TypeError('TON funding approval required');
  const signed = await signTonStatement(userIdx, id, wallet, message, q.validUntil!, signal);
  if (signed.publicKey !== q.publicKey) throw new WalletError('LOCAL_INVALID_SECRET');
  const body = { eventIdx: item.eventIdx, quoteIdx: q.quoteIdx, walletSignature: signed.signature, acceptFunding };
  return userRequest(path + 'authorize', value => {
    const accepted = decodeData<TonSurplusItem>(value);
    if (accepted.state !== 'authorized' || tonRefundMessage({ ...accepted, state: 'ready' }, item, wallet) !== message) {
      throw new TypeError('Unexpected TON refund authorization');
    }
    return accepted;
  }, { method: 'POST', body, signal });
}
