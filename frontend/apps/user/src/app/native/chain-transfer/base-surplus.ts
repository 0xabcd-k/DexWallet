import { decodeData } from '@dexwallet/api-client';
import type { BaseSurplusAccess, BaseSurplusItem, BaseSurplusListData } from '@dexwallet/api-contract/platform';
import { keccak_256 } from '@noble/hashes/sha3.js';
import { concatBytes } from '@noble/hashes/utils.js';
import { userRequest } from '../../../api/account';
import { isWholeReceiptRefund } from './refund-kind';
import { baseDepositETH, baseDepositUSDC, baseUSDCContract } from './base-deposit-asset';
import { atomicAmount } from './api';
import { signBaseDigest } from './base-deposit';

const endpoint = '/v1/user/base-surplus-returns/';
const seconds = () => Math.floor(Date.now() / 1000);
const states = ['review', 'ready', 'authorized', 'paying', 'fee_review', 'returned', 'residual'];
const validIdx = (s: string) => typeof s === 'string' && /^0\d{16,19}$/.test(s);
const address = (s: string) => typeof s === 'string' && /^0x[0-9a-f]{40}$/.test(s) && BigInt(s) !== 0n;
const hash = (s: string) => typeof s === 'string' && /^0x[0-9a-f]{64}$/.test(s);

function atoms(s?: string) {
  if (typeof s !== 'string' || !/^(0|[1-9]\d{0,77})$/.test(s) || BigInt(s) >= 1n << 256n) throw new TypeError('Invalid Base quantity');
  return BigInt(s);
}

export function displayBase(value: string, assetId: string) {
  const places = assetId === baseDepositUSDC ? 6 : 18;
  const digits = atoms(value).toString().padStart(places + 1, '0');
  const fraction = digits.slice(-places).replace(/0+$/, '');
  return digits.slice(0, -places) + (fraction ? '.' + fraction : '') + (assetId === baseDepositUSDC ? ' USDC' : ' ETH');
}

export const displayETH = (value: string) => displayBase(value, baseDepositETH);

// Ethereum personal-sign framing. Only locally reconstructed text enters the signer.
export function baseSurplusDigest(message: string) {
  const encoder = new TextEncoder();
  const body = encoder.encode(message);
  return keccak_256(concatBytes(encoder.encode('\x19Ethereum Signed Message:\n' + body.length), body));
}

function checkDeadline(until: number, signal: AbortSignal) {
  signal.throwIfAborted();
  if (until <= seconds()) throw new TypeError('Expired Base refund statement');
}

export async function proveBaseWallet(userIdx: string, id: string, wallet: string, assetId: string, signal: AbortSignal): Promise<BaseSurplusAccess> {
  if (!validIdx(userIdx) || !address(wallet)) throw new TypeError('Invalid wallet proof');
  const token = assetId === baseDepositUSDC;
  if (!token && assetId !== baseDepositETH) throw new TypeError('Unknown Base asset');
  const readUntil = seconds() + 300;
  const message = [
    token ? 'DexWallet USDC surplus inquiry v1' : 'DexWallet ETH surplus inquiry v1', 'Network: base-sepolia (84532)',
    ...(token ? ['Contract: ' + baseUSDCContract.toLowerCase()] : []), 'Account: ' + userIdx, 'Wallet: ' + wallet,
    'Read refunds and request quotes only. No payment or fee authorization.', 'Valid until (Unix): ' + readUntil,
  ].join('\n');
  const readSignature = await signBaseDigest(userIdx, id, wallet, baseSurplusDigest(message), signal, () => checkDeadline(readUntil, signal));
  checkDeadline(readUntil, signal);
  return { assetId, wallet, readUntil, readSignature };
}

function checkItem(v: BaseSurplusItem, wallet: string, assetId: string) {
  if ((v.returnKind !== undefined && !isWholeReceiptRefund(v.returnKind)) ||
    v.assetId !== assetId || (assetId !== baseDepositETH && assetId !== baseDepositUSDC) ||
    !Number.isSafeInteger(v.logIndex) || v.logIndex < 0 || v.logIndex > 2147483647 ||
    (assetId === baseDepositUSDC ? v.contract !== baseUSDCContract.toLowerCase() : v.logIndex !== 0 || v.contract !== undefined)) {
    throw new TypeError('Invalid Base refund source');
  }
  const delivered = v.state === 'returned' || v.state === 'residual';
  if (!validIdx(v.eventIdx) || v.wallet !== wallet || !address(wallet) || !address(v.collector) || !hash(v.incoming) ||
    !states.includes(v.state) || (v.state !== 'review' && v.responsibility !== 'payer' && v.responsibility !== 'platform') ||
    (v.outgoing !== undefined && !hash(v.outgoing)) || (v.lastFeeWei !== undefined && !v.outgoing) ||
    (delivered ? !v.outgoing || atoms(v.sentAtoms) === 0n : v.sentAtoms !== undefined) ||
    (v.state === 'returned') !== (v.pendingAtoms === '0') || atoms(v.excessAtoms) === 0n ||
    atoms(v.excessAtoms) !== atoms(v.pendingAtoms) + atoms(v.chargedAtoms) + atoms(v.sentAtoms ?? '0')) throw new TypeError('Invalid Base refund');
  if (v.lastFeeWei !== undefined) atoms(v.lastFeeWei);
}

