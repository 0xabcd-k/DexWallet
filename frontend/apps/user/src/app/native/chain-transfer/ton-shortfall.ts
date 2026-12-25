import { decodeData } from '@dexwallet/api-client';
import type { TonShortfallItem as Item, TonShortfallListData, TonShortfallQuoteRequest } from '@dexwallet/api-contract/platform';
import { sha256 } from '@noble/hashes/sha2.js';
import { bytesToHex } from '@noble/hashes/utils.js';
import { userRequest } from '../../../api/account';
import { atomicAmount } from './api';
import { sign } from '@ton/crypto';
import { Buffer } from '../local-wallet/buffer';
import { localTonKey, tonPaymentPayload, w5Address } from './ton-deposit';
import { maxTonW5AdvanceNano, nativeTonAsset, testJettonAsset, tonJettonTransferNano } from './ton-deposit-asset';
import { signTonStatement } from './ton-surplus';
import { signWithMaterial } from './sign-with-seed';
import { statementHeader } from './receipt-supplement';

const path = '/v1/user/ton-shortfalls/';
const now = () => Math.floor(Date.now() / 1000);
const idx = (s: string) => typeof s === 'string' && /^0\d{16,19}$/.test(s);
const address = (s: string) => typeof s === 'string' && /^0:[0-9a-f]{64}$/.test(s);
const hash = (s: string) => typeof s === 'string' && /^[0-9a-f]{64}$/.test(s);
const money = (s?: string) => typeof s === 'string' && /^(0|[1-9]\d{0,17})\.\d{2}$/.test(s);
const atoms = (s?: string): s is string => typeof s === 'string' && /^[1-9]\d{0,36}$/.test(s) && BigInt(s) < (1n << 120n);
const states = ['ready', 'authorized', 'submitted', 'fee_review', 'failed', 'expired', 'applied', 'unapplied'];
type Access = Omit<TonShortfallQuoteRequest, 'attemptIdx'>;

function check(v: Item, wallet: string, asset: string) {
  if (v.assetId !== asset || ![nativeTonAsset, testJettonAsset].includes(asset) || !idx(v.requestIdx) || !idx(v.merchantIdx) ||
      !/^[0-9a-f]{32}$/.test(v.attemptIdx) || !address(wallet) || v.wallet !== wallet || !address(v.collector) || wallet === v.collector ||
      !hash(v.firstSignature) || (v.txSignature !== undefined && !hash(v.txSignature)) || !Number.isSafeInteger(v.firstInstruction) ||
      v.firstInstruction !== 0 || (v.memo !== undefined && !/^dw:[a-f0-9]{32}$/.test(v.memo)) || (v.receiveHash !== undefined && !hash(v.receiveHash)) || !Number.isSafeInteger(v.expiresAt) ||
      !atoms(v.firstAtoms) || !atoms(v.dueAtoms) || !atoms(v.totalAtoms) || BigInt(v.firstAtoms) + BigInt(v.dueAtoms) !== BigInt(v.totalAtoms) ||
      !money(v.chargedUsd) || !money(v.priorUsd) || !['payer', 'platform'].includes(v.responsibility) || !states.includes(v.state)) {
    throw new TypeError('Invalid TON shortfall');
  }
}

function checkOriginal(item: Item, q: Item, wallet: string) {
  check(q, wallet, item.assetId);
  for (const field of ['attemptIdx', 'requestIdx', 'merchantIdx', 'collector', 'memo', 'firstSignature', 'firstInstruction', 'firstAtoms',
    'totalAtoms', 'dueAtoms', 'responsibility', 'priorUsd', 'expiresAt'] as const) {
    if (item[field] !== q[field]) throw new TypeError('Original receipt or decision changed');
  }
}

