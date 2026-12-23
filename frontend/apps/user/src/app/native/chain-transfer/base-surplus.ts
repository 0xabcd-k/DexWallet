import { decodeData } from '@dexwallet/api-client';
import type { BaseSurplusAccess, BaseSurplusItem, BaseSurplusListData } from '@dexwallet/api-contract/platform';
import { keccak_256 } from '@noble/hashes/sha3.js';
import { concatBytes } from '@noble/hashes/utils.js';
import { userRequest } from '../../../api/account';
import { signBaseDigest } from './base-deposit';

const endpoint = '/v1/user/base-surplus-returns/';
const seconds = () => Math.floor(Date.now() / 1000);
const states = ['review', 'ready', 'authorized', 'paying', 'fee_review', 'returned', 'residual'];
const validIdx = (s: string) => typeof s === 'string' && /^0\d{16,19}$/.test(s);
const address = (s: string) => typeof s === 'string' && /^0x[0-9a-f]{40}$/.test(s) && BigInt(s) !== 0n;
const hash = (s: string) => typeof s === 'string' && /^0x[0-9a-f]{64}$/.test(s);

function wei(s?: string) {
  if (typeof s !== 'string' || !/^(0|[1-9]\d{0,77})$/.test(s) || BigInt(s) >= 1n << 256n) throw new TypeError('Invalid ETH quantity');
  return BigInt(s);
}

export function displayETH(value: string) {
  const digits = wei(value).toString().padStart(19, '0');
  const fraction = digits.slice(-18).replace(/0+$/, '');
  return digits.slice(0, -18) + (fraction ? '.' + fraction : '') + ' ETH';
}

// Ethereum personal-sign framing. Only locally reconstructed text enters the signer.
export function baseSurplusDigest(message: string) {
  const encoder = new TextEncoder();
  const body = encoder.encode(message);
  return keccak_256(concatBytes(encoder.encode('\x19Ethereum Signed Message:\n' + body.length), body));
}

function checkDeadline(until: number, signal: AbortSignal) {
  signal.throwIfAborted();
  if (until <= seconds()) throw new TypeError('Expired ETH refund statement');
}

export async function proveBaseWallet(userIdx: string, id: string, wallet: string, signal: AbortSignal): Promise<BaseSurplusAccess> {
  if (!validIdx(userIdx) || !address(wallet)) throw new TypeError('Invalid wallet proof');
  const readUntil = seconds() + 300;
  const message = [
    'DexWallet ETH surplus inquiry v1', 'Network: base-sepolia (84532)', 'Account: ' + userIdx, 'Wallet: ' + wallet,
    'Read refunds and request quotes only. No payment or fee authorization.', 'Valid until (Unix): ' + readUntil,
  ].join('\n');
  const readSignature = await signBaseDigest(userIdx, id, wallet, baseSurplusDigest(message), signal, () => checkDeadline(readUntil, signal));
  checkDeadline(readUntil, signal);
  return { wallet, readUntil, readSignature };
}

function checkItem(v: BaseSurplusItem, wallet: string) {
  const delivered = v.state === 'returned' || v.state === 'residual';
  if (!validIdx(v.eventIdx) || v.wallet !== wallet || !address(wallet) || !address(v.collector) || !hash(v.incoming) ||
    !states.includes(v.state) || (v.state !== 'review' && v.responsibility !== 'payer' && v.responsibility !== 'platform') ||
    (v.outgoing !== undefined && !hash(v.outgoing)) || (v.lastFeeWei !== undefined && !v.outgoing) ||
    (delivered ? !v.outgoing || wei(v.sentWei) === 0n : v.sentWei !== undefined) ||
    (v.state === 'returned') !== (v.pendingWei === '0') || wei(v.excessWei) === 0n ||
    wei(v.excessWei) !== wei(v.pendingWei) + wei(v.chargedWei) + wei(v.sentWei ?? '0')) throw new TypeError('Invalid ETH refund');
  if (v.lastFeeWei !== undefined) wei(v.lastFeeWei);
}

