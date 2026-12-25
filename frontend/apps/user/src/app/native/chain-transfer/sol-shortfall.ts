import { decodeData } from '@dexwallet/api-client';
import type { SolShortfallItem, SolShortfallListData, SolShortfallQuoteRequest } from '@dexwallet/api-contract/platform';
import { base58 } from '@scure/base';
import { bytesToHex } from '@noble/hashes/utils.js';
import { sha256 } from '@noble/hashes/sha2.js';
import { userRequest } from '../../../api/account';
import { signLocalSolMessage } from './sign-local-sol';
import { depositTokenMint, solanaDepositSOL as sol, solanaDepositUSDC as usdc } from '../../../api/solana-assets';
import { sponsoredSolTransfer, sponsoredTokenTransfer } from './sol-deposit';

const path = '/v1/user/sol-shortfalls/';
const encoder = new TextEncoder();
const now = () => Math.floor(Date.now() / 1000);
const idx = (s: string) => typeof s === 'string' && /^0\d{16,19}$/.test(s);
const key = (s: string) => typeof s === 'string' && s.length <= 44 && base58.decode(s).length === 32 && base58.decode(s).some(Boolean);
const sig = (s: string) => typeof s === 'string' && s.length <= 88 && base58.decode(s).length === 64;
const atoms = (s: unknown): s is string => typeof s === 'string' && /^[1-9]\d{0,19}$/.test(s) && BigInt(s) < 1n << 64n;
const usd = (s: string) => typeof s === 'string' && /^(0|[1-9]\d{0,17})\.\d{2}$/.test(s);
const states = ['ready', 'authorized', 'submitted', 'fee_review', 'failed', 'expired', 'applied', 'unapplied'];
type Access = Omit<SolShortfallQuoteRequest, 'attemptIdx'>;

const rateFormat = /^(0|[1-9]\d{0,17})(\.\d{1,18})?$/;

export function shortfallAmounts(v: SolShortfallItem, asset: string) {
  const mint = depositTokenMint(asset);
  const [total, first, due] = mint ? [v.totalAtoms, v.firstAtoms, v.dueAtoms] : [v.totalLamports, v.firstLamports, v.dueLamports];
  const instruction = v.firstInstruction ?? 0;
  if ((v.assetId ?? sol) !== asset || !atoms(total) || !atoms(first) || !atoms(due) || BigInt(first) + BigInt(due) !== BigInt(total) ||
    (mint ? (v.mint !== base58.encode(mint) || ![0, 1].includes(instruction) ||
        v.firstLamports !== undefined || v.totalLamports !== undefined || v.dueLamports !== undefined)
      : (asset !== sol || instruction !== 0 || v.mint !== undefined || v.tokenUsd !== undefined ||
        v.totalAtoms !== undefined || v.firstAtoms !== undefined || v.dueAtoms !== undefined))) {
    throw new TypeError('Inconsistent shortfall asset or principal');
  }
  return { total, first, due, mint, instruction };
}

function check(v: SolShortfallItem, wallet: string, asset: string) {
  if (!idx(v.requestIdx) || !idx(v.merchantIdx) || !/^[0-9a-f]{32}$/.test(v.attemptIdx) || !key(wallet) || v.wallet !== wallet ||
    !key(v.collector) || v.collector === wallet || !sig(v.firstSignature) || (v.txSignature !== undefined && !sig(v.txSignature)) ||
    !Number.isSafeInteger(v.expiresAt) ||
    !['payer', 'platform'].includes(v.responsibility) || !states.includes(v.state) || !usd(v.priorUsd) || !usd(v.chargedUsd)) {
    throw new TypeError('Invalid Solana shortfall');
  }
  return shortfallAmounts(v, asset);
}

