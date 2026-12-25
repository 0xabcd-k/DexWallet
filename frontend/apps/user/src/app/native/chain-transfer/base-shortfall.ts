import { decodeData } from '@dexwallet/api-client';
import type { BaseShortfallItem as Item, BaseShortfallListData, BaseShortfallQuoteRequest } from '@dexwallet/api-contract/platform';
import { keccak_256 } from '@noble/hashes/sha3.js';
import { bytesToHex } from '@noble/hashes/utils.js';
import { userRequest } from '../../../api/account';
import { atomicAmount } from './api';
import { baseCollectionDigest, signBaseDigest } from './base-deposit';
import { baseDepositETH, baseDepositUSDC } from './base-deposit-asset';
import { baseSurplusDigest } from './base-surplus';
import { statementHeader } from './receipt-supplement';

const path = '/v1/user/base-shortfalls/';
const now = () => Math.floor(Date.now() / 1000);
const idx = (s: string) => typeof s === 'string' && /^0\d{16,19}$/.test(s);
const address = (s: string) => typeof s === 'string' && /^0x[0-9a-f]{40}$/.test(s) && BigInt(s) > 0n;
const hash = (s: string) => typeof s === 'string' && /^0x[0-9a-f]{64}$/.test(s);
const money = (s?: string) => typeof s === 'string' && /^(0|[1-9]\d{0,17})\.\d{2}$/.test(s);
const atoms = (s?: string): s is string => typeof s === 'string' && /^[1-9]\d{0,77}$/.test(s) && BigInt(s) < (1n << 256n);
const states = ['ready', 'authorized', 'submitted', 'fee_review', 'failed', 'expired', 'applied', 'unapplied'];
type Access = Omit<BaseShortfallQuoteRequest, 'attemptIdx'>;

function check(v: Item, wallet: string, asset: string) {
  if (v.assetId !== asset || ![baseDepositETH, baseDepositUSDC].includes(asset) || !idx(v.requestIdx) || !idx(v.merchantIdx) ||
      !/^[0-9a-f]{32}$/.test(v.attemptIdx) || !address(wallet) || v.wallet !== wallet || !address(v.collector) || wallet === v.collector ||
      !hash(v.firstSignature) || (v.txSignature !== undefined && !hash(v.txSignature)) || !Number.isSafeInteger(v.firstInstruction) ||
      v.firstInstruction < 0 || (asset === baseDepositETH && v.firstInstruction !== 0) || !Number.isSafeInteger(v.expiresAt) ||
      !atoms(v.firstAtoms) || !atoms(v.dueAtoms) || !atoms(v.totalAtoms) || BigInt(v.firstAtoms) + BigInt(v.dueAtoms) !== BigInt(v.totalAtoms) ||
      !money(v.chargedUsd) || !money(v.priorUsd) || !['payer', 'platform'].includes(v.responsibility) || !states.includes(v.state)) {
    throw new TypeError('Invalid Base shortfall');
  }
}

function checkOriginal(item: Item, q: Item, wallet: string) {
  check(q, wallet, item.assetId);
  for (const field of ['attemptIdx', 'requestIdx', 'merchantIdx', 'collector', 'firstSignature', 'firstInstruction', 'firstAtoms',
    'totalAtoms', 'dueAtoms', 'responsibility', 'priorUsd', 'expiresAt'] as const) {
    if (item[field] !== q[field]) throw new TypeError('Original receipt or decision changed');
  }
}