const nano = (s?: string): s is string => typeof s === 'string' && /^(0|[1-9]\d{0,18})$/.test(s);
const seq = (n?: number): n is number => Number.isInteger(n) && n! > 0 && n! <= 0xffffffff;
export function tonShortfallDigests(userIdx: string, wallet: string, item: Item, q: Item) {
  checkOriginal(item, q, wallet);
  const token = q.assetId === testJettonAsset;
  const { quotedAt, validUntil, validBefore, feeCapNano, walletPaidNano, relayNano, surplusNano, tonUsd, assetUsd, feeUsd } = q;
  const rate = typeof tonUsd === 'string' && atomicAmount(tonUsd, 18);
  if (!idx(userIdx) || item.state !== 'ready' || q.state !== 'ready' || !seq(quotedAt) || !seq(validUntil) || !seq(validBefore) ||
      quotedAt >= validUntil || now() >= validUntil || validUntil >= validBefore || validBefore > q.expiresAt ||
      !rate || !atoms(feeCapNano) || !nano(walletPaidNano) || BigInt(walletPaidNano) > BigInt(feeCapNano) || !nano(relayNano) ||
      !nano(surplusNano) || (!token && (walletPaidNano !== '0' || assetUsd !== tonUsd)) ||
      typeof assetUsd !== 'string' || !atomicAmount(assetUsd, 18) || !money(feeUsd) ||
      atomicAmount(feeUsd!, 2) !== (q.responsibility === 'platform' ? 0n : (BigInt(feeCapNano) - BigInt(walletPaidNano)) * rate / 10n ** 25n)) {
    throw new TypeError('Inconsistent TON shortfall fee or expiry');
  }
  const advance = BigInt(relayNano) - (token ? tonJettonTransferNano : 0n);
  if (advance <= 0n || advance > maxTonW5AdvanceNano || BigInt(surplusNano) > advance ||
      !q.userKey || !hash(q.userKey) || w5Address(q.userKey) !== wallet || !q.platformKey || !hash(q.platformKey) ||
      w5Address(q.platformKey) !== q.collector || !seq(q.userSeqno) || !seq(q.platformSeqno) || !q.emulatedHash || !hash(q.emulatedHash)) {
    throw new TypeError('Inconsistent TON relay');
  }
  const { payload } = tonPaymentPayload(wallet, q.collector, token, BigInt(q.dueAtoms), validBefore, q.userSeqno, q.jettonWalletCode, q.memo, true);
  if (payload.hash().toString('hex') !== q.authorizationHash) throw new TypeError('Unexpected W5 transfer');
  const terms = ['DexWallet TON shortfall v1', 'ton-testnet', '-3', q.assetId, userIdx, q.attemptIdx, q.requestIdx, q.merchantIdx,
    wallet, q.collector, q.memo ?? '', q.firstSignature, q.firstAtoms, q.totalAtoms, q.dueAtoms, q.responsibility,
    q.priorUsd, feeCapNano, walletPaidNano, feeUsd, tonUsd, assetUsd, relayNano, surplusNano, q.userKey, q.platformKey,
    q.userSeqno, q.platformSeqno, q.authorizationHash, q.emulatedHash, q.expiresAt, quotedAt, validUntil, validBefore].join('\n');
  const order = sha256(new TextEncoder().encode(terms));
  if (bytesToHex(order) !== q.digest) throw new TypeError('Unexpected TON consent');
  return { user: payload.hash(), order: Buffer.from(order) };
}

export async function readTonShortfalls(userIdx: string, id: string, wallet: string, assetId: string, page: number, signal: AbortSignal) {
  if (!idx(userIdx) || !address(wallet) || ![nativeTonAsset, testJettonAsset].includes(assetId)) throw new TypeError('Invalid TON inquiry');
  const readUntil = now() + 300;
  const text = [...statementHeader(assetId, 'shortfall inquiry'), 'Account: ' + userIdx, 'Wallet: ' + wallet,
    'Read shortfalls and get quotes only. No payment or fee authorization.', 'Valid until (Unix): ' + readUntil].join('\n');
  const { publicKey, signature: readSignature } = await signTonStatement(userIdx, id, wallet, text, readUntil, signal);
  const access = { publicKey, wallet, assetId, readUntil, readSignature };
  return userRequest(path + 'list', value => {
    const data = decodeData<TonShortfallListData>(value);
    if (!Array.isArray(data.items) || typeof data.hasMore !== 'boolean') throw new TypeError('Invalid shortfall list');
    for (const item of data.items) check(item, wallet, assetId);
    return { ...data, access };
  }, { method: 'POST', body: { ...access, page }, signal });
}

export function quoteTonShortfall(userIdx: string, access: Access, item: Item, signal: AbortSignal) {
  return userRequest(path + 'quote', value => {
    const quote = decodeData<Item>(value);
    tonShortfallDigests(userIdx, access.wallet, item, quote);
    return quote;
  }, { method: 'POST', body: { ...access, attemptIdx: item.attemptIdx }, signal });
}

export async function approveTonShortfall(userIdx: string, id: string, wallet: string, item: Item, q: Item, signal: AbortSignal) {
  if (q.executionEnabled !== true || (q.responsibility === 'platform' && q.walletPaidNano !== '0')) throw new TypeError('TON shortfall is preview only');
  const digest = tonShortfallDigests(userIdx, wallet, item, q);
  const checkTime = () => {
    signal.throwIfAborted();
    if (document.visibilityState === 'hidden' || now() >= q.validUntil!) throw new TypeError('Expired TON shortfall');
  };
  const { walletSignature, orderSignature } = await signWithMaterial(userIdx, id, signal, async material => {
    const key = await localTonKey(material);
    try {
      checkTime();
      if (key.publicKey.toString('hex') !== q.userKey) throw new TypeError('Wrong W5 wallet');
      return { walletSignature: sign(digest.user, key.secretKey).toString('hex'), orderSignature: sign(digest.order, key.secretKey).toString('hex') };
    } finally { key.secretKey.fill(0); }
  });
  checkTime();
  return userRequest(path + 'authorize', value => {
    const result = decodeData<Item>(value);
    checkOriginal(item, result, wallet);
    if (result.state === 'ready' || result.digest !== q.digest) throw new TypeError('Unexpected TON payment');
    return result;
  }, { method: 'POST', body: { attemptIdx: q.attemptIdx, walletSignature, orderSignature }, signal });
}