function checkTerms(q: BaseSurplusItem) {
  const budget = wei(q.budgetWei);
  const cost = q.responsibility === 'payer' ? budget : 0n;
  if (!q.sponsor || !address(q.sponsor) || q.sponsor === q.wallet || !q.quoteIdx || !/^[0-9a-f]{32}$/.test(q.quoteIdx) ||
    !Number.isSafeInteger(q.validUntil) || budget === 0n || wei(q.netWei) === 0n || wei(q.netWei) + cost !== wei(q.pendingWei) ||
    wei(q.chargedWei) + cost !== wei(q.totalCapWei) || (q.responsibility === 'platform' && q.chargedWei !== '0')) {
    throw new TypeError('Inconsistent ETH refund terms');
  }
}

export function listBaseRefunds(access: BaseSurplusAccess, page: number, signal: AbortSignal) {
  return userRequest(endpoint + 'list', value => {
    const result = decodeData<BaseSurplusListData>(value);
    if (!Array.isArray(result.items) || typeof result.hasMore !== 'boolean') throw new TypeError('Invalid refund list');
    for (const item of result.items) {
      checkItem(item, access.wallet);
      if (item.state === 'authorized') checkTerms(item);
    }
    return result;
  }, { method: 'POST', body: { access, page }, signal });
}

export function baseRefundMessage(q: BaseSurplusItem, original: BaseSurplusItem, wallet: string) {
  checkItem(q, wallet);
  checkTerms(q);
  if (q.state !== 'ready' || original.state !== 'ready' || original.wallet !== wallet || q.eventIdx !== original.eventIdx ||
    q.incoming !== original.incoming || q.collector !== original.collector || q.outgoing !== original.outgoing ||
    q.responsibility !== original.responsibility || q.excessWei !== original.excessWei || q.pendingWei !== original.pendingWei ||
    q.chargedWei !== original.chargedWei || q.validUntil! <= seconds() || q.validUntil! > seconds() + 60) {
    throw new TypeError('Stale ETH refund');
  }
  return [
    'DexWallet ETH surplus refund v1', 'Network: base-sepolia (84532)', 'Quote: ' + q.quoteIdx, 'Incoming: ' + q.incoming + '/0',
    'Collector: ' + q.collector, 'Refund wallet: ' + q.wallet, 'Sponsor: ' + q.sponsor, 'Previous refund: ' + (q.outgoing ?? ''),
    'Responsibility: ' + q.responsibility, 'All amounts in wei', 'Original excess: ' + q.excessWei, 'Pending: ' + q.pendingWei,
    'Already charged: ' + q.chargedWei, 'Network budget (L2, L1, operator): ' + q.budgetWei,
    'Cumulative payer cap including failed attempts: ' + q.totalCapWei, 'Net refund: ' + q.netWei,
    'Unused budget remains owed. No automatic second transfer.', 'Valid until (Unix): ' + q.validUntil,
  ].join('\n');
}

export function quoteBaseRefund(access: BaseSurplusAccess, original: BaseSurplusItem, signal: AbortSignal) {
  return userRequest(endpoint + 'quote', value => {
    const q = decodeData<BaseSurplusItem>(value);
    baseRefundMessage(q, original, access.wallet);
    return q;
  }, { method: 'POST', body: { access, eventIdx: original.eventIdx }, signal });
}

export async function approveBaseRefund(userIdx: string, id: string, wallet: string, original: BaseSurplusItem, quote: BaseSurplusItem, signal: AbortSignal) {
  const message = baseRefundMessage(quote, original, wallet);
  const signature = await signBaseDigest(userIdx, id, wallet, baseSurplusDigest(message), signal, () => checkDeadline(quote.validUntil!, signal));
  checkDeadline(quote.validUntil!, signal);
  const body = { eventIdx: quote.eventIdx, quoteIdx: quote.quoteIdx, walletSignature: signature };
  return userRequest(endpoint + 'authorize', value => {
    const item = decodeData<BaseSurplusItem>(value);
    if (item.state !== 'authorized' || baseRefundMessage({ ...item, state: 'ready' }, original, wallet) !== message) {
      throw new TypeError('Unexpected ETH refund authorization');
    }
    return item;
  }, { method: 'POST', body, signal });
}