export function baseShortfallDigest(userIdx: string, wallet: string, item: Item, q: Item) {
  checkOriginal(item, q, wallet);
  const native = q.assetId === baseDepositETH;
  const { quotedAt, validUntil, validBefore, feeCapWei, ethUsd, assetUsd, feeUsd } = q;
  const rate = typeof ethUsd === 'string' && atomicAmount(ethUsd, 18);
  if (!idx(userIdx) || item.state !== 'ready' || q.state !== 'ready' || !quotedAt || !validUntil || !validBefore ||
      ![quotedAt, validUntil, validBefore].every(Number.isSafeInteger) || quotedAt <= 0 || quotedAt >= validUntil ||
      now() >= validUntil || validUntil >= validBefore || validBefore > q.expiresAt || !rate || !atoms(feeCapWei) ||
      typeof assetUsd !== 'string' || !atomicAmount(assetUsd, 18) || (native && assetUsd !== ethUsd) || !money(feeUsd) ||
      atomicAmount(feeUsd!, 2) !== (q.responsibility === 'platform' ? 0n : BigInt(feeCapWei) * rate / 10n ** 34n)) {
    throw new TypeError('Inconsistent Base shortfall fee or expiry');
  }
  const terms = ['DexWallet Base shortfall v1', '84532', q.assetId, userIdx, q.attemptIdx, q.requestIdx, q.merchantIdx,
    wallet, q.collector, q.firstSignature, q.firstInstruction, q.firstAtoms, q.totalAtoms, q.dueAtoms, q.responsibility,
    q.priorUsd, feeCapWei, feeUsd, ethUsd, assetUsd, q.expiresAt, quotedAt, validUntil, validBefore].join('\n');
  const salt = keccak_256(new TextEncoder().encode(terms));
  const digest = baseCollectionDigest(native, wallet, q.collector, BigInt(q.dueAtoms), quotedAt, validBefore, salt);
  if ('0x' + bytesToHex(digest) !== q.digest) throw new TypeError('Unexpected Base authorization');
  return digest;
}

export async function readBaseShortfalls(userIdx: string, id: string, wallet: string, assetId: string, page: number, signal: AbortSignal) {
  if (!idx(userIdx) || !address(wallet) || ![baseDepositETH, baseDepositUSDC].includes(assetId)) throw new TypeError('Invalid Base inquiry');
  const readUntil = now() + 300;
  const text = [...statementHeader(assetId, 'shortfall inquiry'), 'Account: ' + userIdx, 'Wallet: ' + wallet,
    'Read shortfalls and get quotes only. No payment or fee authorization.', 'Valid until (Unix): ' + readUntil].join('\n');
  const readSignature = await signBaseDigest(userIdx, id, wallet, baseSurplusDigest(text), signal, () => {
    signal.throwIfAborted();
    if (now() >= readUntil) throw new TypeError('Expired read proof');
  });
  const access = { wallet, assetId, readUntil, readSignature };
  return userRequest(path + 'list', value => {
    const data = decodeData<BaseShortfallListData>(value);
    if (!Array.isArray(data.items) || typeof data.hasMore !== 'boolean') throw new TypeError('Invalid shortfall list');
    for (const item of data.items) check(item, wallet, assetId);
    return { ...data, access };
  }, { method: 'POST', body: { ...access, page }, signal });
}

export function quoteBaseShortfall(userIdx: string, access: Access, item: Item, signal: AbortSignal) {
  return userRequest(path + 'quote', value => {
    const quote = decodeData<Item>(value);
    baseShortfallDigest(userIdx, access.wallet, item, quote);
    return quote;
  }, { method: 'POST', body: { ...access, attemptIdx: item.attemptIdx }, signal });
}

export async function approveBaseShortfall(userIdx: string, id: string, wallet: string, item: Item, q: Item, signal: AbortSignal) {
  if (q.executionEnabled !== true) throw new TypeError('Base shortfall is preview only');
  const digest = baseShortfallDigest(userIdx, wallet, item, q);
  const checkTime = () => {
    signal.throwIfAborted();
    if (now() >= q.validUntil!) throw new TypeError('Expired Base shortfall');
  };
  const walletSignature = await signBaseDigest(userIdx, id, wallet, digest, signal, checkTime);
  checkTime();
  return userRequest(path + 'authorize', value => {
    const result = decodeData<Item>(value);
    checkOriginal(item, result, wallet);
    if (result.state === 'ready' || result.digest !== q.digest) throw new TypeError('Unexpected Base payment');
    return result;
  }, { method: 'POST', body: { attemptIdx: q.attemptIdx, walletSignature }, signal });
}