export function shortfallMessage(userIdx: string, wallet: string, original: SolShortfallItem, q: SolShortfallItem) {
  const { total, first, due, mint, instruction } = check(q, wallet, original.assetId ?? sol);
  if (!idx(userIdx) || original.state !== 'ready' || q.state !== 'ready' ||
    (['attemptIdx', 'requestIdx', 'merchantIdx', 'wallet', 'collector', 'firstSignature', 'totalLamports', 'firstLamports',
      'dueLamports', 'totalAtoms', 'firstAtoms', 'dueAtoms', 'firstInstruction', 'mint', 'expiresAt', 'responsibility', 'priorUsd'] as const).some(k => original[k] !== q[k]) ||
    !q.sponsor || !key(q.sponsor) || q.sponsor === q.wallet || q.sponsor === q.collector || !q.blockhash || !key(q.blockhash) ||
    !q.validUntil || !Number.isSafeInteger(q.validUntil) || q.validUntil <= now() || q.validUntil > q.expiresAt ||
    !q.feeLamports || !atoms(q.feeLamports) || !q.solUsd || !rateFormat.test(q.solUsd) ||
    (mint && (!q.tokenUsd || !rateFormat.test(q.tokenUsd) || !BigInt(q.tokenUsd.replace('.', '')))) ||
    !q.feeUsd || !usd(q.feeUsd)) throw new TypeError('Unexpected shortfall terms');
  const rate = BigInt(q.solUsd.replace('.', ''));
  const decimals = q.solUsd.split('.')[1]?.length ?? 0;
  const cents = q.responsibility === 'payer' ? BigInt(q.feeLamports) * rate / 10n ** BigInt(7 + decimals) : 0n;
  if (!rate || cents !== BigInt(q.feeUsd.replace('.', ''))) throw new TypeError('Inconsistent network fee');
  const header = mint
    ? ['DexWallet SPL shortfall v1', 'solana-devnet', q.assetId, q.mint, '6', instruction, q.tokenUsd]
    : ['DexWallet SOL shortfall v1', 'solana-devnet'];
  const terms = [...header, userIdx, q.attemptIdx, q.requestIdx, q.merchantIdx,
    q.firstSignature, first, total, due, q.responsibility, q.priorUsd, q.solUsd,
    q.feeLamports, q.feeUsd, q.expiresAt, q.validUntil].join('\n');
  const memo = 'dw-short:' + bytesToHex(sha256(encoder.encode(terms)));
  const amount = new Uint8Array(8);
  new DataView(amount.buffer).setBigUint64(0, BigInt(due), true);
  const block = base58.decode(q.blockhash);
  const keys = [q.sponsor, q.wallet, q.collector].map(k => base58.decode(k));
  return mint ? sponsoredTokenTransfer(block, mint, keys[0]!, keys[1]!, keys[2]!, amount, encoder.encode(memo), false)
    : sponsoredSolTransfer(block, keys, amount, encoder.encode(memo));
}

export async function readShortfalls(userIdx: string, id: string, wallet: string, asset: string, page: number, signal: AbortSignal) {
  if (!idx(userIdx) || !key(wallet)) throw new TypeError('Invalid SOL wallet');
  const readUntil = now() + 300;
  const mint = depositTokenMint(asset);
  if (asset !== sol && !mint) throw new TypeError('Invalid shortfall asset');
  const label = asset === sol ? 'SOL' : asset === usdc ? 'USDC' : 'Test USDT';
  const text = ['DexWallet ' + label + ' shortfall inquiry v1', 'Network: solana-devnet',
    ...(mint ? ['Mint: ' + base58.encode(mint), 'Decimals: 6'] : []), 'Account: ' + userIdx, 'Wallet: ' + wallet,
    'Read shortfalls and get quotes only. No payment or fee authorization.', 'Valid until (Unix): ' + readUntil].join('\n');
  const readSignature = await signLocalSolMessage(userIdx, id, wallet, encoder.encode(text), signal);
  const access = { wallet, readUntil, readSignature, ...(mint ? { assetId: asset } : {}) };
  return userRequest(path + 'list', value => {
    const data = decodeData<SolShortfallListData>(value);
    if (!Array.isArray(data.items) || typeof data.hasMore !== 'boolean') throw new TypeError('Invalid shortfall list');
    for (const item of data.items) check(item, wallet, asset);
    return { ...data, access };
  }, { method: 'POST', body: { ...access, page }, signal });
}

export function quoteShortfall(userIdx: string, access: Access, item: SolShortfallItem, signal: AbortSignal) {
  return userRequest(path + 'quote', value => {
    const q = decodeData<SolShortfallItem>(value);
    shortfallMessage(userIdx, access.wallet, item, q);
    return q;
  }, { method: 'POST', body: { ...access, attemptIdx: item.attemptIdx }, signal });
}

export async function approveShortfall(userIdx: string, id: string, wallet: string, item: SolShortfallItem, q: SolShortfallItem, signal: AbortSignal) {
  if (q.executionEnabled !== true) throw new TypeError('Preview only');
  const message = shortfallMessage(userIdx, wallet, item, q);
  const walletSignature = await signLocalSolMessage(userIdx, id, wallet, message, signal);
  signal.throwIfAborted();
  if (now() >= q.validUntil!) throw new TypeError('Expired shortfall quote');
  return userRequest(path + 'authorize', value => {
    const result = decodeData<SolShortfallItem>(value);
    check(result, wallet, item.assetId ?? sol);
    if (result.attemptIdx !== q.attemptIdx || result.state === 'ready') throw new TypeError('Unexpected payment');
    return result;
  }, { method: 'POST', body: { attemptIdx: q.attemptIdx, walletSignature }, signal });
}