function checkTerms(q: BaseSurplusItem) {
  const budget = atoms(q.budgetWei);
  let converted = budget;
  if (q.assetId === baseDepositUSDC) {
    const eth = typeof q.ethUsd === 'string' && atomicAmount(q.ethUsd, 18);
    const usdc = typeof q.usdcUsd === 'string' && atomicAmount(q.usdcUsd, 18);
    if (!eth || !usdc) throw new TypeError('Invalid Base refund rates');
    converted = budget * eth / (10n ** 12n * usdc);
  } else if (q.ethUsd !== undefined || q.usdcUsd !== undefined || q.netWei !== q.netAtoms || q.totalCapWei !== q.totalCapAtoms) {
    throw new TypeError('Inconsistent ETH quote');
  }
  if (converted !== atoms(q.budgetAtoms)) throw new TypeError('Incorrect Base fee conversion');
  const cost = q.responsibility === 'payer' ? converted : 0n;
  if (!q.sponsor || !address(q.sponsor) || q.sponsor === q.wallet || !q.quoteIdx || !/^[0-9a-f]{32}$/.test(q.quoteIdx) ||
    !Number.isSafeInteger(q.validUntil) || budget === 0n || atoms(q.netAtoms) === 0n || atoms(q.netAtoms) + cost !== atoms(q.pendingAtoms) ||
    atoms(q.chargedAtoms) + cost !== atoms(q.totalCapAtoms) || (q.responsibility === 'platform' && q.chargedAtoms !== '0')) {
    throw new TypeError('Inconsistent Base refund terms');
  }
}

export function listBaseRefunds(access: BaseSurplusAccess, page: number, signal: AbortSignal) {
  return userRequest(endpoint + 'list', value => {
    const result = decodeData<BaseSurplusListData>(value);
    if (!Array.isArray(result.items) || typeof result.hasMore !== 'boolean') throw new TypeError('Invalid refund list');
    for (const item of result.items) {
      checkItem(item, access.wallet, access.assetId ?? baseDepositETH);
      if (item.state === 'authorized') checkTerms(item);
    }
    return result;
  }, { method: 'POST', body: { access, page }, signal });
}

export function baseRefundMessage(q: BaseSurplusItem, original: BaseSurplusItem, wallet: string) {
  checkItem(q, wallet, original.assetId);
  checkTerms(q);
  if (q.state !== 'ready' || original.state !== 'ready' || original.wallet !== wallet || q.eventIdx !== original.eventIdx ||
    q.returnKind !== original.returnKind || q.incoming !== original.incoming || q.logIndex !== original.logIndex || q.contract !== original.contract || q.collector !== original.collector || q.outgoing !== original.outgoing ||
    q.responsibility !== original.responsibility || q.excessAtoms !== original.excessAtoms || q.pendingAtoms !== original.pendingAtoms ||
    q.chargedAtoms !== original.chargedAtoms || q.validUntil! <= seconds() || q.validUntil! > seconds() + 60) {
    throw new TypeError('Stale Base refund');
  }
  const kind = q.returnKind ?? 'surplus';
  const amount = q.returnKind ? 'Original receipt: ' : 'Original excess: ';
  if (q.assetId === baseDepositUSDC) {
    return [
      'DexWallet USDC ' + kind + ' refund v1', 'Network: base-sepolia (84532)', 'Contract: ' + q.contract, 'Quote: ' + q.quoteIdx,
      'Incoming: ' + q.incoming + '/' + q.logIndex, 'Collector: ' + q.collector, 'Refund wallet: ' + q.wallet,
      'Sponsor: ' + q.sponsor, 'Previous refund: ' + (q.outgoing ?? ''), 'Responsibility: ' + q.responsibility,
      'ETH/USD: ' + q.ethUsd, 'USDC/USD: ' + q.usdcUsd, 'Network budget in wei (L2, L1, operator): ' + q.budgetWei,
      'USDC amounts in millionths. Round fees down.', amount + q.excessAtoms, 'Pending: ' + q.pendingAtoms,
      'Already charged: ' + q.chargedAtoms, 'Network budget: ' + q.budgetAtoms,
      'Cumulative payer cap including failed attempts: ' + q.totalCapAtoms, 'Net refund: ' + q.netAtoms,
      'Unused budget remains owed. No automatic second transfer.', 'Valid until (Unix): ' + q.validUntil,
    ].join('\n');
  }
  return [
    'DexWallet ETH ' + kind + ' refund v1', 'Network: base-sepolia (84532)', 'Quote: ' + q.quoteIdx, 'Incoming: ' + q.incoming + '/0',
    'Collector: ' + q.collector, 'Refund wallet: ' + q.wallet, 'Sponsor: ' + q.sponsor, 'Previous refund: ' + (q.outgoing ?? ''),
    'Responsibility: ' + q.responsibility, 'All amounts in wei', amount + q.excessAtoms, 'Pending: ' + q.pendingAtoms,
    'Already charged: ' + q.chargedAtoms, 'Network budget (L2, L1, operator): ' + q.budgetWei,
    'Cumulative payer cap including failed attempts: ' + q.totalCapAtoms, 'Net refund: ' + q.netAtoms,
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
  if (quote.returnKind && quote.executionEnabled !== true) throw new TypeError('Preview only');
  const message = baseRefundMessage(quote, original, wallet);
  const signature = await signBaseDigest(userIdx, id, wallet, baseSurplusDigest(message), signal, () => checkDeadline(quote.validUntil!, signal));
  checkDeadline(quote.validUntil!, signal);
  const body = { eventIdx: quote.eventIdx, quoteIdx: quote.quoteIdx, walletSignature: signature };
  return userRequest(endpoint + 'authorize', value => {
    const item = decodeData<BaseSurplusItem>(value);
    if (item.state !== 'authorized' || baseRefundMessage({ ...item, state: 'ready' }, original, wallet) !== message) {
      throw new TypeError('Unexpected Base refund authorization');
    }
    return item;
  }, { method: 'POST', body, signal });
}
